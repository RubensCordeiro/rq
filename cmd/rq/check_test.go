package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
	"github.com/RubensCordeiro/rq/rqkit/quality"
)

const qualityYML = `schema: 1
checks:
  - {id: Q1, category: lint, title: Lint, run: run-lint}
  - {id: Q2, category: types, title: Types, run: run-types, warn_exit: [3], timeout_s: 30}
  - {id: Q3, category: complexity, title: Complexity, run: run-complexity}
  - {id: Q4, category: structure, title: Structure, run: run-structure}
  - {id: Q5, category: tests, title: Tests, run: run-tests}
`

type toolResult struct {
	exit   int
	output string
}

func qualityQuest(t *testing.T, tools map[string]toolResult) (*harness, string, *stacktest.Fake) {
	t.Helper()
	h, repo, eng := testQuest(t)
	starter := filepath.Join(repo, "quests", "fixture-hello-counter", "challenge", "starter")
	if err := os.WriteFile(filepath.Join(starter, "quality.yml"), []byte(qualityYML), 0o644); err != nil {
		t.Fatal(err)
	}
	eng.RunFunc = func(o stack.RunOpts) (int, error) {
		r := tools[o.Args[2]]
		fmt.Fprint(o.Stdout, r.output)
		return r.exit, nil
	}
	return h, repo, eng
}

func appRuns(eng *stacktest.Fake) []stacktest.Call {
	var out []stacktest.Call
	for _, c := range eng.Calls() {
		if c.Method == "Run" {
			out = append(out, c)
		}
	}
	return out
}

func qualityFile(repo string) string { return filepath.Join(repo, ".rq", "run", "quality.json") }

