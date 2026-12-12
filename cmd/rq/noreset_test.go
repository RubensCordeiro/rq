package main

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

func TestNoResetNeverRecreatesTheLabOrTouchesItsNetworks(t *testing.T) {
	h, _, eng := labTestQuest(t)
	p := labPart("S2", results.Pass, passReq("S2.R1"))
	testerReturns(t, eng, &p, 0)

	mustRun(t, h, 0, "test", "2", "--no-reset", "--no-submit")

	if got, want := labSteps(eng), []string{"Run describe", "Run S2"}; !slices.Equal(got, want) {
		t.Errorf("steps %q, want %q", got, want)
	}
}

func TestNoResetBringsUpALabThatIsDownAndTakesTheBoxOfflineWithoutAReset(t *testing.T) {
	for name, containers := range map[string][]stack.Container{
		"no machines":      nil,
		"stopped machines": {{Service: "box", State: "exited"}, {Service: "datasrv", State: "exited"}},
	} {
		t.Run(name, func(t *testing.T) {
			h, _, eng := labTestQuest(t)
			eng.Containers = containers
			p := labPart("S2", results.Pass, passReq("S2.R1"))
			testerReturns(t, eng, &p, 0)

			mustRun(t, h, 0, "test", "2", "--no-reset", "--no-submit")

			if got, want := labSteps(eng), []string{"up", "Run describe", "disconnect", "Run S2"}; !slices.Equal(got, want) {
				t.Errorf("steps %q, want %q", got, want)
			}
		})
	}
}

func TestNoResetDoesNotRestartThePlayersApp(t *testing.T) {
	h, _, eng := testQuest(t)
	testerByStage(t, eng, bothPass())

	mustRun(t, h, 0, "test", "1", "--no-reset", "--no-submit")

	for _, c := range eng.Calls() {
		if c.Method == "Stop" {
			t.Errorf("the app was stopped: %+v", c)
		}
	}
}

func TestAllWithNoResetStartsTheTesterOnceForTheStagesThenOnceForTheRest(t *testing.T) {
	runs := gateRuns()
	s1 := stagePart("S1", results.Pass, passReq("S1.R1"))
	s2 := stagePart("S2", results.Pass, passReq("S2.R1"))
	s1.Stages = append(s1.Stages, s2.Stages...)
	runs["S1,S2"] = stageRun{&s1, 0}
	h, repo, eng := gateQuest(t, runs)

	mustRun(t, h, 0, "test", "--all", "--no-reset", "--no-submit")

	if got := stagesRun(eng); !slices.Equal(got, []string{"S1,S2", "AC", "X1"}) {
		t.Fatalf("stages run %q", got)
	}
	want := "S1.R1 pass\nS2.R1 pass\nAC1 pass\nX1.R1 pass\n"
	if out := h.stdout.String(); !strings.Contains(out, want) || !strings.Contains(out, ": 2 of 2 Stages") {
		t.Errorf("stdout:\n%s", out)
	}
	if f := runResults(t, repo); len(f.Stages) != 2 || len(f.AntiCheat) != 1 || len(f.Extensions) != 1 {
		t.Errorf("results %+v", f)
	}
	if got := stageState(t, repo); !maps.Equal(got, map[string]string{"S1": "pass", "S2": "pass"}) {
		t.Errorf("stage state %v", got)
	}
}

func TestAFailedStageInsideOneStartFailsTheRunAndMarksTheLaterStagesNotRun(t *testing.T) {
	joined := stagePart("S1", results.Pass, passReq("S1.R1"))
	s2 := stagePart("S2", results.Fail, failReq("S2.R1", "wrong", ""))
	joined.Stages, joined.Status = append(joined.Stages, s2.Stages...), results.Fail
	h, repo, eng := gateQuest(t, nil)
	writeManifest(t, repo, strings.Replace(gateYML, "anti_cheat", "  - id: S3\n    name: It lasts\nanti_cheat", 1))
	testerWithDescribe(t, eng, map[string]stageRun{"S1,S2,S3": {&joined, 1}}, `{"stages": [{"id": "S3", "requirements": [{"id": "S3.R1"}]}]}`, 0)

	mustRun(t, h, 1, "test", "--all", "--no-quality", "--no-reset", "--no-submit")

	if got := stagesRun(eng); !slices.Equal(got, []string{"S1,S2,S3"}) {
		t.Fatalf("stages run %q", got)
	}
	want := "S1.R1 pass\nS2.R1 fail: wrong\nS3 not run: an earlier Stage failed\nfail: 1 of 3 Stages"
	if out := h.stdout.String(); !strings.Contains(out, want) {
		t.Errorf("stdout:\n%s", out)
	}
	f := runResults(t, repo)
	if f.Status != results.Fail || len(f.Stages) != 3 || f.Stages[2].Status != results.NotRun {
		t.Errorf("results %+v", f)
	}
}

