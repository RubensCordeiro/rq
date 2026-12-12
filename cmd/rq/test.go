package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/RubensCordeiro/rq/internal/facts"
	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/rqkit/manifest"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

const (
	hardStopGrace  = 15 * time.Second
	appReadyWait   = 30 * time.Second
	testerLogLines = 20
	antiCheatRunID = "AC"

	msgEveryStagePassed = "Every Stage has passed. Run rq test --all for the whole Gate."
	msgDebriefsLater    = "Debrief links arrive when the result is sent."
	msgResetSkipped     = "Reset skipped (--no-reset). This run cannot clear the Quest."
)

var testCommand = command{
	name:      "test",
	summary:   "run the current Stage in the Tester (rq test [N | X<n> | --all] [--no-reset])",
	needsRepo: true,
	needsLock: true,
	flags: func(fs *flag.FlagSet, a *Args) {
		fs.BoolVar(&a.NoSubmit, "no-submit", false, "")
		fs.BoolVar(&a.All, "all", false, "")
		fs.BoolVar(&a.NoReset, "no-reset", false, "")
		fs.BoolVar(&a.NoQuality, "no-quality", false, "")
		unsafeFlag(fs, a)
	},
	run: runTest,
}

var (
	stageArg     = regexp.MustCompile(`^[Ss]?([0-9]+)$`)
	extensionArg = regexp.MustCompile(`^[Xx][0-9]+$`)
	stageID      = regexp.MustCompile(`^S[0-9]+$`)
)

