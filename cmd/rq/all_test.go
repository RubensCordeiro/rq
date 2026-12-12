package main

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

const gateYML = challengeYML + `anti_cheat: [AC1]
extensions:
  - {id: X1, title: It filters}
`

func antiCheatRun(status results.Status, exit int, req results.PartRequirement) stageRun {
	p := stagePart("AC1", status, req)
	p.AntiCheat, p.Stages = p.Stages, []results.PartStage{}
	return stageRun{&p, exit}
}

func extensionRun(id string, status results.Status, exit int, req results.PartRequirement) stageRun {
	p := stagePart(id, status, req)
	p.Extensions, p.Stages = p.Stages, []results.PartStage{}
	return stageRun{&p, exit}
}

func gateRuns() map[string]stageRun {
	runs := bothPass()
	runs["AC"] = antiCheatRun(results.Pass, 0, passReq("AC1"))
	runs["X1"] = extensionRun("X1", results.Pass, 0, passReq("X1.R1"))
	return runs
}

func gateQuest(t *testing.T, runs map[string]stageRun) (*harness, string, *stacktest.Fake) {
	t.Helper()
	h, repo, eng := testQuest(t)
	writeManifest(t, repo, gateYML)
	testerByStage(t, eng, runs)
	return h, repo, eng
}