func TestCheck(t *testing.T) {
	sloppy := map[string]toolResult{
		"run-lint":  {1, "app/main.py:7:5: F401 unused import\napp/util.py:2:1: E501 line too long\n"},
		"run-types": {3, "app/main.py:12: error: Incompatible types\n"},
	}

	t.Run("runs Q1 to Q5 in order with their commands", func(t *testing.T) {
		h, _, eng := qualityQuest(t, nil)
		if code := h.run("check"); code != 0 {
			t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
		}
		var got []string
		for _, c := range appRuns(eng) {
			if c.Run.Service != "app" || c.Run.Args[0] != "sh" || c.Run.Args[1] != "-c" {
				t.Fatalf("call %+v", c.Run)
			}
			got = append(got, c.Run.Args[2])
		}
		want := []string{"run-lint", "run-types", "run-complexity", "run-structure", "run-tests"}
		if !slices.Equal(got, want) {
			t.Fatalf("got %v", got)
		}
		for _, c := range eng.Calls() {
			if c.Method == "Up" {
				t.Fatalf("nothing should start: %+v", c)
			}
		}
	})

	t.Run("prints findings with path and line", func(t *testing.T) {
		h, _, _ := qualityQuest(t, sloppy)
		h.run("check")
		want := "Q1 lint: fail\n  app/main.py:7: F401 unused import\n  app/util.py:2: E501 line too long\nQ2 types: warn\n  app/main.py:12: error: Incompatible types\nQ3 complexity: pass\n"
		if !strings.HasPrefix(h.stdout.String(), want) {
			t.Fatalf("stdout:\n%s", h.stdout.String())
		}
	})

	t.Run("summary line counts the statuses", func(t *testing.T) {
		h, _, _ := qualityQuest(t, sloppy)
		h.run("check")
		want := "Quality: 3 pass, 1 warn, 1 fail. This never changes whether a Challenge passes."
		lines := strings.Split(strings.TrimRight(h.stdout.String(), "\n"), "\n")
		if lines[len(lines)-1] != want {
			t.Fatalf("stdout:\n%s", h.stdout.String())
		}
	})

	t.Run("exit 0 when a check fails", func(t *testing.T) {
		h, _, _ := qualityQuest(t, map[string]toolResult{"run-tests": {1, "tests/test_a.py:3: assert 1 == 2\n"}})
		if code := h.run("check"); code != 0 {
			t.Fatalf("exit %d", code)
		}
	})

	t.Run("docker down exits 2 and shows every check as not run", func(t *testing.T) {
		h, repo, eng := qualityQuest(t, nil)
		eng.VersionErr = &stack.Problem{Kind: stack.EngineUnreachable}
		if code := h.run("check"); code != 2 {
			t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
		}
		if strings.Count(h.stdout.String(), ": not run") != 5 || !strings.Contains(h.stderr.String(), "engine not reachable") {
			t.Fatalf("stdout:\n%s\nstderr:\n%s", h.stdout.String(), h.stderr.String())
		}
		if len(appRuns(eng)) != 0 {
			t.Fatal("no check should run")
		}
		if _, err := os.Stat(qualityFile(repo)); err == nil {
			t.Fatal("quality.json must not be written")
		}
	})

	t.Run("tool not found exits 2 and says which check", func(t *testing.T) {
		h, _, eng := qualityQuest(t, map[string]toolResult{"run-types": {127, "sh: run-types: not found\n"}})
		if code := h.run("check"); code != 2 {
			t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
		}
		out, errOut := h.stdout.String(), h.stderr.String()
		if !strings.Contains(out, "Q1 lint: pass\nQ2 types: not run\nQ3 complexity: not run\n") || !strings.Contains(errOut, "Q2 types") || !strings.Contains(errOut, "127") {
			t.Fatalf("stdout:\n%s\nstderr:\n%s", out, errOut)
		}
		if len(appRuns(eng)) != 2 {
			t.Fatalf("the rest must not run: %d calls", len(appRuns(eng)))
		}
	})

	t.Run("a timeout exits 2 kills the container and marks the rest as not run", func(t *testing.T) {
		h, repo, eng := qualityQuest(t, nil)
		eng.RunHangsOn = func(o stack.RunOpts) bool { return o.Args[2] == "run-types" }
		h.env.After = func(d time.Duration) <-chan time.Time {
			if d == 30*time.Second {
				c := make(chan time.Time, 1)
				c <- time.Time{}
				return c
			}
			return nil
		}
		if code := h.run("check"); code != 2 {
			t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
		}
		out, errOut := h.stdout.String(), h.stderr.String()
		if !strings.Contains(out, "Q1 lint: pass\nQ2 types: not run\nQ3 complexity: not run\n") || !strings.Contains(errOut, "Q2 types") || !strings.Contains(errOut, "30 seconds") {
			t.Fatalf("stdout:\n%s\nstderr:\n%s", out, errOut)
		}
		kills := 0
		for _, c := range eng.Calls() {
			if c.Method == "Kill" && strings.HasPrefix(c.Container, testerPrefix) {
				kills++
			}
		}
		if kills != 1 {
			t.Fatalf("kills %d", kills)
		}
		if _, err := os.Stat(qualityFile(repo)); err == nil {
			t.Fatal("quality.json must not be written")
		}
	})

	t.Run("a timeout whose kill fails still says timeout", func(t *testing.T) {
		h, _, eng := qualityQuest(t, nil)
		eng.KillErr = errors.New("kill failed")
		eng.RunHangsOn = func(o stack.RunOpts) bool { return o.Args[2] == "run-types" }
		h.env.After = func(d time.Duration) <-chan time.Time {
			if d == 30*time.Second {
				c := make(chan time.Time, 1)
				c <- time.Time{}
				return c
			}
			return nil
		}
		if code := h.run("check"); code != 2 || !strings.Contains(h.stderr.String(), "30 seconds") {
			t.Fatalf("exit %d: %s", code, h.stderr.String())
		}
	})

	t.Run("a missing app image exits 2", func(t *testing.T) {
		h, _, eng := qualityQuest(t, nil)
		eng.RunFunc = func(o stack.RunOpts) (int, error) {
			fmt.Fprint(o.Stderr, "Error response from daemon: pull access denied for rq-app")
			return 1, nil
		}
		if code := h.run("check"); code != 2 || !strings.Contains(h.stderr.String(), "image") {
			t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
		}
	})

	t.Run("a missing quality.yml exits 2", func(t *testing.T) {
		h, repo, _ := qualityQuest(t, nil)
		if err := os.Remove(filepath.Join(repo, "quests", "fixture-hello-counter", "challenge", "starter", "quality.yml")); err != nil {
			t.Fatal(err)
		}
		if code := h.run("check"); code != 2 || !strings.Contains(h.stderr.String(), "quality.yml") {
			t.Fatalf("exit %d: %s", code, h.stderr.String())
		}
	})

	t.Run("an invalid quality.yml exits 2", func(t *testing.T) {
		h, repo, _ := qualityQuest(t, nil)
		path := filepath.Join(repo, "quests", "fixture-hello-counter", "challenge", "starter", "quality.yml")
		if err := os.WriteFile(path, []byte("schema: 1\nchecks: []\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if code := h.run("check"); code != 2 || !strings.Contains(h.stderr.String(), "Q1") {
			t.Fatalf("exit %d: %s", code, h.stderr.String())
		}
	})

	t.Run("json output has the counts", func(t *testing.T) {
		h, _, _ := qualityQuest(t, sloppy)
		if code := h.run("check", "--json"); code != 0 {
			t.Fatalf("exit %d", code)
		}
		var got struct {
			OK     bool `json:"ok"`
			Exit   int  `json:"exit"`
			Checks []struct {
				ID       string
				Category string
				Status   string
				Findings []quality.Finding
			} `json:"checks"`
			Summary map[string]int `json:"summary"`
		}
		if err := json.Unmarshal(h.stdout.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if !got.OK || got.Exit != 0 || len(got.Checks) != 5 || got.Checks[0].ID != "Q1" || got.Checks[0].Category != "lint" ||
			got.Checks[0].Status != "fail" || len(got.Checks[0].Findings) != 2 || got.Checks[0].Findings[0].Line != 7 ||
			got.Summary["pass"] != 3 || got.Summary["warn"] != 1 || got.Summary["fail"] != 1 {
			t.Fatalf("got %+v", got)
		}
	})

	t.Run("quality json holds the repo tree hash and the start time", func(t *testing.T) {
		h, repo, _ := qualityQuest(t, sloppy)
		h.run("check")
		data, err := os.ReadFile(qualityFile(repo))
		if err != nil {
			t.Fatal(err)
		}
		var rep quality.Report
		if err := json.Unmarshal(data, &rep); err != nil {
			t.Fatal(err)
		}
		hashes, err := (practice.Repo{Dir: repo}).QuestFolder("fixture/hello-counter").Hashes()
		if err != nil {
			t.Fatal(err)
		}
		if rep.RepoTreeHash != hashes.Tree || rep.StartedAt != "2026-01-02T03:04:05Z" || rep.Schema != 1 || len(rep.Checks) != 5 || rep.Checks[0].Status != quality.Fail {
			t.Fatalf("report %+v", rep)
		}
	})

	t.Run("changes no file in the Starter and the next run overwrites quality json", func(t *testing.T) {
		h, repo, eng := qualityQuest(t, sloppy)
		starter := filepath.Join(repo, "quests", "fixture-hello-counter", "challenge", "starter")
		before := snapshotDir(t, starter)
		h.run("check")
		eng.RunFunc = func(o stack.RunOpts) (int, error) { return 0, nil }
		h.run("check")
		if after := snapshotDir(t, starter); !slices.Equal(before, after) {
			t.Fatalf("before %v after %v", before, after)
		}
		data, _ := os.ReadFile(qualityFile(repo))
		if strings.Contains(string(data), `"fail"`) {
			t.Fatalf("old report kept: %s", data)
		}
	})

	t.Run("run failure that is not a tool problem passes the error on", func(t *testing.T) {
		h, _, eng := qualityQuest(t, nil)
		eng.RunFunc = func(stack.RunOpts) (int, error) { return 0, errors.New("compose exploded") }
		if code := h.run("check"); code != 2 || !strings.Contains(h.stderr.String(), "compose exploded") {
			t.Fatalf("exit %d: %s", code, h.stderr.String())
		}
	})
}

func snapshotDir(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			data, _ := os.ReadFile(p)
			out = append(out, p+"\x00"+string(data))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
