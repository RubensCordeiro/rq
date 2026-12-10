package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/rqkit/results"
	"go.yaml.in/yaml/v3"
)

const (
	stageBudget    = 60 * time.Second
	hardStopGrace  = 15 * time.Second
	appReadyWait   = 30 * time.Second
	testerLogLines = 20
)

var testCommand = command{
	name:      "test",
	summary:   "run the Stages in the Tester (rq test [N])",
	needsRepo: true,
	needsLock: true,
	flags: func(fs *flag.FlagSet, a *Args) {
		fs.BoolVar(&a.NoSubmit, "no-submit", false, "")
	},
	run: runTest,
}

type challengeManifest struct {
	ID               string `yaml:"id"`
	Title            string `yaml:"title"`
	ChallengeVersion string `yaml:"challenge_version"`
	Stages           []struct {
		ID   string `yaml:"id"`
		Name string `yaml:"name"`
	} `yaml:"stages"`
}

var stageArg = regexp.MustCompile(`^[Ss]?([0-9]+)$`)

func runTest(ctx context.Context, env Env, args Args) (Report, error) {
	if len(args.Pos) > 1 {
		return Report{}, playerError("usage: rq test [N]")
	}
	q, err := loadQuestStack(env, args)
	if err != nil {
		return Report{}, err
	}
	if !q.hasApp {
		return Report{}, playerError("quests/%s has no challenge folder, so there is nothing to test", q.folder)
	}
	eng, err := readyEngine(ctx, env)
	if err != nil {
		return Report{}, err
	}
	man, err := readChallenge(env.RepoDir, q.folder)
	if err != nil {
		return Report{}, err
	}
	stages, err := pickStages(man, args.Pos)
	if err != nil {
		return Report{}, err
	}
	gate := make([]string, len(man.Stages))
	for i, s := range man.Stages {
		gate[i] = s.ID
	}
	lang, err := playLanguage(env.RepoDir)
	if err != nil {
		return Report{}, err
	}

	id, err := randomHex(24)
	if err != nil {
		return Report{}, err
	}
	ri := runInfo{
		man:     man,
		gate:    gate,
		nonce:   id[:32],
		seed:    id[32:],
		started: env.Now(),
	}
	ri.dir = filepath.Join(env.RepoDir, ".rq", "run", ri.nonce)
	if err := os.MkdirAll(ri.dir, 0o755); err != nil {
		return Report{}, &ExitError{Code: exitFault, Msg: fmt.Sprintf("cannot create %s: %v", ri.dir, err), Err: err}
	}

	header := fmt.Sprintf("Quest %s, challenge_version %s, Stages %s, run %s", man.ID, man.ChallengeVersion, strings.Join(stages, ", "), ri.nonce[:8])
	fmt.Fprintln(env.Progress(), header)

	if len(q.sandbox) > 0 {
		fmt.Fprintln(env.Progress(), "Starting the Sandbox...")
		if err := eng.Up(ctx, q.profiles(), stack.UpOpts{WaitTimeout: q.waitTime}); err != nil {
			return Report{}, err
		}
	}

	var outcomes []stageOutcome
	for _, stage := range stages {
		o, err := runStage(ctx, env, eng, q, stage, ri)
		if err != nil {
			return Report{}, err
		}
		outcomes = append(outcomes, o)
		if !o.passed() {
			break
		}
	}

	parts := make([]results.Part, 0, len(outcomes))
	for _, o := range outcomes {
		if o.kind == outcomeStage {
			parts = append(parts, o.part)
			continue
		}
		parts = append(parts, errorPart(parts, ri, o.id))
	}
	hashes, err := runHashes(env.RepoDir, q.folder)
	if err != nil {
		return Report{}, err
	}
	file, err := results.Build(parts, results.Extra{
		PlayLanguage: lang,
		ConfigHash:   hashes.config,
		RepoTreeHash: hashes.tree,
		StartedAt:    ri.started.UTC().Format(time.RFC3339),
		Gate:         gate,
	})
	if err != nil {
		return Report{}, fault(fmt.Errorf("cannot join the parts: %w", err))
	}
	if err := writeErrorLog(ri.dir, outcomes); err != nil {
		return Report{}, err
	}
	if err := results.Write(filepath.Join(ri.dir, "results.json"), file); err != nil {
		return Report{}, &ExitError{Code: exitFault, Msg: fmt.Sprintf("cannot write results.json: %v", err), Err: err}
	}
	if err := recordRun(env.RepoDir, ri, outcomes, file.Status); err != nil {
		return Report{}, err
	}
	report := testReport(outcomes, file, ri, env.Now().Sub(ri.started))
	if file.Status == results.Error {
		return report, nil
	}
	if _, err := enqueue(env.RepoDir, filepath.Join(ri.dir, "results.json"), ri.nonce); err != nil {
		return Report{}, err
	}
	if args.NoSubmit {
		return report, nil
	}
	out, err := flush(ctx, env, listOutbox(env.RepoDir))
	if err != nil {
		if ctx.Err() != nil {
			return Report{}, err
		}
		var ee *ExitError
		msg := err.Error()
		if errors.As(err, &ee) {
			msg = ee.Msg
		}
		report.Text += "\nNot sent: " + msg + ". Run rq submit to try again."
		return report, nil
	}
	report.Text += "\n" + out.text()
	report.Fields["submit"] = out.fields()
	return report, nil
}