func runResults(t *testing.T, repo string) results.File {
	t.Helper()
	f, err := results.Read(filepath.Join(newestRun(t, repo), "results.json"))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestAllStagesTheAntiCheatCheckAndTheExtensionPassingGiveAPass(t *testing.T) {
	h, repo, eng := gateQuest(t, gateRuns())

	mustRun(t, h, 0, "test", "--all", "--no-quality", "--no-submit")

	if got := stagesRun(eng); !slices.Equal(got, []string{"S1", "S2", "AC", "X1"}) {
		t.Fatalf("stages run %v", got)
	}
	want := "S2.R2 pass\nAC1 pass\nX1.R1 pass\npass: 2 of 2 Stages in 0 s\nExtensions: 1 of 1 passed\n"
	if out := h.stdout.String(); !strings.HasSuffix(out, want+debriefsLater) {
		t.Errorf("stdout:\n%s", out)
	}
	f := runResults(t, repo)
	if f.Status != results.Pass || len(f.Stages) != 2 || len(f.AntiCheat) != 1 || len(f.Extensions) != 1 {
		t.Errorf("results %+v", f)
	}
}

func TestTheGateIncludesAC1SoPassingEveryStageAloneIsOnlyPartial(t *testing.T) {
	h, repo, eng := testQuest(t)
	writeManifest(t, repo, "id: fixture/hello-counter\nchallenge_version: 1.0.0\nstages:\n  - id: S1\n    name: It runs\nanti_cheat: [AC1]\n")
	testerByStage(t, eng, gateRuns())

	mustRun(t, h, 0, "test", "1", "--no-submit")

	if f := runResults(t, repo); f.Status != results.Partial {
		t.Errorf("status %q", f.Status)
	}
}

func TestAFailedStage2SkipsTheLaterStagesTheAntiCheatCheckAndTheExtensions(t *testing.T) {
	runs := gateRuns()
	bad := stagePart("S2", results.Fail, failReq("S2.R1", "wrong", ""))
	runs["S2"] = stageRun{&bad, 1}
	h, repo, eng := gateQuest(t, runs)
	writeManifest(t, repo, strings.Replace(gateYML, "anti_cheat", "  - id: S3\n    name: It lasts\nanti_cheat", 1))
	testerWithDescribe(t, eng, runs, `{"stages": [{"id": "S3", "requirements": [{"id": "S3.R1"}]}]}`, 0)

	mustRun(t, h, 1, "test", "--all", "--no-quality", "--no-submit")

	if got := stagesRun(eng); !slices.Equal(got, []string{"S1", "S2"}) {
		t.Fatalf("stages run %v", got)
	}
	want := "S3 not run: an earlier Stage failed\nfail: 1 of 3 Stages in 0 s\n"
	if out := h.stdout.String(); !strings.HasSuffix(out, want+debriefsLater) {
		t.Errorf("stdout:\n%s", out)
	}
	f := runResults(t, repo)
	if f.Status != results.Fail || len(f.Stages) != 3 || f.Stages[2].Status != results.NotRun || len(f.AntiCheat) != 0 || len(f.Extensions) != 0 {
		t.Errorf("results %+v", f)
	}
	if got := stageState(t, repo); !maps.Equal(got, map[string]string{"S1": "pass", "S2": "fail"}) {
		t.Errorf("stage state %v", got)
	}
}

func failedAC1() stageRun {
	return antiCheatRun(results.Fail, 1, failReq("AC1", "the command answered like fixed data", ""))
}

func TestAFailedAC1PrintsOnlyItsLineFailsTheRunAndRunsNoExtension(t *testing.T) {
	runs := gateRuns()
	runs["AC"] = failedAC1()
	h, repo, eng := gateQuest(t, runs)

	mustRun(t, h, 1, "test", "--all", "--no-quality", "--no-submit")

	if got := stagesRun(eng); !slices.Equal(got, []string{"S1", "S2", "AC"}) {
		t.Fatalf("stages run %v", got)
	}
	want := "S2.R2 pass\nAC1 fail: the command answered like fixed data\nfail: 2 of 2 Stages in 0 s\n"
	if out := h.stdout.String(); !strings.HasSuffix(out, want+debriefsLater) {
		t.Errorf("stdout:\n%s", out)
	}
	if f := runResults(t, repo); f.Status != results.Fail || len(f.Stages) != 2 || len(f.Extensions) != 0 {
		t.Errorf("results %+v", f)
	}
	if got := stageState(t, repo); !maps.Equal(got, map[string]string{"S1": "pass", "S2": "pass"}) {
		t.Errorf("stage state %v", got)
	}
}

func TestAFailedX1IsShownAndLeavesTheStatusPass(t *testing.T) {
	runs := gateRuns()
	runs["X1"] = extensionRun("X1", results.Fail, 1, failReq("X1.R1", "--level printed every line", ""))
	h, repo, _ := gateQuest(t, runs)

	mustRun(t, h, 0, "test", "--all", "--no-quality", "--no-submit")

	want := "AC1 pass\nX1.R1 fail: --level printed every line\npass: 2 of 2 Stages in 0 s\nExtensions: 0 of 1 passed\n"
	if out := h.stdout.String(); !strings.HasSuffix(out, want+debriefsLater) {
		t.Errorf("stdout:\n%s", out)
	}
	if f := runResults(t, repo); f.Status != results.Pass || len(f.Extensions) != 1 || f.Extensions[0].Status != results.Fail {
		t.Errorf("results %+v", f)
	}
}

func TestTheLabIsResetBeforeTheAntiCheatCheckAndBeforeEachExtension(t *testing.T) {
	h, repo, eng := labTestQuest(t)
	manifest := labChallengeYML + "anti_cheat: [AC1]\nextensions:\n  - {id: X1, title: One}\n  - {id: X2, title: Two}\n"
	if err := os.WriteFile(filepath.Join(repo, "quests", "fixture-lab", "challenge", "challenge.yml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	runs := gateRuns()
	runs["X1"] = extensionRun("X1", results.Fail, 1, failReq("X1.R1", "wrong", ""))
	runs["X2"] = extensionRun("X2", results.Pass, 0, passReq("X2.R1"))
	for _, r := range runs {
		r.part.Challenge = "fixture/lab"
	}
	testerByStage(t, eng, runs)

	mustRun(t, h, 0, "test", "--all", "--no-quality", "--no-submit")

	want := []string{"Run describe"}
	for _, id := range []string{"S1", "S2", "AC", "X1", "X2"} {
		want = append(want, "recreate", "disconnect", "Run "+id)
	}
	if got := labSteps(eng); !slices.Equal(got, want) {
		t.Errorf("steps %q, want %q", got, want)
	}
}

func TestAllWithAStageNumberOrAnExtensionIDExitsOneAndSaysTheyCannotBeCombined(t *testing.T) {
	for _, arg := range []string{"2", "X1"} {
		t.Run(arg, func(t *testing.T) {
			h, _, eng := gateQuest(t, gateRuns())

			mustRun(t, h, 1, "test", "--all", arg)

			if msg := h.stderr.String(); !strings.Contains(msg, "--all cannot be combined with a Stage number or an Extension id") {
				t.Errorf("stderr %q", msg)
			}
			if got := stagesRun(eng); len(got) != 0 {
				t.Errorf("stages run %v", got)
			}
		})
	}
}

func TestNoQualityIsAcceptedWithAll(t *testing.T) {
	h, _, _ := gateQuest(t, gateRuns())

	mustRun(t, h, 0, "test", "--all", "--no-quality", "--no-submit")
}

func TestATesterThatDiesInAnExtensionIsListedUnderExtensionsAndLeavesTheStatusPass(t *testing.T) {
	runs := gateRuns()
	delete(runs, "X1")
	h, repo, _ := gateQuest(t, runs)

	mustRun(t, h, 0, "test", "--all", "--no-quality", "--no-submit")

	out := h.stdout.String()
	if !strings.Contains(out, "X1 error: the Tester crashed in X1") || !strings.HasSuffix(out, "pass: 2 of 2 Stages in 0 s\nExtensions: 0 of 1 passed\n"+debriefsLater) {
		t.Errorf("stdout:\n%s", out)
	}
	f := runResults(t, repo)
	if f.Status != results.Pass || len(f.Stages) != 2 || len(f.Extensions) != 1 || f.Extensions[0].ID != "X1" || f.Extensions[0].Status != results.Error {
		t.Errorf("results %+v", f)
	}
}

func TestATesterThatDiesInTheAntiCheatRunIsAnErrorListedUnderAntiCheat(t *testing.T) {
	runs := gateRuns()
	delete(runs, "AC")
	h, repo, eng := gateQuest(t, runs)

	mustRun(t, h, 2, "test", "--all", "--no-quality", "--no-submit")

	if got := stagesRun(eng); !slices.Equal(got, []string{"S1", "S2", "AC"}) {
		t.Fatalf("stages run %v", got)
	}
	f := runResults(t, repo)
	if f.Status != results.Error || len(f.Stages) != 2 || len(f.AntiCheat) != 1 || f.AntiCheat[0].ID != "AC1" || f.AntiCheat[0].Status != results.Error {
		t.Errorf("results %+v", f)
	}
}

func TestAllJSONListsTheAntiCheatCheckAndTheExtensionsApartFromTheStages(t *testing.T) {
	h, _, _ := gateQuest(t, gateRuns())

	mustRun(t, h, 0, "test", "--all", "--no-quality", "--no-submit", "--json")

	out := h.json()
	for key, want := range map[string][]string{
		"stages":     {"S1 pass", "S2 pass"},
		"anti_cheat": {"AC1 pass"},
		"extensions": {"X1 pass"},
	} {
		if got := idAndStatus(t, out, key); !slices.Equal(got, want) {
			t.Errorf("%s %q, want %q", key, got, want)
		}
	}
}