func runTest(ctx context.Context, env Env, args Args) (Report, error) {
	if args.All && len(args.Pos) > 0 {
		return Report{}, playerError("--all cannot be combined with a Stage number or an Extension id")
	}
	if len(args.Pos) > 1 {
		return Report{}, playerError("usage: rq test [N | X<n> | --all] [--no-reset]")
	}
	integrity, err := checkIntegrity(env, args)
	if err != nil {
		return Report{}, err
	}
	q, err := loadQuestStack(env, args)
	if err != nil {
		return Report{}, err
	}
	if !q.hasApp {
		return Report{}, playerError("quests/%s has no challenge folder, so there is nothing to test", q.quest.Folder)
	}
	man, err := q.quest.Challenge()
	if err != nil {
		return Report{}, err
	}
	gate := man.StageIDs()
	if len(gate) == 0 {
		return Report{}, &ExitError{Code: exitFault, Msg: "challenge.yml lists no Stages"}
	}
	latest, err := latestStages(env.Repo, man)
	if err != nil {
		return Report{}, err
	}
	state, err := env.Repo.State()
	if err != nil {
		return Report{}, err
	}
	templates := state.Quest(man.ID).BriefsWritten
	current := currentStage(man, latest)
	var stages []string
	extension := ""
	switch {
	case args.All:
		stages = gate
	case len(args.Pos) == 0:
		if current == "" {
			return Report{Text: msgEveryStagePassed, Fields: map[string]any{
				"current_stage": nil,
				"stages":        stageList(man, latest, nil),
			}}, nil
		}
		fmt.Fprintf(env.Progress(), "Current Stage: %s\n", current)
		stages = []string{current}
	case extensionArg.MatchString(args.Pos[0]):
		if extension, err = pickExtension(man, args.Pos[0]); err != nil {
			return Report{}, err
		}
		stages = []string{extension}
	default:
		id, err := pickStage(man, args.Pos[0])
		if err != nil {
			return Report{}, err
		}
		stages = []string{id}
	}
	if err := facts.Check(man, stages, env.Probes); err != nil {
		return Report{}, fault(err)
	}
	if err := stack.CheckExecAs(q.machines, man); err != nil {
		return Report{}, err
	}
	eng, err := readyEngine(ctx, env)
	if err != nil {
		return Report{}, err
	}
	if args.Unsafe {
		integrity = results.IntegrityModified
	}
	if integrity == results.IntegrityModified {
		fmt.Fprintln(env.Progress(), msgNotSentModified)
	}
	warnLowMemory(ctx, env, eng, q.quest)
	lang, err := env.Repo.PlayLanguage()
	if err != nil {
		return Report{}, err
	}

	if err := newStack(env, eng, q).MakeRoom(ctx, q.project.Name); err != nil {
		return Report{}, err
	}

	if err := removeStaleTesters(ctx, eng, q.profiles("test")); err != nil {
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
		budget:  man.RunBudget(),
		speed:   1,
		noReset: args.NoReset,
	}
	if ri.dir, err = env.Repo.NewRunDir(ri.nonce); err != nil {
		return Report{}, err
	}
	defer func() {
		if err := env.Repo.PruneRuns(ri.nonce); err != nil {
			fmt.Fprintf(env.Stderr, "Warning: cannot remove old runs: %v\n", err)
		}
	}()

	header := fmt.Sprintf("Quest %s, challenge_version %s, Stages %s, run %s", man.ID, man.ChallengeVersion, strings.Join(stages, ", "), ri.nonce[:8])
	fmt.Fprintln(env.Progress(), header)
	if ri.noReset {
		fmt.Fprintln(env.Progress(), msgResetSkipped)
	}

	var lab *labRun
	if len(q.machines) > 0 {
		if lab, err = startLab(ctx, env, eng, q, ri.noReset); err != nil {
			return Report{}, err
		}
	} else if len(q.sandbox) > 0 {
		fmt.Fprintln(env.Progress(), "Starting the Sandbox...")
		if err := eng.Up(ctx, q.profiles(), stack.UpOpts{WaitTimeout: q.waitTime}); err != nil {
			return Report{}, err
		}
	}

	described, describeErr := describeTester(ctx, eng, q)
	if describeErr != nil {
		if ctx.Err() != nil {
			return Report{}, describeErr
		}
		fmt.Fprintf(env.Stderr, "Warning: cannot read the Tester's Requirements, so time limits are not adjusted to this machine: %v\n", describeErr)
	}
	selected := stages
	if args.All {
		selected = slices.Concat(stages, man.AntiCheat, extensionIDs(man))
	}
	if described.hasTiming(selected) {
		factor, err := calibrate(ctx, env, eng, q, ri)
		if err != nil {
			return Report{}, err
		}
		ri.speed = factor
		fmt.Fprintf(env.Progress(), "Machine speed factor: %.1f\n", factor)
	}

	var outcomes []stageOutcome
	briefMissing := []string{}
	keepBrief := func(id string) {
		if !slices.Contains(gate, id) {
			return
		}
		missing, err := env.Repo.KeepFirstBrief(q.quest, id, templates[id])
		if err != nil {
			fmt.Fprintf(env.Stderr, "Warning: cannot keep the first Brief of %s: %v\n", id, err)
		}
		if missing {
			briefMissing = append(briefMissing, id)
			fmt.Fprintf(env.Progress(), "No Brief for %s yet. Write challenge/briefs/%s.md first, or carry on.\n", id, id)
		}
	}
	run := func(ids ...string) (bool, error) {
		keepBrief(ids[0])
		o, err := runStage(ctx, env, eng, q, ids, ri, lab)
		if err != nil {
			return false, err
		}
		ri.budget = max(0, ri.budget-time.Duration(o.part.Meta.DurationMs)*time.Millisecond)
		passed := true
		for i, o := range o.perStage(ids) {
			// Only the first Stage of a start is sure to run, so the others' Briefs wait for the part.
			if i > 0 && o.stage().Status != results.NotRun {
				keepBrief(o.id)
			}
			outcomes = append(outcomes, o)
			passed = passed && o.passed()
		}
		return passed, nil
	}
	starts := slices.Collect(slices.Chunk(stages, 1))
	// A Tester start takes one facts file, so Stages that need facts cannot share a start.
	if ri.noReset && !slices.ContainsFunc(stages, func(id string) bool { return needsFacts(man, id) }) {
		starts = [][]string{stages}
	}
	passed := true
	for _, ids := range starts {
		if passed, err = run(ids...); err != nil {
			return Report{}, err
		}
		if !passed {
			break
		}
	}
	if args.All && passed && len(man.AntiCheat) > 0 {
		if passed, err = run(antiCheatRunID); err != nil {
			return Report{}, err
		}
	}
	if args.All && passed {
		for _, x := range man.Extensions {
			if _, err := run(x.ID); err != nil {
				return Report{}, err
			}
		}
	}

	var qualityMap map[string]string
	var qualityText, qualitySkipped string
	if args.All && !args.NoQuality {
		if qualityMap, qualityText, qualitySkipped, err = gateQuality(ctx, env, q); err != nil {
			return Report{}, err
		}
	}

	parts := make([]results.Part, 0, len(outcomes))
	for _, o := range outcomes {
		if o.sharesPart {
			continue
		}
		if o.kind == outcomeStage {
			parts = append(parts, o.part)
			continue
		}
		p := errorPart(parts, ri, o.id)
		if o.kind == outcomeKilled {
			addKilledRequirement(p.Stages)
		}
		parts = append(parts, p)
	}
	var skipped []results.Stage
	if last := outcomes[len(outcomes)-1]; len(outcomes) < len(stages) && last.stage().Status == results.Fail {
		if describeErr != nil {
			fmt.Fprintln(env.Progress(), "Could not list the Stages that did not run.")
		} else {
			skipped = described.gateStages()
		}
	}
	hashes, err := q.quest.Hashes()
	if err != nil {
		return Report{}, err
	}
	file, err := results.Build(parts, results.Extra{
		PlayLanguage: lang,
		ConfigHash:   hashes.Config,
		RepoTreeHash: hashes.Tree,
		StartedAt:    ri.started.UTC().Format(time.RFC3339),
		Gate:         slices.Concat(gate, man.AntiCheat),
		Describe:     skipped,
		Partial:      ri.noReset,
		Integrity:    integrity,
		Quality:      qualityMap,
	})
	if err != nil {
		return Report{}, fault(fmt.Errorf("cannot join the parts: %w", err))
	}
	file.Meta.MachineSpeedFactor = ri.speed
	if err := writeErrorLog(ri.dir, outcomes); err != nil {
		return Report{}, err
	}
	resultsPath := env.Repo.RunResults(ri.nonce)
	if err := results.Write(resultsPath, file); err != nil {
		return Report{}, &ExitError{Code: exitFault, Msg: fmt.Sprintf("cannot write results.json: %v", err), Err: err}
	}
	status := file.Status
	if extension != "" && file.Integrity == results.IntegrityOK {
		status = extensionStatus(outcomes[0], file.Status)
		if ri.noReset && status == results.Pass {
			status = results.Partial
		}
	}
	counted := outcomes
	if file.Integrity == results.IntegrityModified {
		counted = nil
	}
	if err := recordRun(env.Repo, ri, counted, status); err != nil {
		return Report{}, err
	}
	if latest, err = latestStages(env.Repo, man); err != nil {
		return Report{}, err
	}
	report := testReport(outcomes, file, status, extension, latest, ri, env.Now().Sub(ri.started), qualityText)
	report.Fields["quality"] = file.Quality
	if qualitySkipped != "" {
		report.Fields["quality_skipped"] = qualitySkipped
	}
	report.Fields["current_stage"] = nil
	if current != "" {
		report.Fields["current_stage"] = current
	}
	report.Fields["brief_missing"] = briefMissing
	report.Fields["debriefs"] = []string{}
	report.Fields["reset"] = !ri.noReset
	if lab != nil {
		report.Fields["machines"] = machineFields(q.machines)
		if len(lab.oom) > 0 {
			report.Fields["oom"] = lab.oom
		}
	}
	if file.Integrity == results.IntegrityModified {
		if integrity != results.IntegrityModified {
			report.Text += "\n" + msgNotSentModified
		}
		return report, nil
	}
	// The site refuses a partial run that lists no Stages, so an Extension run on its own is never queued.
	if status == results.Error || extension != "" {
		return report, nil
	}
	queued, err := enqueue(env.Repo, resultsPath, ri.nonce)
	if errors.Is(err, practice.ErrOutboxFull) {
		report.Text += "\n" + msgOutboxFull
	} else if err != nil {
		return Report{}, err
	}
	if !args.NoSubmit {
		out, err := flush(ctx, env, env.Repo.Outbox())
		switch {
		case err == nil:
			report.Text += "\n" + out.text()
			report.Fields["submit"] = out.fields()
			report.Fields["debriefs"] = append([]string{}, out.debriefs...)
		case ctx.Err() != nil:
			return Report{}, err
		default:
			var ee *ExitError
			msg := err.Error()
			if errors.As(err, &ee) {
				msg = ee.Msg
			}
			report.Text += "\nNot sent: " + msg + ". Run rq submit to try again."
		}
	}
	if _, err := os.Stat(queued); err == nil {
		report.Text += "\n" + msgDebriefsLater
	}
	return report, nil
}

