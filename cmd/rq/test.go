package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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
	summary:   "run one Stage in the Tester (rq test N)",
	needsRepo: true,
	needsLock: true,
	run:       runTest,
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
	if len(args.Pos) != 1 {
		return Report{}, playerError("usage: rq test <N>")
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
	stage, err := pickStage(man, args.Pos[0])
	if err != nil {
		return Report{}, err
	}

	id, err := randomHex(24)
	if err != nil {
		return Report{}, err
	}
	nonce, seed := id[:32], id[32:]
	runDir := filepath.Join(env.RepoDir, ".rq", "run", nonce)
	stageDir := filepath.Join(runDir, stage)
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		return Report{}, &ExitError{Code: exitFault, Msg: fmt.Sprintf("cannot create %s: %v", stageDir, err), Err: err}
	}

	header := fmt.Sprintf("Quest %s, challenge_version %s, Stage %s, run %s", man.ID, man.ChallengeVersion, stage, nonce[:8])
	fmt.Fprintln(env.Progress(), header)

	if len(q.sandbox) > 0 {
		fmt.Fprintln(env.Progress(), "Starting the Sandbox...")
		if err := eng.Up(ctx, q.profiles(), stack.UpOpts{WaitTimeout: q.waitTime}); err != nil {
			return Report{}, err
		}
	}
	fmt.Fprintln(env.Progress(), "Restarting your app...")
	appProject := q.profiles("app")
	if err := eng.Stop(ctx, appProject, "app"); err != nil {
		return Report{}, err
	}
	if err := eng.Up(ctx, appProject, stack.UpOpts{Services: []string{"app"}, WaitTimeout: appReadyWait}); err != nil {
		return Report{}, &ExitError{Code: exitPlayer, Msg: fmt.Sprintf("your app did not turn healthy: %v", err), Err: err}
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
			"RQ_SEED":      seed,
			"RQ_NONCE":     nonce,
			"RQ_OUT":       "/out/" + stage,
			"RQ_APP_URL":   "http://app:8000",
			"RQ_SANDBOX":   "services",
			"RQ_BUDGET_MS": strconv.Itoa(int(stageBudget.Milliseconds())),
			"RQ_REPO":      "/repo",
		},
		Mounts: []string{runDir + ":/out", env.RepoDir + ":/repo:ro"},
		Stderr: &stderr,
	})
	timedOut := runCtx.Err() != nil && ctx.Err() == nil
	cancel()
	if runErr != nil && !timedOut {
		return Report{}, runErr
	}

	outcome := judge(stage, stageDir, exit, timedOut, hardStop, stderr.String())
	return outcome.report(stage, nonce), nil
}

type outcomeKind int

const (
	outcomeStage outcomeKind = iota
	outcomeNoImage
	outcomeTesterError
)

type stageOutcome struct {
	kind  outcomeKind
	part  results.PartStage
	code  string
	cause string
}

type requirementJSON struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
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
			return stageOutcome{kind: outcomeStage, part: s}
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

func (o stageOutcome) report(stage, nonce string) Report {
	var b strings.Builder
	reqs := []requirementJSON{}
	fields := func(status results.Status) map[string]any {
		return map[string]any{"stage": stage, "status": string(status), "nonce": nonce, "requirements": reqs}
	}

	switch o.kind {
	case outcomeNoImage:
		b.WriteString("error: Tester image not found. Run make fixture-image in the rq repo.\n")
		fmt.Fprintf(&b, "error: Stage %s did not finish", stage)
		return Report{Text: b.String(), Exit: exitFault, Fields: fields(results.Error)}
	case outcomeTesterError:
		msg, err := results.Render(results.Catalog{}, o.code, map[string]any{"req": stage}, "en")
		if err != nil {
			msg = o.code
		}
		fmt.Fprintf(&b, "%s error: %s\n  code: %s\n  cause: %s\n", stage, msg, o.code, o.cause)
		fmt.Fprintf(&b, "error: Stage %s did not finish", stage)
		return Report{Text: b.String(), Exit: exitFault, Fields: fields(results.Error)}
	}

	passed := 0
	for _, r := range o.part.Requirements {
		entry := requirementJSON{ID: r.ID, Status: string(r.Status)}
		if r.Status == results.Pass {
			passed++
			fmt.Fprintf(&b, "%s pass\n", r.ID)
		} else {
			msg := r.Message
			if msg == "" {
				msg = r.Code
			}
			fmt.Fprintf(&b, "%s %s: %s\n", r.ID, r.Status, msg)
			if r.Tip != "" {
				fmt.Fprintf(&b, "  tip: %s\n", r.Tip)
			}
			for _, d := range r.Detail {
				fmt.Fprintf(&b, "  %s\n", d)
			}
			entry.Code, entry.Message = r.Code, msg
		}
		reqs = append(reqs, entry)
	}
	fmt.Fprintf(&b, "%s: Stage %s, %d of %d Requirements passed", o.part.Status, stage, passed, len(o.part.Requirements))
	exit := exitOK
	switch o.part.Status {
	case results.Fail:
		exit = exitPlayer
	case results.Error:
		exit = exitFault
	}
	return Report{Text: b.String(), Exit: exit, Fields: fields(o.part.Status)}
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
