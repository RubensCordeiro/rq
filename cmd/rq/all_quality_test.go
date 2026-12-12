package main

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

func allQualityQuest(t *testing.T, runs map[string]stageRun, tools map[string]toolResult) (*harness, string, *stacktest.Fake) {
	t.Helper()
	h, repo, eng := gateQuest(t, runs)
	starter := filepath.Join(repo, "quests", "fixture-hello-counter", "challenge", "starter")
	if err := os.WriteFile(filepath.Join(starter, "quality.yml"), []byte(qualityYML), 0o644); err != nil {
		t.Fatal(err)
	}
	tester := eng.RunFunc
	eng.RunFunc = func(o stack.RunOpts) (int, error) {
		if len(o.Args) < 3 || o.Args[0] != "sh" {
			return tester(o)
		}
		r := tools[o.Args[2]]
		fmt.Fprint(o.Stdout, r.output)
		return r.exit, nil
	}
	return h, repo, eng
}

func qualityRuns(eng *stacktest.Fake) []string {
	var out []string
	for _, c := range appRuns(eng) {
		if len(c.Run.Args) == 3 && c.Run.Args[0] == "sh" {
			out = append(out, c.Run.Args[2])
		}
	}
	return out
}

var sloppyTools = map[string]toolResult{
	"run-lint":  {1, "app/main.py:7:5: F401 unused import\n"},
	"run-types": {3, "app/main.py:12: error: Incompatible types\n"},
}

func TestAllQuality(t *testing.T) {
	t.Run("joins five statuses", func(t *testing.T) {
		h, repo, eng := allQualityQuest(t, gateRuns(), sloppyTools)

		mustRun(t, h, 0, "test", "--all", "--no-submit")

		want := map[string]string{"Q1": "fail", "Q2": "warn", "Q3": "pass", "Q4": "pass", "Q5": "pass"}
		if got := runResults(t, repo).Quality; !maps.Equal(got, want) {
			t.Errorf("quality %v", got)
		}
		wantRuns := []string{"run-lint", "run-types", "run-complexity", "run-structure", "run-tests"}
		if got := qualityRuns(eng); !slices.Equal(got, wantRuns) {
			t.Errorf("checks run %v", got)
		}
	})

	t.Run("prints the Quality lines after the Stage lines and before the summary", func(t *testing.T) {
		h, _, _ := allQualityQuest(t, gateRuns(), sloppyTools)

		mustRun(t, h, 0, "test", "--all", "--no-submit")

		out := h.stdout.String()
		x1, q1, sum := strings.Index(out, "X1.R1 pass"), strings.Index(out, "Q1 lint: fail"), strings.Index(out, "pass: 2 of 2 Stages")
		if x1 < 0 || q1 < x1 || sum < q1 || !strings.Contains(out, "Quality: 3 pass, 1 warn, 1 fail.") {
			t.Errorf("stdout:\n%s", out)
		}
	})

	t.Run("a failing Stage still records Quality", func(t *testing.T) {
		runs := gateRuns()
		bad := stagePart("S2", results.Fail, failReq("S2.R1", "wrong", ""))
		runs["S2"] = stageRun{&bad, 1}
		h, repo, _ := allQualityQuest(t, runs, sloppyTools)

		mustRun(t, h, 1, "test", "--all", "--no-submit")

		f := runResults(t, repo)
		if f.Status != results.Fail || f.Quality["Q1"] != "fail" || len(f.Quality) != 5 {
			t.Errorf("status %q quality %v", f.Status, f.Quality)
		}
	})

	t.Run("no quality leaves empty map", func(t *testing.T) {
		h, repo, eng := allQualityQuest(t, gateRuns(), sloppyTools)
		if err := os.MkdirAll(filepath.Join(repo, ".rq", "run"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(qualityFile(repo), []byte(`{"stale": true}`), 0o644); err != nil {
			t.Fatal(err)
		}

		mustRun(t, h, 0, "test", "--all", "--no-quality", "--no-submit")

		if err := os.Remove(qualityFile(repo)); err != nil {
			t.Fatal(err)
		}

		if got := runResults(t, repo).Quality; got == nil || len(got) != 0 {
			t.Errorf("quality %v", got)
		}
		if got := qualityRuns(eng); len(got) != 0 {
			t.Errorf("checks run %v", got)
		}
		if strings.Contains(h.stdout.String(), "Quality") {
			t.Errorf("stdout:\n%s", h.stdout.String())
		}
	})

	t.Run("tools missing never errors the run", func(t *testing.T) {
		tools := map[string]toolResult{"run-types": {127, "sh: run-types: not found\n"}}
		h, repo, _ := allQualityQuest(t, gateRuns(), tools)

		mustRun(t, h, 0, "test", "--all", "--no-submit")

		f := runResults(t, repo)
		if f.Status != results.Pass || f.Quality == nil || len(f.Quality) != 0 {
			t.Errorf("status %q quality %v", f.Status, f.Quality)
		}
		out := h.stdout.String()
		if !strings.Contains(out, "Quality skipped: Q2 types") || strings.Contains(out, "Q1 lint:") {
			t.Errorf("stdout:\n%s", out)
		}
		if sum, skip := strings.Index(out, "pass: 2 of 2 Stages"), strings.Index(out, "Quality skipped"); skip > sum {
			t.Errorf("skipped line after the summary:\n%s", out)
		}
	})

	t.Run("a missing quality.yml skips Quality", func(t *testing.T) {
		h, repo, _ := allQualityQuest(t, gateRuns(), nil)
		if err := os.Remove(filepath.Join(repo, "quests", "fixture-hello-counter", "challenge", "starter", "quality.yml")); err != nil {
			t.Fatal(err)
		}

		mustRun(t, h, 0, "test", "--all", "--no-submit")

		if got := runResults(t, repo).Quality; len(got) != 0 {
			t.Errorf("quality %v", got)
		}
		if !strings.Contains(h.stdout.String(), "Quality skipped: ") {
			t.Errorf("stdout:\n%s", h.stdout.String())
		}
	})

	t.Run("a single Stage run has an empty map", func(t *testing.T) {
		for _, args := range [][]string{{"1"}, {}, {"X1"}} {
			h, repo, eng := allQualityQuest(t, gateRuns(), sloppyTools)

			mustRun(t, h, 0, append([]string{"test"}, append(args, "--no-submit")...)...)

			if got := runResults(t, repo).Quality; got == nil || len(got) != 0 {
				t.Errorf("%v: quality %v", args, got)
			}
			if got := qualityRuns(eng); len(got) != 0 {
				t.Errorf("%v: checks run %v", args, got)
			}
		}
	})

	t.Run("no finding text is in the sent file", func(t *testing.T) {
		h, repo, _ := allQualityQuest(t, gateRuns(), sloppyTools)

		mustRun(t, h, 0, "test", "--all", "--no-submit")

		data, err := os.ReadFile(filepath.Join(newestRun(t, repo), "results.json"))
		if err != nil {
			t.Fatal(err)
		}
		for _, leak := range []string{"main.py", "F401", "Incompatible", "unused import"} {
			if strings.Contains(string(data), leak) {
				t.Errorf("results.json holds %q", leak)
			}
		}
	})

	t.Run("json has the same map", func(t *testing.T) {
		h, _, _ := allQualityQuest(t, gateRuns(), sloppyTools)

		mustRun(t, h, 0, "test", "--all", "--no-submit", "--json")

		got, _ := h.json()["quality"].(map[string]any)
		if len(got) != 5 || got["Q1"] != "fail" || got["Q2"] != "warn" || got["Q3"] != "pass" {
			t.Errorf("quality %v", got)
		}
	})
}