func runStage(ctx context.Context, env Env, eng stack.Engine, q questStack, ids []string, ri runInfo, lab *labRun) (stageOutcome, error) {
	stage := ids[0]
	stageDir := filepath.Join(ri.dir, stage)
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		return stageOutcome{}, &ExitError{Code: exitFault, Msg: fmt.Sprintf("cannot create %s: %v", stageDir, err), Err: err}
	}
	var setup testerSetup
	var err error
	if lab != nil {
		setup, err = lab.prepare(ctx, env, q, stage)
	} else {
		setup, err = startApp(ctx, env, eng, q, stage, ri.noReset)
	}
	if err != nil {
		return stageOutcome{}, err
	}

	fmt.Fprintf(env.Progress(), "Running Stage %s...\n", strings.Join(ids, ", "))
	var stderr bytes.Buffer
	testerEnv := map[string]string{
		"RQ_STAGES":       strings.Join(ids, ","),
		"RQ_SEED":         ri.seed,
		"RQ_NONCE":        ri.nonce,
		"RQ_OUT":          "/out/" + stage,
		"RQ_BUDGET_MS":    strconv.FormatInt(ri.budget.Milliseconds(), 10),
		"RQ_SPEED_FACTOR": speedValue(ri.speed),
		"RQ_REPO":         "/repo",
	}
	maps.Copy(testerEnv, setup.env)
	stageBudget := ri.man.StageBudget()
	hardStop := max(stageBudget, min(time.Duration(len(ids))*stageBudget, ri.budget)) + hardStopGrace
	opts := stack.RunOpts{
		Service: "test",
		Name:    testerPrefix + ri.nonce,
		Env:     testerEnv,
		Mounts:  []string{ri.dir + ":/out", setup.repo + ":/repo:ro"},
		User:    strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid()),
		Stderr:  &stderr,
	}
	if err := addFacts(ctx, env, eng, q, stage, ri, testerEnv, &opts); err != nil {
		return stageOutcome{}, err
	}
	exit, overTime, err := runTester(ctx, env, eng, setup.project, opts, hardStop)
	if err != nil {
		return stageOutcome{}, err
	}
	var o stageOutcome
	if overTime {
		o = stageOutcome{kind: outcomeKilled, code: codeStageKilled, cause: fmt.Sprintf("the Tester was killed after %s", hardStop)}
	} else {
		o = judge(ids, stageDir, exit, stderr.String())
	}
	o.id = stage
	if lab != nil {
		lab.reportOOM(ctx, env, eng, q)
	}
	if o.kind == outcomeNoImage {
		o.cause = setup.image
	}
	return o, nil
}

