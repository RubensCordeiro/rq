package main

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

func stagesRun(f *stacktest.Fake) []string {
	var out []string
	for _, c := range runCalls(f) {
		out = append(out, c.Run.Env["RQ_STAGES"])
	}
	return out
}

func mustRun(t *testing.T, h *harness, want int, args ...string) {
	t.Helper()
	if code := h.run(args...); code != want {
		t.Fatalf("rq %s: exit %d, want %d:\n%s%s", strings.Join(args, " "), code, want, h.stdout.String(), h.stderr.String())
	}
}

func TestWithS1PassedTheCurrentStageIsS2(t *testing.T) {
	h, _, eng := testQuest(t)
	testerByStage(t, eng, bothPass())
	mustRun(t, h, 0, "test", "1")

	mustRun(t, h, 0, "test")

	if got := stagesRun(eng); !slices.Equal(got, []string{"S1", "S2"}) {
		t.Fatalf("stages run %v", got)
	}
	if !strings.HasPrefix(h.stdout.String(), "Current Stage: S2\n") {
		t.Fatalf("stdout:\n%s", h.stdout.String())
	}
}

func threeStageQuest(t *testing.T) (*harness, string, *stacktest.Fake) {
	t.Helper()
	h, repo, eng := testQuest(t)
	writeManifest(t, repo, challengeYML+"  - id: S3\n    name: It lasts\n")
	runs := bothPass()
	s3 := stagePart("S3", results.Pass, passReq("S3.R1"))
	runs["S3"] = stageRun{&s3, 0}
	testerByStage(t, eng, runs)
	return h, repo, eng
}

