package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

const challengeYML = `id: fixture/hello-counter
title: Hello Counter
challenge_version: 1.0.0
stages:
  - id: S1
    name: It runs
  - id: S2
    name: It counts
`

func testQuest(t *testing.T) (*harness, string, *stacktest.Fake) {
	t.Helper()
	h, repo, eng := startedQuest(t, noServices)
	if err := os.WriteFile(filepath.Join(repo, "quests", "fixture-hello-counter", "challenge", "challenge.yml"), []byte(challengeYML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "quests", "fixture-hello-counter", "challenge", "starter"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "quests", "fixture-hello-counter", "challenge", "starter", "app.py"), []byte("print(1)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "rq.yml"), []byte("schema: 1\nplay_language: python-fastapi\nui_language: en\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return h, repo, eng
}

func hostPath(t *testing.T, o stack.RunOpts, container string) string {
	t.Helper()
	for _, m := range o.Mounts {
		host, target, _ := strings.Cut(m, ":")
		if rest, ok := strings.CutPrefix(container, target); ok && (rest == "" || rest[0] == '/') {
			return filepath.Join(host, rest)
		}
	}
	t.Fatalf("no mount covers %s in %v", container, o.Mounts)
	return ""
}

func stagePart(stage string, status results.Status, reqs ...results.PartRequirement) results.Part {
	return results.Part{
		Version: 1, Challenge: "fixture/hello-counter", ChallengeVersion: "1.0.0",
		Status: status, Integrity: results.IntegrityOK,
		Stages: []results.PartStage{{ID: stage, Title: "It runs", Status: status, Requirements: reqs}},
	}
}

func passReq(id string) results.PartRequirement {
	return results.PartRequirement{Requirement: results.Requirement{ID: id, Status: results.Pass}, Title: id}
}

func failReq(id, msg, tip string, detail ...string) results.PartRequirement {
	return results.PartRequirement{
		Requirement: results.Requirement{ID: id, Status: results.Fail, Code: "rq.http.status", Message: msg},
		Title:       id, Tip: tip, Detail: detail,
	}
}

func testerReturns(t *testing.T, eng *stacktest.Fake, part *results.Part, exit int) {
	t.Helper()
	eng.RunFunc = func(o stack.RunOpts) (int, error) {
		if part != nil {
			if err := results.WritePart(hostPath(t, o, o.Env["RQ_OUT"]), *part); err != nil {
				t.Fatal(err)
			}
		}
		return exit, nil
	}
}

func runCalls(f *stacktest.Fake) []stacktest.Call {
	var out []stacktest.Call
	for _, c := range f.Calls() {
		if c.Method == "Run" {
			out = append(out, c)
		}
	}
	return out
}

func TestAFailingPartPrintsTheFailLineAndExitsOne(t *testing.T) {
	h, _, eng := testQuest(t)
	p := stagePart("S1", results.Fail,
		failReq("S1.R1", "GET /health returned 404, expected 200", "serve GET /health", "got body: not found"),
		passReq("S1.R2"))
	testerReturns(t, eng, &p, 1)

	code := h.run("test", "1")

	out := h.stdout.String()
	for _, want := range []string{
		"fixture/hello-counter", "1.0.0", "S1",
		"S1.R1 fail: GET /health returned 404, expected 200",
		"tip: serve GET /health", "got body: not found",
		"S1.R2 pass",
		"fail: 0 of 2 Stages in 0 s",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if code != 1 {
		t.Fatalf("exit %d:\n%s%s", code, out, h.stderr.String())
	}
}

func TestAPassingPartPrintsPassLinesAndExitsZero(t *testing.T) {
	h, _, eng := testQuest(t)
	p := stagePart("S1", results.Pass, passReq("S1.R1"), passReq("S1.R2"))
	testerReturns(t, eng, &p, 0)

	code := h.run("test", "S1")

	out := h.stdout.String()
	if code != 0 || !strings.Contains(out, "S1.R1 pass\n") || !strings.Contains(out, "S1.R2 pass\n") || !strings.Contains(out, "partial: 1 of 2 Stages in 0 s") {
		t.Fatalf("exit %d:\n%s%s", code, out, h.stderr.String())
	}
}

func TestAMissingPartIsAnErrorWithACauseAndExitTwo(t *testing.T) {
	h, _, eng := testQuest(t)
	testerReturns(t, eng, nil, 2)

	code := h.run("test", "1")

	out := h.stdout.String()
	if code != 2 || !strings.Contains(out, "error") || !strings.Contains(out, "the Tester crashed in S1") || !strings.Contains(out, "no part.json") {
		t.Fatalf("exit %d:\n%s%s", code, out, h.stderr.String())
	}
}

func TestAnExitCodeThatDisagreesWithThePartIsAnError(t *testing.T) {
	h, _, eng := testQuest(t)
	p := stagePart("S1", results.Pass, passReq("S1.R1"))
	testerReturns(t, eng, &p, 1)

	code := h.run("test", "1")

	if code != 2 || !strings.Contains(h.stdout.String(), "the Tester crashed in S1") || !strings.Contains(h.stdout.String(), "exit 1") {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}
}

func TestAnUnreadablePartIsAnError(t *testing.T) {
	h, _, eng := testQuest(t)
	eng.RunFunc = func(o stack.RunOpts) (int, error) {
		dir := hostPath(t, o, o.Env["RQ_OUT"])
		return 0, os.WriteFile(filepath.Join(dir, "part.json"), []byte("{nope"), 0o644)
	}

	code := h.run("test", "1")

	if code != 2 || !strings.Contains(h.stdout.String(), "part.json") {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}
}

func TestAMissingTesterImageExitsTwoWithTheMakeHint(t *testing.T) {
	h, _, eng := testQuest(t)
	eng.RunFunc = func(o stack.RunOpts) (int, error) {
		_, _ = o.Stderr.Write([]byte("Error response from daemon: No such image: rq-fixture-hello-counter-tester:local\n"))
		return 1, nil
	}

	code := h.run("test", "1")

	if code != 2 || !strings.Contains(h.stdout.String()+h.stderr.String(), "Tester image not found. Run make fixture-image in the rq repo.") {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}
}

func TestTheTesterGetsItsEnvironmentAndMounts(t *testing.T) {
	h, repo, eng := testQuest(t)
	p := stagePart("S2", results.Pass, passReq("S2.R1"))
	testerReturns(t, eng, &p, 0)

	if code := h.run("test", "2"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}

	runs := runCalls(eng)
	if len(runs) != 1 {
		t.Fatalf("want one run, got %+v", eng.Calls())
	}
	o := runs[0].Run
	if o.Service != "test" || !slices.Equal(runs[0].Project.Profiles, []string{"test"}) {
		t.Fatalf("service %q profiles %v", o.Service, runs[0].Project.Profiles)
	}
	nonce := o.Env["RQ_NONCE"]
	if len(nonce) < 16 || o.Env["RQ_SEED"] == "" {
		t.Fatalf("nonce %q seed %q", nonce, o.Env["RQ_SEED"])
	}
	for k, want := range map[string]string{
		"RQ_STAGES": "S2", "RQ_APP_URL": "http://app:8000", "RQ_SANDBOX": "services",
		"RQ_BUDGET_MS": "60000", "RQ_OUT": "/out/S2", "RQ_REPO": "/repo",
	} {
		if o.Env[k] != want {
			t.Errorf("%s = %q, want %q", k, o.Env[k], want)
		}
	}
	runDir := filepath.Join(repo, ".rq", "run", nonce)
	wantMounts := []string{runDir + ":/out", repo + ":/repo:ro"}
	if !slices.Equal(o.Mounts, wantMounts) {
		t.Errorf("mounts %v, want %v", o.Mounts, wantMounts)
	}
	if !strings.Contains(h.stdout.String(), nonce[:8]) || strings.Contains(h.stdout.String(), nonce[:9]) {
		t.Errorf("header should show exactly the first 8 characters of %s:\n%s", nonce, h.stdout.String())
	}
}

func TestTheAppRestartsColdBeforeTheStage(t *testing.T) {
	h, _, eng := testQuest(t)
	p := stagePart("S1", results.Pass, passReq("S1.R1"))
	testerReturns(t, eng, &p, 0)

	if code := h.run("test", "1"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}

	var order []string
	for _, c := range eng.Calls() {
		switch c.Method {
		case "Stop":
			order = append(order, "stop "+strings.Join(c.Stop, ","))
		case "Up":
			order = append(order, "up "+strings.Join(c.Up.Services, ",")+" "+strings.Join(c.Project.Profiles, ","))
		case "Run":
			order = append(order, "run")
		}
	}
	want := []string{"stop app", "up app app", "run"}
	if !slices.Equal(order, want) {
		t.Fatalf("order %v, want %v", order, want)
	}
}

func TestAnAppThatNeverTurnsHealthyIsAPlayerErrorAndTheTesterDoesNotRun(t *testing.T) {
	h, _, eng := testQuest(t)
	eng.UpErr = &stack.CommandError{Op: "up", Exit: 1, Tail: "app is unhealthy"}

	code := h.run("test", "1")

	if code != 1 || len(runCalls(eng)) != 0 || !strings.Contains(h.stderr.String(), "app is unhealthy") {
		t.Fatalf("exit %d runs %d:\n%s%s", code, len(runCalls(eng)), h.stdout.String(), h.stderr.String())
	}
}

func TestDockerUnreachableExitsTwoBeforeAnythingElse(t *testing.T) {
	h, repo, eng := testQuest(t)
	eng.VersionErr = &stack.Problem{Kind: stack.EngineUnreachable, Detail: "cannot connect"}

	code := h.run("test", "1")

	if code != 2 || !strings.Contains(h.stderr.String(), "engine not reachable") {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}
	for _, c := range eng.Calls() {
		if c.Method != "Version" {
			t.Fatalf("unexpected call %+v", c)
		}
	}
	if _, err := os.Stat(filepath.Join(repo, ".rq", "run")); err == nil {
		t.Fatal("no run folder should be made")
	}
}

func TestAnUnknownStageExitsOneAndListsTheStages(t *testing.T) {
	h, _, eng := testQuest(t)

	code := h.run("test", "9")

	msg := h.stderr.String()
	if code != 1 || !strings.Contains(msg, "S1") || !strings.Contains(msg, "It counts") {
		t.Fatalf("exit %d:\n%s", code, msg)
	}
	if len(runCalls(eng)) != 0 {
		t.Fatal("nothing should run")
	}
}

func TestTestJSONHasTheStageAndRequirements(t *testing.T) {
	h, _, eng := testQuest(t)
	p := stagePart("S1", results.Fail, failReq("S1.R1", "GET /health returned 404, expected 200", ""), passReq("S1.R2"))
	testerReturns(t, eng, &p, 1)

	h.run("test", "1", "--json")

	out := h.json()
	stages, _ := out["stages"].([]any)
	s1, _ := stages[0].(map[string]any)
	reqs, _ := s1["requirements"].([]any)
	r1, _ := reqs[0].(map[string]any)
	if out["ok"] != false || out["exit"] != float64(1) || out["status"] != "fail" || out["integrity"] != "ok" ||
		len(stages) != 2 || s1["id"] != "S1" || s1["status"] != "fail" || len(reqs) != 2 || r1["id"] != "S1.R1" || r1["code"] != "rq.http.status" {
		t.Fatalf("json %v", out)
	}
	if dir, _ := out["run_dir"].(string); !strings.Contains(dir, filepath.Join(".rq", "run")) {
		t.Fatalf("run_dir %v", out["run_dir"])
	}
}

func TestATesterThatRunsOverTheBudgetIsKilledAndReportedAsATimeout(t *testing.T) {
	h, _, eng := testQuest(t)
	eng.RunHangs = true
	h.env.TesterHardStop = 50 * time.Millisecond

	code := h.run("test", "1")

	out := h.stdout.String()
	if code != 2 || !strings.Contains(out, "the Tester itself ran out of time in S1") {
		t.Fatalf("exit %d:\n%s%s", code, out, h.stderr.String())
	}
}

type stageRun struct {
	part *results.Part
	exit int
}

func testerByStage(t *testing.T, eng *stacktest.Fake, runs map[string]stageRun) {
	t.Helper()
	eng.RunFunc = func(o stack.RunOpts) (int, error) {
		r, ok := runs[o.Env["RQ_STAGES"]]
		if !ok || r.part == nil {
			return 2, nil
		}
		p := *r.part
		p.Meta.Nonce, p.Meta.Seed = o.Env["RQ_NONCE"], o.Env["RQ_SEED"]
		if err := results.WritePart(hostPath(t, o, o.Env["RQ_OUT"]), p); err != nil {
			t.Fatal(err)
		}
		return r.exit, nil
	}
}

func bothPass() map[string]stageRun {
	s1 := stagePart("S1", results.Pass, passReq("S1.R1"), passReq("S1.R2"))
	s2 := stagePart("S2", results.Pass, passReq("S2.R1"), passReq("S2.R2"))
	return map[string]stageRun{"S1": {&s1, 0}, "S2": {&s2, 0}}
}

func newestRun(t *testing.T, repo string) string {
	t.Helper()
	dirs, _ := filepath.Glob(filepath.Join(repo, ".rq", "run", "*"))
	if len(dirs) != 1 {
		t.Fatalf("want one run folder, got %v", dirs)
	}
	return dirs[0]
}

func TestAllRunsEveryStageInOrderAndPasses(t *testing.T) {
	h, repo, eng := testQuest(t)
	runs := bothPass()
	testerByStage(t, eng, runs)

	code := h.run("test", "--all")

	out := h.stdout.String()
	if code != 0 || !strings.Contains(out, "pass: 2 of 2 Stages in 0 s") || !strings.Contains(out, "S2.R2 pass") {
		t.Fatalf("exit %d:\n%s%s", code, out, h.stderr.String())
	}
	var stages []string
	for _, c := range runCalls(eng) {
		stages = append(stages, c.Run.Env["RQ_STAGES"])
	}
	if !slices.Equal(stages, []string{"S1", "S2"}) {
		t.Fatalf("stages run %v", stages)
	}
	f, err := results.Read(filepath.Join(newestRun(t, repo), "results.json"))
	if err != nil || f.Status != results.Pass || len(f.Stages) != 2 || f.PlayLanguage != "python-fastapi" {
		t.Fatalf("results %+v err %v", f, err)
	}
}

func TestAFailedFirstStageStopsTheRunAndGivesFail(t *testing.T) {
	h, repo, eng := testQuest(t)
	runs := bothPass()
	bad := stagePart("S1", results.Fail, failReq("S1.R1", "GET /health returned 404, expected 200", ""))
	runs["S1"] = stageRun{&bad, 1}
	testerByStage(t, eng, runs)

	code := h.run("test", "--all")

	if code != 1 || len(runCalls(eng))-len(describeCalls(eng)) != 1 || !strings.Contains(h.stdout.String(), "fail: 0 of 2 Stages") {
		t.Fatalf("exit %d runs %d:\n%s%s", code, len(runCalls(eng)), h.stdout.String(), h.stderr.String())
	}
	f, err := results.Read(filepath.Join(newestRun(t, repo), "results.json"))
	if err != nil || f.Status != results.Fail || len(f.Stages) != 1 || f.Stages[0].Status != results.Fail {
		t.Fatalf("results %+v err %v", f, err)
	}
}

func TestAOneStageRunThatPassesIsPartialAndExitsZero(t *testing.T) {
	h, repo, eng := testQuest(t)
	runs := bothPass()
	testerByStage(t, eng, runs)

	code := h.run("test", "1")

	if code != 0 || !strings.Contains(h.stdout.String(), "partial: 1 of 2 Stages") {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}
	f, _ := results.Read(filepath.Join(newestRun(t, repo), "results.json"))
	if f.Status != results.Partial {
		t.Fatalf("status %s", f.Status)
	}
}

func TestResultsJSONIsTheBytesBuildReturned(t *testing.T) {
	h, repo, eng := testQuest(t)
	runs := bothPass()
	testerByStage(t, eng, runs)

	h.run("test", "--all")

	got, err := os.ReadFile(filepath.Join(newestRun(t, repo), "results.json"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := results.Read(filepath.Join(newestRun(t, repo), "results.json"))
	if err != nil {
		t.Fatal(err)
	}
	again, err := results.Marshal(f)
	if err != nil || string(again) != string(got) {
		t.Fatalf("file is not in the canonical form:\n%s", got)
	}
	if f.Meta.ConfigHash == "" || f.Meta.RepoTreeHash == "" || f.Meta.StartedAt != "2026-01-02T03:04:05Z" {
		t.Fatalf("meta %+v", f.Meta)
	}
}

func TestStateRecordsTheStatusOfEachStageAndTheLastRun(t *testing.T) {
	h, repo, eng := testQuest(t)
	runs := bothPass()
	bad := stagePart("S2", results.Fail, failReq("S2.R1", "wrong", ""))
	runs["S2"] = stageRun{&bad, 1}
	testerByStage(t, eng, runs)

	h.run("test", "--all")

	data, err := os.ReadFile(filepath.Join(repo, ".rq", "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		ActiveQuest string `json:"active_quest"`
		Quests      map[string]struct {
			Stages  map[string]string `json:"stages"`
			LastRun struct {
				Nonce  string `json:"nonce"`
				Status string `json:"status"`
			} `json:"last_run"`
		} `json:"quests"`
	}
	if err := json.Unmarshal(data, &st); err != nil {
		t.Fatal(err)
	}
	q := st.Quests["fixture/hello-counter"]
	if st.ActiveQuest != "fixture/hello-counter" || !maps.Equal(q.Stages, map[string]string{"S1": "pass", "S2": "fail"}) ||
		q.LastRun.Status != "fail" || !strings.HasSuffix(newestRun(t, repo), q.LastRun.Nonce) {
		t.Fatalf("state %s", data)
	}
}

func TestAnErrorRunStillWritesAResultsFileMarkedError(t *testing.T) {
	h, repo, eng := testQuest(t)
	runs := bothPass()
	delete(runs, "S2")
	testerByStage(t, eng, runs)

	code := h.run("test", "--all")

	if code != 2 || !strings.Contains(h.stdout.String(), "error: 1 of 2 Stages") {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}
	f, err := results.Read(filepath.Join(newestRun(t, repo), "results.json"))
	if err != nil || f.Status != results.Error || len(f.Stages) != 2 || f.Stages[1].Status != results.Error {
		t.Fatalf("results %+v err %v", f, err)
	}
	if _, err := os.Stat(filepath.Join(newestRun(t, repo), "tester.log")); err != nil {
		t.Fatalf("the cause should be kept: %v", err)
	}
}

func treeHash(t *testing.T, h *harness, repo string) string {
	t.Helper()
	runs := bothPass()
	testerByStage(t, h.env.Engine.(*stacktest.Fake), runs)
	if code := h.run("test", "1"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}
	dirs, _ := filepath.Glob(filepath.Join(repo, ".rq", "run", "*", "results.json"))
	newest := dirs[0]
	for _, d := range dirs {
		if fi, _ := os.Stat(d); fi != nil {
			if ni, _ := os.Stat(newest); fi.ModTime().After(ni.ModTime()) {
				newest = d
			}
		}
	}
	f, err := results.Read(newest)
	if err != nil {
		t.Fatal(err)
	}
	return f.Meta.RepoTreeHash
}

func TestChangingAStarterFileChangesTheRepoTreeHash(t *testing.T) {
	h, repo, _ := testQuest(t)
	before := treeHash(t, h, repo)
	app := filepath.Join(repo, "quests", "fixture-hello-counter", "challenge", "starter", "app.py")
	if err := os.WriteFile(app, []byte("print(2)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	after := treeHash(t, h, repo)
	empty := sha256.Sum256(nil)
	if before == after || before == hex.EncodeToString(empty[:]) {
		t.Fatalf("before %s after %s", before, after)
	}
}

func TestASymlinkedStarterIsHashedByItsContent(t *testing.T) {
	h, repo, _ := testQuest(t)
	plain := treeHash(t, h, repo)
	challenge := filepath.Join(repo, "quests", "fixture-hello-counter", "challenge")
	real := filepath.Join(challenge, "starters-real")
	if err := os.Rename(filepath.Join(challenge, "starter"), real); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("starters-real", filepath.Join(challenge, "starter")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if linked := treeHash(t, h, repo); linked != plain {
		t.Fatalf("symlinked %s, plain %s", linked, plain)
	}
}

func TestAMissingStarterIsAnErrorNotTheEmptyHash(t *testing.T) {
	h, repo, eng := testQuest(t)
	if err := os.RemoveAll(filepath.Join(repo, "quests", "fixture-hello-counter", "challenge", "starter")); err != nil {
		t.Fatal(err)
	}
	testerByStage(t, eng, bothPass())

	code := h.run("test", "1")

	if code != 2 || !strings.Contains(h.stderr.String(), "challenge/starter") {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}
}

func TestTheTesterRunsAsTheHostUser(t *testing.T) {
	h, _, eng := testQuest(t)
	p := stagePart("S1", results.Pass, passReq("S1.R1"))
	testerReturns(t, eng, &p, 0)

	h.run("test", "1")

	runs := runCalls(eng)
	want := strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid())
	if len(runs) == 0 || runs[0].Run.User != want {
		t.Fatalf("want the Tester run with user %q, got %+v", want, runs)
	}
}