func runStage(ctx context.Context, env Env, eng stack.Engine, q questStack, stage string, ri runInfo) (stageOutcome, error) {
	stageDir := filepath.Join(ri.dir, stage)
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		return stageOutcome{}, &ExitError{Code: exitFault, Msg: fmt.Sprintf("cannot create %s: %v", stageDir, err), Err: err}
	}
	fmt.Fprintf(env.Progress(), "Restarting your app for Stage %s...\n", stage)
	appProject := q.profiles("app")
	if err := eng.Stop(ctx, appProject, "app"); err != nil {
		return stageOutcome{}, err
	}
	if err := eng.Up(ctx, appProject, stack.UpOpts{Services: []string{"app"}, WaitTimeout: appReadyWait}); err != nil {
		return stageOutcome{}, &ExitError{Code: exitPlayer, Msg: fmt.Sprintf("your app did not turn healthy: %v", err), Err: err}
	}

	fmt.Fprintf(env.Progress(), "Running Stage %s...\n", stage)
	var stderr bytes.Buffer
	hardStop := env.TesterHardStop
	if hardStop == 0 {
		hardStop = stageBudget + hardStopGrace
	}
	runCtx, cancel := context.WithTimeout(ctx, hardStop)
	exit, runErr := eng.Run(runCtx, q.profiles("test"), stack.RunOpts{
		Service: "test",
		Env: map[string]string{
			"RQ_STAGES":    stage,
			"RQ_SEED":      ri.seed,
			"RQ_NONCE":     ri.nonce,
			"RQ_OUT":       "/out/" + stage,
			"RQ_APP_URL":   "http://app:8000",
			"RQ_SANDBOX":   "services",
			"RQ_BUDGET_MS": strconv.Itoa(int(stageBudget.Milliseconds())),
			"RQ_REPO":      "/repo",
		},
		Mounts: []string{ri.dir + ":/out", env.RepoDir + ":/repo:ro"},
		User:   strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid()),
		Stderr: &stderr,
	})
	timedOut := runCtx.Err() != nil && ctx.Err() == nil
	cancel()
	if runErr != nil && !timedOut {
		return stageOutcome{}, runErr
	}
	o := judge(stage, stageDir, exit, timedOut, hardStop, stderr.String())
	o.id = stage
	return o, nil
}

type outcomeKind int

const (
	outcomeStage outcomeKind = iota
	outcomeNoImage
	outcomeTesterError
)

type runInfo struct {
	man     challengeManifest
	gate    []string
	nonce   string
	seed    string
	dir     string
	started time.Time
}

type stageOutcome struct {
	id    string
	kind  outcomeKind
	part  results.Part
	code  string
	cause string
}

func (o stageOutcome) stage() results.PartStage {
	for _, s := range o.part.Stages {
		if s.ID == o.id {
			return s
		}
	}
	return results.PartStage{}
}

func (o stageOutcome) passed() bool {
	return o.kind == outcomeStage && o.stage().Status == results.Pass
}

type requirementJSON struct {
	ID      string         `json:"id"`
	Status  string         `json:"status"`
	Code    string         `json:"code,omitempty"`
	Params  map[string]any `json:"params,omitempty"`
	Message string         `json:"message,omitempty"`
}

type stageJSON struct {
	ID           string            `json:"id"`
	Status       string            `json:"status"`
	Code         string            `json:"code,omitempty"`
	Requirements []requirementJSON `json:"requirements"`
}

func testerError(code, cause string) stageOutcome {
	return stageOutcome{kind: outcomeTesterError, code: code, cause: cause}
}