type testerSetup struct {
	project stack.Project
	env     map[string]string
	repo    string
	image   string
}

func startApp(ctx context.Context, env Env, eng stack.Engine, q questStack, stage string, noReset bool) (testerSetup, error) {
	appProject := q.profiles("app")
	if !noReset {
		fmt.Fprintf(env.Progress(), "Restarting your app for Stage %s...\n", stage)
		if err := eng.Stop(ctx, appProject, "app"); err != nil {
			return testerSetup{}, err
		}
	}
	if err := eng.Up(ctx, appProject, stack.UpOpts{Services: []string{"app"}, WaitTimeout: appReadyWait}); err != nil {
		return testerSetup{}, &ExitError{Code: exitPlayer, Msg: fmt.Sprintf("your app did not turn healthy: %v", err), Err: err}
	}
	return testerSetup{
		project: q.profiles("test"),
		env:     map[string]string{"RQ_APP_URL": "http://app:8000", "RQ_SANDBOX": "services"},
		repo:    env.Repo.Dir,
		image:   "fixture-image",
	}, nil
}

type outcomeKind int

const (
	outcomeStage outcomeKind = iota
	outcomeNoImage
	outcomeTesterError
	outcomeKilled
)

type runInfo struct {
	man     manifest.Manifest
	gate    []string
	nonce   string
	seed    string
	dir     string
	started time.Time
	budget  time.Duration
	speed   float64
	noReset bool
}

