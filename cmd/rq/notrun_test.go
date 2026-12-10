package main

import (
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

const describeOutput = `{"run_budget_ms": 120000, "stages": [
  {"id": "S1", "title": "It runs", "requirements": [{"id": "S1.R1", "title": "health"}]},
  {"id": "S2", "title": "It counts", "requirements": [{"id": "S2.R1", "title": "counts"}, {"id": "S2.R2", "title": "keeps"}]}
], "anti_cheat": [], "extensions": []}`

func testerWithDescribe(t *testing.T, eng *stacktest.Fake, runs map[string]stageRun, output string, exit int) {
	t.Helper()
	testerByStage(t, eng, runs)
	stages := eng.RunFunc
	eng.RunFunc = func(o stack.RunOpts) (int, error) {
		if !slices.Equal(o.Args, []string{"describe"}) {
			return stages(o)
		}
		if _, err := io.WriteString(o.Stdout, output); err != nil {
			t.Fatal(err)
		}
		return exit, nil
	}
}

func firstStageFails() map[string]stageRun {
	runs := bothPass()
	bad := stagePart("S1", results.Fail, failReq("S1.R1", "GET /health returned 404, expected 200", ""))
	runs["S1"] = stageRun{&bad, 1}
	return runs
}

func describeCalls(f *stacktest.Fake) []stacktest.Call {
	var out []stacktest.Call
	for _, c := range runCalls(f) {
		if slices.Equal(c.Run.Args, []string{"describe"}) {
			out = append(out, c)
		}
	}
	return out
}

func TestAFailedStageRunsDescribeOnceAndListsTheStagesThatDidNotRun(t *testing.T) {
	h, repo, eng := testQuest(t)
	testerWithDescribe(t, eng, firstStageFails(), describeOutput, 0)

	code := h.run("test", "--all")

	out := h.stdout.String()
	if code != 1 || !strings.Contains(out, "\nS2 not run: an earlier Stage failed\nfail: 0 of 2 Stages") {
		t.Fatalf("exit %d:\n%s%s", code, out, h.stderr.String())
	}
	calls := describeCalls(eng)
	if len(calls) != 1 || calls[0].Run.Service != "test" || !slices.Equal(calls[0].Project.Profiles, []string{"test"}) {
		t.Fatalf("describe calls %+v", calls)
	}
	f, err := results.Read(filepath.Join(newestRun(t, repo), "results.json"))
	if err != nil || f.Status != results.Fail || len(f.Stages) != 2 || f.Stages[1].ID != "S2" ||
		f.Stages[1].Status != results.NotRun || len(f.Stages[1].Requirements) != 2 {
		t.Fatalf("results %+v err %v", f, err)
	}
}

func TestAnUnreadableDescribeLeavesTheEntriesOutAndSaysSoOnce(t *testing.T) {
	cases := map[string]struct {
		output string
		exit   int
		err    error
	}{
		"the container exits non-zero": {output: describeOutput, exit: 2},
		"the container cannot run":     {err: &stack.CommandError{Op: "run", Exit: 125, Tail: "boom"}},
		"the output is not JSON":       {output: "usage: tester"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h, repo, eng := testQuest(t)
			testerByStage(t, eng, firstStageFails())
			stages := eng.RunFunc
			eng.RunFunc = func(o stack.RunOpts) (int, error) {
				if !slices.Equal(o.Args, []string{"describe"}) {
					return stages(o)
				}
				if _, err := io.WriteString(o.Stdout, c.output); err != nil {
					t.Fatal(err)
				}
				return c.exit, c.err
			}

			code := h.run("test", "--all")

			out := h.stdout.String()
			if code != 1 || strings.Count(out, "Could not list the Stages that did not run.\n") != 1 ||
				!strings.Contains(out, "fail: 0 of 2 Stages") || strings.Contains(out, "S2 not run") {
				t.Fatalf("exit %d:\n%s%s", code, out, h.stderr.String())
			}
			f, err := results.Read(filepath.Join(newestRun(t, repo), "results.json"))
			if err != nil || f.Status != results.Fail || len(f.Stages) != 1 {
				t.Fatalf("results %+v err %v", f, err)
			}
		})
	}
}

func TestDescribeRunsOnlyWhenAStageFailedAndStagesRemain(t *testing.T) {
	lastFails := bothPass()
	bad := stagePart("S2", results.Fail, failReq("S2.R1", "wrong", ""))
	lastFails["S2"] = stageRun{&bad, 1}
	firstErrors := bothPass()
	delete(firstErrors, "S1")
	cases := map[string]struct {
		args []string
		runs map[string]stageRun
	}{
		"every Stage passes":        {[]string{"test", "--all"}, bothPass()},
		"one selected Stage passes": {[]string{"test", "1"}, bothPass()},
		"one selected Stage fails":  {[]string{"test", "1"}, firstStageFails()},
		"the last Stage fails":      {[]string{"test", "--all"}, lastFails},
		"a Stage ends in error":     {[]string{"test", "--all"}, firstErrors},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h, repo, eng := testQuest(t)
			testerWithDescribe(t, eng, c.runs, describeOutput, 0)

			h.run(c.args...)

			if n := len(describeCalls(eng)); n != 0 {
				t.Errorf("describe ran %d times", n)
			}
			if out := h.stdout.String(); strings.Contains(out, "not run") {
				t.Errorf("stdout lists a skipped Stage:\n%s", out)
			}
			f, err := results.Read(filepath.Join(newestRun(t, repo), "results.json"))
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range f.Stages {
				if s.Status == results.NotRun {
					t.Errorf("results list %+v", s)
				}
			}
		})
	}
}

func TestTestJSONListsTheStagesThatDidNotRun(t *testing.T) {
	h, _, eng := testQuest(t)
	testerWithDescribe(t, eng, firstStageFails(), describeOutput, 0)

	h.run("test", "--all", "--json")

	out := h.json()
	stages, _ := out["stages"].([]any)
	if out["status"] != "fail" || len(stages) != 2 {
		t.Fatalf("json %v", out)
	}
	s2, _ := stages[1].(map[string]any)
	reqs, _ := s2["requirements"].([]any)
	if s2["id"] != "S2" || s2["status"] != "not_run" || len(reqs) != 2 {
		t.Fatalf("stage %v", s2)
	}
	r, _ := reqs[0].(map[string]any)
	if r["id"] != "S2.R1" || r["status"] != "not_run" || r["code"] != "rq.not_run.earlier_stage" {
		t.Fatalf("requirement %v", r)
	}
}