func judge(stage, stageDir string, exit int, timedOut bool, hardStop time.Duration, stderr string) stageOutcome {
	if timedOut {
		return testerError("rq.error.tester_timeout", fmt.Sprintf("the Tester was killed after %s", hardStop))
	}
	part, err := results.ReadPart(stageDir)
	if err != nil {
		if exit != 0 && missingImage(stderr) {
			return stageOutcome{kind: outcomeNoImage}
		}
		cause := "no part.json was written"
		if !errors.Is(err, os.ErrNotExist) {
			cause = fmt.Sprintf("part.json cannot be read: %v", err)
		}
		return testerError("rq.error.tester_panic", fmt.Sprintf("%s (Tester exit %d)%s", cause, exit, logTail(stderr)))
	}
	want := map[results.Status]int{results.Pass: 0, results.Fail: 1, results.Error: 2}
	if w, ok := want[part.Status]; !ok || w != exit {
		return testerError("rq.error.tester_panic", fmt.Sprintf("Tester exit %d but part.json says %q%s", exit, part.Status, logTail(stderr)))
	}
	for _, s := range part.Stages {
		if s.ID == stage {
			return stageOutcome{kind: outcomeStage, part: part}
		}
	}
	return testerError("rq.error.tester_panic", fmt.Sprintf("part.json has no Stage %s (Tester exit %d)%s", stage, exit, logTail(stderr)))
}

func missingImage(stderr string) bool {
	low := strings.ToLower(stderr)
	for _, s := range []string{"no such image", "pull access denied", "image not found", "not found: manifest unknown", "pull_policy"} {
		if strings.Contains(low, s) {
			return true
		}
	}
	return false
}

func logTail(stderr string) string {
	lines := strings.Split(strings.TrimRight(stderr, "\r\n "), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return ""
	}
	if len(lines) > testerLogLines {
		lines = lines[len(lines)-testerLogLines:]
	}
	return "\nTester output:\n  " + strings.Join(lines, "\n  ")
}

func errorPart(done []results.Part, ri runInfo, stage string) results.Part {
	p := results.Part{
		Version:          1,
		Challenge:        ri.man.ID,
		ChallengeVersion: ri.man.ChallengeVersion,
		Status:           results.Error,
		Integrity:        results.IntegrityOK,
		Stages:           []results.PartStage{{ID: stage, Status: results.Error, Requirements: []results.PartRequirement{}}},
		Meta:             results.PartMeta{Seed: ri.seed, Nonce: ri.nonce},
	}
	if len(done) > 0 {
		first := done[0]
		p.Version, p.Challenge, p.ChallengeVersion = first.Version, first.Challenge, first.ChallengeVersion
		p.Meta.Seed, p.Meta.Nonce = first.Meta.Seed, first.Meta.Nonce
	}
	return p
}

func writeErrorLog(runDir string, outcomes []stageOutcome) error {
	var b strings.Builder
	for _, o := range outcomes {
		switch o.kind {
		case outcomeNoImage:
			fmt.Fprintf(&b, "%s: Tester image not found\n", o.id)
		case outcomeTesterError:
			fmt.Fprintf(&b, "%s: %s: %s\n", o.id, o.code, o.cause)
		}
	}
	if b.Len() == 0 {
		return nil
	}
	if err := os.WriteFile(filepath.Join(runDir, "tester.log"), []byte(b.String()), 0o644); err != nil {
		return &ExitError{Code: exitFault, Msg: fmt.Sprintf("cannot write tester.log: %v", err), Err: err}
	}
	return nil
}

func testReport(outcomes []stageOutcome, file results.File, ri runInfo, elapsed time.Duration) Report {
	var b strings.Builder
	stages := []stageJSON{}
	passed := 0
	for _, o := range outcomes {
		if o.passed() {
			passed++
		}
		stages = append(stages, o.render(&b))
	}
	fmt.Fprintf(&b, "%s: %d of %d Stages in %d s", file.Status, passed, len(ri.gate), int(elapsed.Round(time.Second)/time.Second))
	exit := exitOK
	switch file.Status {
	case results.Fail:
		exit = exitPlayer
	case results.Error:
		exit = exitFault
	}
	return Report{Text: b.String(), Exit: exit, Fields: map[string]any{
		"status":    string(file.Status),
		"integrity": file.Integrity,
		"run_dir":   ri.dir,
		"nonce":     ri.nonce,
		"stages":    stages,
	}}
}