type stageOutcome struct {
	id         string
	kind       outcomeKind
	part       results.Part
	sharesPart bool
	code       string
	cause      string
}

// One Tester start may check several Stages. It stops at the first failed one, so the part may lack the later ones.
func (o stageOutcome) perStage(ids []string) []stageOutcome {
	out := []stageOutcome{o}
	if o.kind != outcomeStage {
		return out
	}
	for _, id := range ids[1:] {
		if _, ok := findStage(o.part, id); ok {
			next := o
			next.id, next.sharesPart = id, true
			out = append(out, next)
		}
	}
	return out
}

func (o stageOutcome) stage() results.PartStage {
	s, _ := findStage(o.part, o.id)
	return s
}

func findStage(p results.Part, id string) (results.PartStage, bool) {
	if id == antiCheatRunID {
		return joinAntiCheat(p.AntiCheat)
	}
	for _, s := range slices.Concat(p.Stages, p.AntiCheat, p.Extensions) {
		if s.ID == id {
			return s, true
		}
	}
	return results.PartStage{}, false
}

// The Tester is started once for "AC" but reports each anti-cheat check on its own.
func joinAntiCheat(checks []results.PartStage) (results.PartStage, bool) {
	all := results.PartStage{ID: antiCheatRunID, Status: results.Pass}
	for _, s := range checks {
		if s.Status != results.Pass && all.Status != results.Error {
			all.Status = s.Status
		}
	}
	return all, len(checks) > 0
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

func judge(ids []string, stageDir string, exit int, stderr string) stageOutcome {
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
	for i, id := range ids {
		if _, ok := findStage(part, id); !ok && (i == 0 || part.Status == results.Pass) {
			return testerError("rq.error.tester_panic", fmt.Sprintf("part.json has no Stage %s (Tester exit %d)%s", id, exit, logTail(stderr)))
		}
	}
	return stageOutcome{kind: outcomeStage, part: part}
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
		Stages:           []results.PartStage{},
		Meta:             results.PartMeta{Seed: ri.seed, Nonce: ri.nonce},
	}
	if len(done) > 0 {
		first := done[0]
		p.Version, p.Challenge, p.ChallengeVersion = first.Version, first.Challenge, first.ChallengeVersion
		p.Meta.Seed, p.Meta.Nonce = first.Meta.Seed, first.Meta.Nonce
	}
	entry := func(id string) results.PartStage {
		return results.PartStage{ID: id, Status: results.Error, Requirements: []results.PartRequirement{}}
	}
	switch {
	case stage == antiCheatRunID:
		for _, id := range ri.man.AntiCheat {
			p.AntiCheat = append(p.AntiCheat, entry(id))
		}
	case extensionArg.MatchString(stage):
		p.Extensions = []results.PartStage{entry(stage)}
	default:
		p.Stages = []results.PartStage{entry(stage)}
	}
	return p
}