func TestAPassingPartThatLacksAStageOfTheStartIsAnError(t *testing.T) {
	onlyS1 := stagePart("S1", results.Pass, passReq("S1.R1"))
	h, _, eng := testQuest(t)
	testerByStage(t, eng, map[string]stageRun{"S1,S2": {&onlyS1, 0}})

	mustRun(t, h, 2, "test", "--all", "--no-reset", "--no-submit")

	if out := h.stdout.String(); !strings.Contains(out, "part.json has no Stage S2") {
		t.Errorf("stdout:\n%s", out)
	}
}

func TestAStartOfSeveralStagesIsGivenTheirStageBudgetsUpToTheRunBudget(t *testing.T) {
	joined := stagePart("S1", results.Pass, passReq("S1.R1"))
	joined.Stages = append(joined.Stages, stagePart("S2", results.Pass, passReq("S2.R1")).Stages...)
	for name, c := range map[string]struct {
		budgets string
		after   time.Duration
	}{
		"two Stages fit the run budget": {"", 135 * time.Second},
		"the run budget is the cap":     {"budgets: {run_s: 90}\n", 105 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			h, repo, eng := testQuest(t)
			writeManifest(t, repo, challengeYML+c.budgets)
			testerByStage(t, eng, map[string]stageRun{"S1,S2": {&joined, 0}})
			var asked []time.Duration
			h.env.After = func(d time.Duration) <-chan time.Time {
				asked = append(asked, d)
				return nil
			}

			mustRun(t, h, 0, "test", "--all", "--no-reset", "--no-submit")

			if !slices.Equal(asked, []time.Duration{c.after}) {
				t.Errorf("waited %v, want %v", asked, c.after)
			}
		})
	}
}

func TestAFullPassWithNoResetIsPartialAndIsQueued(t *testing.T) {
	runs := gateRuns()
	s1 := stagePart("S1", results.Pass, passReq("S1.R1"))
	s1.Stages = append(s1.Stages, stagePart("S2", results.Pass, passReq("S2.R1")).Stages...)
	runs["S1,S2"] = stageRun{&s1, 0}
	h, repo, _ := gateQuest(t, runs)

	mustRun(t, h, 0, "test", "--all", "--no-reset", "--no-submit")

	if out := h.stdout.String(); !strings.Contains(out, "\npartial: 2 of 2 Stages") {
		t.Errorf("stdout:\n%s", out)
	}
	if f := runResults(t, repo); f.Status != results.Partial {
		t.Errorf("status %q", f.Status)
	}
	if got := (outboxCase{repo: repo}).outbox(); len(got) != 1 {
		t.Errorf("outbox %v", got)
	}
}

func TestAnExtensionRunWithNoResetIsPartialAndNeverQueued(t *testing.T) {
	h, repo, eng := gateQuest(t, gateRuns())

	mustRun(t, h, 0, "test", "X1", "--no-reset", "--no-submit")

	if got := stagesRun(eng); !slices.Equal(got, []string{"X1"}) {
		t.Fatalf("stages run %q", got)
	}
	if out := h.stdout.String(); !strings.Contains(out, "\npartial: Extension X1") {
		t.Errorf("stdout:\n%s", out)
	}
	if got := (outboxCase{repo: repo}).outbox(); len(got) != 0 {
		t.Errorf("outbox %v", got)
	}
}

func TestAFailureWithNoResetIsFail(t *testing.T) {
	h, repo, eng := testQuest(t)
	testerByStage(t, eng, firstStageFails())

	mustRun(t, h, 1, "test", "1", "--no-reset", "--no-submit")

	if f := runResults(t, repo); f.Status != results.Fail {
		t.Errorf("status %q", f.Status)
	}
}

