//go:build e2e

package e2e_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

type reportedRequirement struct {
	ID     string         `json:"id"`
	Status string         `json:"status"`
	Code   string         `json:"code"`
	Params map[string]any `json:"params"`
}

type reportedStage struct {
	Requirements []reportedRequirement `json:"requirements"`
}

type testRun struct {
	Status     string          `json:"status"`
	Stages     []reportedStage `json:"stages"`
	AntiCheat  []reportedStage `json:"anti_cheat"`
	Extensions []reportedStage `json:"extensions"`
}

func (r testRun) requirements() map[string]reportedRequirement {
	out := map[string]reportedRequirement{}
	for _, list := range [][]reportedStage{r.Stages, r.AntiCheat, r.Extensions} {
		for _, s := range list {
			for _, req := range s.Requirements {
				out[req.ID] = req
			}
		}
	}
	return out
}

type solutionLab struct {
	dir, file, image string
	after            func(*testing.T)
}

var (
	fixtureLab    = solutionLab{dir: fixtureLabDir, file: "logsum", image: labTesterImage}
	fixtureLabNet = solutionLab{dir: fixtureLabNetDir, file: "relay.py", image: labNetTesterImage, after: leftBehind}
)

func (l solutionLab) everyRequirement(t *testing.T) []string {
	t.Helper()
	out, code := docker(t, ".", nil, "run", "--rm", "--name", randomName(t), l.image, "describe")
	var d testRun
	if err := json.Unmarshal([]byte(out), &d); code != 0 || err != nil {
		t.Fatalf("describe: exit %d, %v: %s", code, err, out)
	}
	var ids []string
	for id := range d.requirements() {
		ids = append(ids, id)
	}
	return ids
}

func (l solutionLab) expectedStatuses(t *testing.T, solution string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(l.dir, "expected.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var all map[string]map[string]string
	if err := yaml.Unmarshal(b, &all); err != nil {
		t.Fatal(err)
	}
	if all[solution] == nil {
		t.Fatalf("expected.yml has no %s", solution)
	}
	return all[solution]
}

type solutionRepo struct {
	practiceRepo
	quest string
}

// rq names the Compose project after the Quest folder, so this folder makes it rq-test-<random>.
func (l solutionLab) repoWithSolution(t *testing.T, solution string) solutionRepo {
	t.Helper()
	r := solutionRepo{practiceRepo{dir: t.TempDir(), rqPath: buildRQ(t)}, strings.TrimPrefix(randomName(t), "rq-")}
	if err := os.WriteFile(filepath.Join(r.dir, "rq.yml"), []byte("schema: 1\nplay_language: python-fastapi\nui_language: en\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	addManifest(t, r.dir)
	quest := filepath.Join(r.dir, "quests", r.quest)
	if err := os.CopyFS(quest, os.DirFS(l.dir)); err != nil {
		t.Fatal(err)
	}
	if solution != "starter" {
		b, err := os.ReadFile(filepath.Join(l.dir, "challenge", "solutions", filepath.FromSlash(solution), l.file))
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(quest, "challenge", "starter", l.file)
		if err := os.WriteFile(target, b, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(target, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	waitForFreeLabNames(t)
	t.Cleanup(func() {
		if out, err := r.command("sandbox", "down").CombinedOutput(); err != nil {
			t.Errorf("rq sandbox down: %v: %s", err, out)
		}
	})
	return r
}

func (r solutionRepo) command(args ...string) *exec.Cmd {
	cmd := exec.Command(r.rqPath, append([]string{"--quest", r.quest}, args...)...)
	cmd.Dir = r.dir
	return cmd
}

func (r solutionRepo) test(t *testing.T, args ...string) testRun {
	t.Helper()
	cmd := r.command(append([]string{"test", "--no-submit", "--json"}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	var exited *exec.ExitError
	if err := cmd.Run(); err != nil && !errors.As(err, &exited) {
		t.Fatal(err)
	}
	var run testRun
	if err := json.Unmarshal(stdout.Bytes(), &run); err != nil {
		t.Fatalf("rq test %v: %v\n%s\n%s", args, err, stdout.String(), stderr.String())
	}
	return run
}

func (l solutionLab) check(t *testing.T, solution string) (solutionRepo, testRun) {
	t.Helper()
	want := l.expectedStatuses(t, solution)
	r := l.repoWithSolution(t, solution)
	run := r.test(t, "--all")
	reported := run.requirements()
	got := map[string]string{}
	for _, id := range l.everyRequirement(t) {
		got[id] = "not_run"
	}
	for id, req := range reported {
		got[id] = req.Status
	}
	if !maps.Equal(got, want) {
		t.Errorf("statuses:\n%v\nexpected.yml:\n%v\nreported: %+v", got, want, reported)
	}
	if l.after != nil {
		l.after(t)
	}
	return r, run
}

func TestFixtureLabSolutions(t *testing.T) {
	t.Run("starter", func(t *testing.T) { fixtureLab.check(t, "starter") })
	t.Run("reference", func(t *testing.T) {
		r, all := fixtureLab.check(t, "reference")
		if all.Status != "pass" {
			t.Errorf("rq test --all: %q, want pass", all.Status)
		}
		if one := r.test(t, "1"); one.Status != "partial" {
			t.Errorf("rq test 1: %q, want partial", one.Status)
		}
	})
	t.Run("progress/S1", func(t *testing.T) { fixtureLab.check(t, "progress/S1") })
	t.Run("progress/S2", func(t *testing.T) { fixtureLab.check(t, "progress/S2") })
	t.Run("progress/S3", func(t *testing.T) { fixtureLab.check(t, "progress/S3") })
	t.Run("progress/S4", func(t *testing.T) { fixtureLab.check(t, "progress/S4") })
	t.Run("progress/S5", func(t *testing.T) { fixtureLab.check(t, "progress/S5") })
	t.Run("mutants/naive", func(t *testing.T) { fixtureLab.check(t, "mutants/naive") })
	t.Run("mutants/subtle", func(t *testing.T) {
		_, run := fixtureLab.check(t, "mutants/subtle")
		if r := run.requirements()["S2.R1"]; r.Code != "wrong_count" || r.Params["level"] != "ERROR" {
			t.Errorf("S2.R1: %q %v, want wrong_count on ERROR", r.Code, r.Params)
		}
	})
	t.Run("mutants/hang", func(t *testing.T) {
		_, run := fixtureLab.check(t, "mutants/hang")
		if r := run.requirements()["S2.R2"]; r.Code != "rq.timeout" {
			t.Errorf("S2.R2: %q, want rq.timeout", r.Code)
		}
	})
	t.Run("mutants/cheat", func(t *testing.T) { fixtureLab.check(t, "mutants/cheat") })
}