func writeErrorLog(runDir string, outcomes []stageOutcome) error {
	var b strings.Builder
	for _, o := range outcomes {
		switch o.kind {
		case outcomeNoImage:
			fmt.Fprintf(&b, "%s: Tester image not found\n", o.id)
		case outcomeTesterError, outcomeKilled:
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

// results.Build never lets an Extension change a run's status, so a run of one Extension is judged here.
func extensionStatus(o stageOutcome, run results.Status) results.Status {
	switch {
	case o.passed():
		return results.Pass
	case run == results.Error || o.kind != outcomeStage || o.stage().Status == results.Error:
		return results.Error
	}
	return results.Fail
}

func testReport(outcomes []stageOutcome, file results.File, status results.Status, extension string, latest map[string]string, ri runInfo, elapsed time.Duration, qualityText string) Report {
	var b strings.Builder
	stages := []stageJSON{}
	var antiCheat, extensions []stageJSON
	passed, extensionsPassed := 0, 0
	for _, o := range outcomes {
		switch {
		case o.id == antiCheatRunID:
			antiCheat = o.renderAntiCheat(&b, ri.man.AntiCheat)
		case extensionArg.MatchString(o.id):
			extensions = append(extensions, o.render(&b))
			if o.passed() {
				extensionsPassed++
			}
		default:
			stages = append(stages, o.render(&b))
			if o.passed() {
				passed++
			}
		}
	}
	for _, s := range file.Stages {
		if s.Status == results.NotRun && !slices.ContainsFunc(outcomes, func(o stageOutcome) bool { return o.id == s.ID }) {
			fmt.Fprintf(&b, "%s not run: an earlier Stage failed\n", s.ID)
			stages = append(stages, notRunJSON(s))
		}
	}
	if qualityText != "" {
		b.WriteString(qualityText + "\n")
	}
	what := fmt.Sprintf("%d of %d Stages", passed, len(ri.gate))
	if extension != "" {
		what = "Extension " + extension
	}
	fmt.Fprintf(&b, "%s: %s in %d s", status, what, int(elapsed.Round(time.Second)/time.Second))
	if extension == "" && len(extensions) > 0 {
		fmt.Fprintf(&b, "\nExtensions: %d of %d passed", extensionsPassed, len(extensions))
	}
	exit := exitOK
	switch status {
	case results.Fail:
		exit = exitPlayer
	case results.Error:
		exit = exitFault
	}
	fields := map[string]any{
		"status":               string(status),
		"integrity":            file.Integrity,
		"run_dir":              ri.dir,
		"nonce":                ri.nonce,
		"machine_speed_factor": ri.speed,
	}
	if antiCheat != nil {
		fields["anti_cheat"] = antiCheat
	}
	if extensions != nil {
		fields["extensions"] = extensions
	}
	fields["stages"] = stageList(ri.man, latest, stages)
	return Report{Text: b.String(), Exit: exit, Fields: fields}
}

func stageList(m manifest.Manifest, latest map[string]string, ran []stageJSON) []stageJSON {
	out := []stageJSON{}
	for _, id := range m.StageIDs() {
		if i := slices.IndexFunc(ran, func(s stageJSON) bool { return s.ID == id }); i >= 0 {
			out = append(out, ran[i])
			continue
		}
		status := latest[id]
		if status == "" {
			status = string(results.NotRun)
		}
		out = append(out, stageJSON{ID: id, Status: status, Requirements: []requirementJSON{}})
	}
	return out
}

func notRunJSON(s results.Stage) stageJSON {
	out := stageJSON{ID: s.ID, Status: string(s.Status), Requirements: []requirementJSON{}}
	for _, r := range s.Requirements {
		out.Requirements = append(out.Requirements, requirementJSON{ID: r.ID, Status: string(r.Status), Code: r.Code, Message: r.Message})
	}
	return out
}

func (o stageOutcome) renderAntiCheat(b *strings.Builder, ids []string) []stageJSON {
	var out []stageJSON
	if o.kind != outcomeStage {
		run := o.render(b)
		for _, id := range ids {
			run.ID = id
			out = append(out, run)
		}
		return out
	}
	for _, check := range o.part.AntiCheat {
		o.id = check.ID
		entry := o.render(b)
		for i := range entry.Requirements {
			entry.Requirements[i].Params = nil
		}
		out = append(out, entry)
	}
	return out
}

func (o stageOutcome) render(b *strings.Builder) stageJSON {
	out := stageJSON{ID: o.id, Status: string(results.Error), Requirements: []requirementJSON{}}
	switch o.kind {
	case outcomeNoImage:
		fmt.Fprintf(b, "error: Tester image not found. Run make %s in the rq repo.\n", o.cause)
		return out
	case outcomeTesterError:
		msg, err := results.Render(results.Catalog{}, o.code, map[string]any{"req": o.id}, "en")
		if err != nil {
			msg = o.code
		}
		fmt.Fprintf(b, "%s error: %s\n  code: %s\n  cause: %s\n", o.id, msg, o.code, o.cause)
		out.Code = o.code
		return out
	case outcomeKilled:
		msg := killedMessage()
		fmt.Fprintf(b, "%s error: %s (%s).\n", o.id, msg, o.code)
		out.Code = o.code
		if stageID.MatchString(o.id) {
			out.Requirements = []requirementJSON{{ID: o.id + ".R0", Status: string(results.Error), Code: o.code, Message: msg}}
		}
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

func latestStages(repo practice.Repo, m manifest.Manifest) (map[string]string, error) {
	st, err := repo.State()
	if err != nil {
		return nil, err
	}
	return st.Quest(m.ID).StagesFor(m.ChallengeVersion), nil
}

func currentStage(m manifest.Manifest, latest map[string]string) string {
	for _, id := range m.StageIDs() {
		if latest[id] != string(results.Pass) {
			return id
		}
	}
	return ""
}

func pickStage(m manifest.Manifest, arg string) (string, error) {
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
		fmt.Fprintf(&b, "\n  %s  %s", s.ID, s.Title)
	}
	return "", playerError("%s", b.String())
}

func extensionIDs(m manifest.Manifest) []string {
	var ids []string
	for _, x := range m.Extensions {
		ids = append(ids, x.ID)
	}
	return ids
}

func pickExtension(m manifest.Manifest, arg string) (string, error) {
	id := strings.ToUpper(arg)
	var list strings.Builder
	for _, x := range m.Extensions {
		if x.ID == id {
			return id, nil
		}
		fmt.Fprintf(&list, "\n  %s  %s", x.ID, x.Title)
	}
	if list.Len() == 0 {
		return "", playerError("no Extension %q. This Challenge has no Extensions.", arg)
	}
	return "", playerError("no Extension %q. Extensions:%s", arg, list.String())
}

func recordRun(repo practice.Repo, ri runInfo, outcomes []stageOutcome, status results.Status) error {
	ran := map[string]string{}
	for _, o := range outcomes {
		if st := o.stage().Status; slices.Contains(ri.gate, o.id) && (st == results.Pass || st == results.Fail) {
			ran[o.id] = string(st)
		}
	}
	last := practice.LastRun{Nonce: ri.nonce, Status: string(status), At: ri.started.UTC().Format(time.RFC3339)}
	return repo.UpdateState(func(s *practice.State) {
		s.Quest(ri.man.ID).RecordRun(ri.man.ChallengeVersion, ran, last)
	})
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", &ExitError{Code: exitFault, Msg: fmt.Sprintf("cannot make random bytes: %v", err), Err: err}
	}
	return hex.EncodeToString(buf), nil
}

func gateQuality(ctx context.Context, env Env, q questStack) (map[string]string, string, string, error) {
	outcomes, reason, err := runQualityChecks(ctx, env, q)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", "", err
		}
		var ee *ExitError
		if errors.As(err, &ee) {
			err = errors.New(ee.Msg)
		}
		reason = err.Error()
	}
	if reason != "" {
		return map[string]string{}, "Quality skipped: " + reason, reason, nil
	}
	rep := qualityFileReport(outcomes, "", "")
	text, _ := qualityLines(outcomes)
	return rep.Map(), text, "", nil
}