func (o stageOutcome) render(b *strings.Builder) stageJSON {
	out := stageJSON{ID: o.id, Status: string(results.Error), Requirements: []requirementJSON{}}
	switch o.kind {
	case outcomeNoImage:
		b.WriteString("error: Tester image not found. Run make fixture-image in the rq repo.\n")
		return out
	case outcomeTesterError:
		msg, err := results.Render(results.Catalog{}, o.code, map[string]any{"req": o.id}, "en")
		if err != nil {
			msg = o.code
		}
		fmt.Fprintf(b, "%s error: %s\n  code: %s\n  cause: %s\n", o.id, msg, o.code, o.cause)
		out.Code = o.code
		return out
	}
	st := o.stage()
	out.Status = string(st.Status)
	for _, r := range st.Requirements {
		entry := requirementJSON{ID: r.ID, Status: string(r.Status)}
		if r.Status == results.Pass {
			fmt.Fprintf(b, "%s pass\n", r.ID)
		} else {
			msg := r.Message
			if msg == "" {
				msg = r.Code
			}
			fmt.Fprintf(b, "%s %s: %s\n", r.ID, r.Status, msg)
			if r.Tip != "" {
				fmt.Fprintf(b, "  tip: %s\n", r.Tip)
			}
			for _, d := range r.Detail {
				fmt.Fprintf(b, "  %s\n", d)
			}
			entry.Code, entry.Params, entry.Message = r.Code, r.Params, msg
		}
		out.Requirements = append(out.Requirements, entry)
	}
	return out
}

type runHash struct{ config, tree string }

func runHashes(repo, folder string) (runHash, error) {
	dir := filepath.Join(repo, "quests", folder)
	var cfg bytes.Buffer
	for _, name := range []string{"compose.yml", "versions.yml"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return runHash{}, fault(fmt.Errorf("cannot read %s: %w", name, err))
		}
		fmt.Fprintf(&cfg, "%s\x00%d\x00", name, len(data))
		cfg.Write(data)
	}
	starter, err := filepath.EvalSymlinks(filepath.Join(dir, "challenge", "starter"))
	if err != nil {
		return runHash{}, fault(fmt.Errorf("cannot find challenge/starter: %w", err))
	}
	var paths []string
	err = filepath.WalkDir(starter, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			paths = append(paths, p)
		}
		return err
	})
	if err != nil {
		return runHash{}, fault(fmt.Errorf("cannot read challenge/starter: %w", err))
	}
	slices.Sort(paths)
	var tree bytes.Buffer
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return runHash{}, fault(fmt.Errorf("cannot read %s: %w", p, err))
		}
		rel, err := filepath.Rel(starter, p)
		if err != nil {
			return runHash{}, fault(err)
		}
		fmt.Fprintf(&tree, "%s\x00%x\n", filepath.ToSlash(rel), sha256.Sum256(data))
	}
	cs, ts := sha256.Sum256(cfg.Bytes()), sha256.Sum256(tree.Bytes())
	return runHash{config: hex.EncodeToString(cs[:]), tree: hex.EncodeToString(ts[:])}, nil
}

func readChallenge(repo, folder string) (challengeManifest, error) {
	path := filepath.Join(repo, "quests", folder, "challenge", "challenge.yml")
	data, err := os.ReadFile(path)
	if err != nil {
		return challengeManifest{}, &ExitError{Code: exitFault, Msg: fmt.Sprintf("cannot read quests/%s/challenge/challenge.yml: %v", folder, err), Err: err}
	}
	var m challengeManifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return challengeManifest{}, &ExitError{Code: exitFault, Msg: fmt.Sprintf("quests/%s/challenge/challenge.yml is not valid: %v", folder, err), Err: err}
	}
	return m, nil
}

func pickStages(m challengeManifest, pos []string) ([]string, error) {
	if len(pos) == 0 {
		ids := make([]string, len(m.Stages))
		for i, s := range m.Stages {
			ids[i] = s.ID
		}
		if len(ids) == 0 {
			return nil, &ExitError{Code: exitFault, Msg: "challenge.yml lists no Stages"}
		}
		return ids, nil
	}
	id, err := pickStage(m, pos[0])
	if err != nil {
		return nil, err
	}
	return []string{id}, nil
}

func pickStage(m challengeManifest, arg string) (string, error) {
	if sub := stageArg.FindStringSubmatch(arg); sub != nil {
		id := "S" + sub[1]
		for _, s := range m.Stages {
			if s.ID == id {
				return id, nil
			}
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "no Stage %q. Stages:", arg)
	for _, s := range m.Stages {
		fmt.Fprintf(&b, "\n  %s  %s", s.ID, s.Name)
	}
	return "", playerError("%s", b.String())
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", &ExitError{Code: exitFault, Msg: fmt.Sprintf("cannot make random bytes: %v", err), Err: err}
	}
	return hex.EncodeToString(buf), nil
}