func TestNoResetSaysTheRunCannotClearTheQuestBeforeTheStageLines(t *testing.T) {
	h, _, eng := testQuest(t)
	testerByStage(t, eng, bothPass())

	mustRun(t, h, 0, "test", "1", "--no-reset", "--no-submit")

	banner := "Reset skipped (--no-reset). This run cannot clear the Quest.\n"
	before, after, found := strings.Cut(h.stdout.String(), banner)
	if !found || strings.Contains(before, "S1.R1") || !strings.Contains(after, "S1.R1 pass") {
		t.Errorf("stdout:\n%s", h.stdout.String())
	}
}

func TestJSONSaysWhetherTheRunReset(t *testing.T) {
	for _, c := range []struct {
		args  []string
		reset bool
	}{
		{[]string{"test", "1", "--no-reset", "--no-submit", "--json"}, false},
		{[]string{"test", "1", "--no-submit", "--json"}, true},
	} {
		h, _, eng := testQuest(t)
		testerByStage(t, eng, bothPass())

		mustRun(t, h, 0, c.args...)

		if got := h.json()["reset"]; got != c.reset {
			t.Errorf("rq %v: reset %v, want %v", c.args, got, c.reset)
		}
	}
}

func TestNoResetStillRecordsTheHashOfTheQuestsConfig(t *testing.T) {
	h, repo, eng := testQuest(t)
	testerByStage(t, eng, bothPass())
	configHash := func(args ...string) string {
		mustRun(t, h, 0, args...)
		return runResults(t, repo).Meta.ConfigHash
	}
	before := configHash("test", "1", "--no-reset", "--no-submit")
	if err := os.RemoveAll(filepath.Join(repo, ".rq", "run")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(repo, "quests", "fixture-hello-counter", "versions.yml"), "changed: true\n")

	after := configHash("test", "1", "--no-reset", "--no-submit")

	if len(before) != 64 || len(after) != 64 || before == after {
		t.Errorf("config hash %q then %q", before, after)
	}
}

func TestOneStartForAllStagesKeepsBriefsOnlyForTheStagesThatRan(t *testing.T) {
	s1 := stagePart("S1", results.Fail, failReq("S1.R1", "wrong", ""))
	h, repo, eng := testQuest(t)
	writeManifest(t, repo, challengeYML+"  - id: S3\n    name: It lasts\n")
	testerByStage(t, eng, map[string]stageRun{"S1,S2,S3": {&s1, 1}})
	writeBrief(t, repo, "S1", "my words\n")
	writeBrief(t, repo, "S2", "untouched template\n")

	mustRun(t, h, 1, "test", "--all", "--no-reset", "--no-submit", "--json")

	if got := read(t, firstCopy(repo, "S1")); got != "my words\n" {
		t.Errorf("S1 copy = %q", got)
	}
	if _, err := os.Stat(firstCopy(repo, "S2")); err == nil {
		t.Error("S2 never ran, so its Brief must not be kept")
	}
	if got, _ := h.json()["brief_missing"].([]any); len(got) != 0 {
		t.Errorf("brief_missing %v", got)
	}
}

func TestOneStartForAllStagesKeepsTheBriefOfEveryStageThatRan(t *testing.T) {
	joined := stagePart("S1", results.Pass, passReq("S1.R1"))
	joined.Stages = append(joined.Stages, stagePart("S2", results.Pass, passReq("S2.R1")).Stages...)
	h, repo, eng := testQuest(t)
	testerByStage(t, eng, map[string]stageRun{"S1,S2": {&joined, 0}})
	writeBrief(t, repo, "S2", "second words\n")

	mustRun(t, h, 0, "test", "--all", "--no-reset", "--no-submit", "--json")

	if got := read(t, firstCopy(repo, "S2")); got != "second words\n" {
		t.Errorf("S2 copy = %q", got)
	}
	if got := h.json()["brief_missing"]; !reflect.DeepEqual(got, []any{"S1"}) {
		t.Errorf("brief_missing %v", got)
	}
}

func TestTheUsageErrorNamesNoReset(t *testing.T) {
	h, _, _ := testQuest(t)

	mustRun(t, h, 1, "test", "1", "2")

	if msg := h.stderr.String(); !strings.Contains(msg, "usage: rq test [N | X<n> | --all] [--no-reset]") {
		t.Errorf("stderr %q", msg)
	}
}