func writeManifest(t *testing.T, repo, body string) {
	t.Helper()
	path := filepath.Join(repo, "quests", "fixture-hello-counter", "challenge", "challenge.yml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAPassOfS3BeforeS2LeavesTheCurrentStageAtS2(t *testing.T) {
	h, _, eng := threeStageQuest(t)
	mustRun(t, h, 0, "test", "1")
	mustRun(t, h, 0, "test", "3")

	mustRun(t, h, 0, "test")

	if got := stagesRun(eng); !slices.Equal(got, []string{"S1", "S3", "S2"}) {
		t.Fatalf("stages run %v", got)
	}
}

func TestALaterFailureOfAStageUnmarksIt(t *testing.T) {
	h, _, eng := testQuest(t)
	testerByStage(t, eng, bothPass())
	mustRun(t, h, 0, "test", "1")
	testerByStage(t, eng, firstStageFails())
	mustRun(t, h, 1, "test", "1")

	mustRun(t, h, 1, "test")

	if !strings.HasPrefix(h.stdout.String(), "Current Stage: S1\n") {
		t.Fatalf("stdout:\n%s", h.stdout.String())
	}
}

func TestWithEveryStagePassedNothingRunsAndTheMessageSaysSo(t *testing.T) {
	h, repo, eng := testQuest(t)
	testerByStage(t, eng, bothPass())
	mustRun(t, h, 0, "test", "--all")
	before := len(eng.Calls())

	mustRun(t, h, 0, "test")

	if got := h.stdout.String(); got != "Every Stage has passed. Run rq test --all for the whole Gate.\n" {
		t.Errorf("stdout %q", got)
	}
	if after := eng.Calls()[before:]; len(after) != 0 {
		t.Errorf("engine calls %+v", after)
	}
	newestRun(t, repo)
}

func extensionQuest(t *testing.T, status results.Status, exit int, req results.PartRequirement) (*harness, string, *stacktest.Fake) {
	t.Helper()
	h, repo, eng := testQuest(t)
	writeManifest(t, repo, challengeYML+"extensions:\n  - {id: X1, title: It filters}\n")
	runs := bothPass()
	part := stagePart("X1", status, req)
	part.Extensions, part.Stages = part.Stages, []results.PartStage{}
	runs["X1"] = stageRun{&part, exit}
	testerByStage(t, eng, runs)
	return h, repo, eng
}

func stageState(t *testing.T, repo string) map[string]string {
	t.Helper()
	st, err := practice.Repo{Dir: repo}.State()
	if err != nil {
		t.Fatal(err)
	}
	return st.Quest("fixture/hello-counter").Stages
}

func TestX1RunsTheExtensionAloneAndLeavesStageStateAlone(t *testing.T) {
	h, repo, eng := extensionQuest(t, results.Fail, 1, failReq("X1.R1", "--level printed every line", ""))
	mustRun(t, h, 0, "test", "1")

	mustRun(t, h, 1, "test", "X1")

	if got := stagesRun(eng); !slices.Equal(got, []string{"S1", "X1"}) {
		t.Fatalf("stages run %v", got)
	}
	out := h.stdout.String()
	if !strings.Contains(out, "X1.R1 fail: --level printed every line\n") || !strings.Contains(out, "fail: Extension X1 in 0 s") {
		t.Errorf("stdout:\n%s", out)
	}
	if got := stageState(t, repo); !maps.Equal(got, map[string]string{"S1": "pass"}) {
		t.Errorf("stage state %v", got)
	}
}

func TestAnExtensionRunIsNeverQueuedForTheSite(t *testing.T) {
	h, repo, _ := extensionQuest(t, results.Pass, 0, passReq("X1.R1"))

	mustRun(t, h, 0, "test", "x1")

	if !strings.Contains(h.stdout.String(), "pass: Extension X1 in 0 s") {
		t.Errorf("stdout:\n%s", h.stdout.String())
	}
	if queued := (practice.Repo{Dir: repo}).Outbox(); len(queued) != 0 {
		t.Errorf("outbox %v", queued)
	}
}

func TestAnExtensionThatEndsInErrorExitsTwo(t *testing.T) {
	h, _, _ := extensionQuest(t, results.Error, 2, results.PartRequirement{
		Requirement: results.Requirement{ID: "X1.R1", Status: results.Error, Code: "rq.error.tester_panic"},
	})

	mustRun(t, h, 2, "test", "X1")
}

func TestAStageStateFromAnotherChallengeVersionIsIgnored(t *testing.T) {
	h, repo, eng := testQuest(t)
	testerByStage(t, eng, bothPass())
	old := practice.Repo{Dir: repo}
	if err := old.UpdateState(func(s *practice.State) {
		s.Quest("fixture/hello-counter").RecordRun("0.9.0", map[string]string{"S1": "pass", "S2": "pass"}, practice.LastRun{})
	}); err != nil {
		t.Fatal(err)
	}

	mustRun(t, h, 0, "test")

	if got := stagesRun(eng); !slices.Equal(got, []string{"S1"}) {
		t.Fatalf("stages run %v", got)
	}
}

func TestAnUnknownExtensionExitsOneAndListsTheExtensions(t *testing.T) {
	h, _, eng := extensionQuest(t, results.Pass, 0, passReq("X1.R1"))

	mustRun(t, h, 1, "test", "X9")

	if msg := h.stderr.String(); !strings.Contains(msg, `no Extension "X9"`) || !strings.Contains(msg, "X1  It filters") {
		t.Errorf("stderr %q", msg)
	}
	if got := stagesRun(eng); len(got) != 0 {
		t.Errorf("stages run %v", got)
	}
}

func idAndStatus(t *testing.T, out map[string]any, key string) []string {
	t.Helper()
	list, _ := out[key].([]any)
	var got []string
	for _, e := range list {
		s, _ := e.(map[string]any)
		got = append(got, fmt.Sprintf("%v %v", s["id"], s["status"]))
	}
	return got
}

func TestTestJSONHasTheCurrentStageAndTheLatestStatusOfEveryStage(t *testing.T) {
	h, _, _ := threeStageQuest(t)
	mustRun(t, h, 0, "test", "3")

	mustRun(t, h, 0, "test", "--json")

	out := h.json()
	if out["current_stage"] != "S1" {
		t.Errorf("current_stage %v", out["current_stage"])
	}
	if got, want := idAndStatus(t, out, "stages"), []string{"S1 pass", "S2 not_run", "S3 pass"}; !slices.Equal(got, want) {
		t.Errorf("stages %q, want %q", got, want)
	}
}

func TestTestJSONWithEveryStagePassedHasNoCurrentStage(t *testing.T) {
	h, _, eng := testQuest(t)
	testerByStage(t, eng, bothPass())
	mustRun(t, h, 0, "test", "--all")

	mustRun(t, h, 0, "test", "--json")

	out := h.json()
	if v, ok := out["current_stage"]; !ok || v != nil {
		t.Errorf("current_stage %v", v)
	}
	if got, want := idAndStatus(t, out, "stages"), []string{"S1 pass", "S2 pass"}; !slices.Equal(got, want) {
		t.Errorf("stages %q, want %q", got, want)
	}
}

func TestTestJSONListsAnExtensionApartFromTheStages(t *testing.T) {
	h, _, _ := extensionQuest(t, results.Fail, 1, failReq("X1.R1", "wrong", ""))

	mustRun(t, h, 1, "test", "X1", "--json")

	out := h.json()
	if got, want := idAndStatus(t, out, "extensions"), []string{"X1 fail"}; !slices.Equal(got, want) {
		t.Errorf("extensions %q, want %q", got, want)
	}
	if got, want := idAndStatus(t, out, "stages"), []string{"S1 not_run", "S2 not_run"}; !slices.Equal(got, want) {
		t.Errorf("stages %q, want %q", got, want)
	}
	if out["status"] != "fail" || out["current_stage"] != "S1" {
		t.Errorf("status %v current_stage %v", out["status"], out["current_stage"])
	}
}

func TestAStageTheTesterCouldNotCheckKeepsItsEarlierResult(t *testing.T) {
	h, repo, eng := testQuest(t)
	testerByStage(t, eng, bothPass())
	mustRun(t, h, 0, "test", "1")
	testerByStage(t, eng, nil)

	mustRun(t, h, 2, "test", "1")

	if got := stageState(t, repo); !maps.Equal(got, map[string]string{"S1": "pass"}) {
		t.Errorf("stage state %v", got)
	}
}

func TestAllCannotBeCombinedWithAStage(t *testing.T) {
	h, _, eng := testQuest(t)

	mustRun(t, h, 1, "test", "--all", "2")

	if got := stagesRun(eng); len(got) != 0 {
		t.Errorf("stages run %v", got)
	}
}
