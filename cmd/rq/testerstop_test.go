package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

const msgStageKilled = "The Tester ran over its time and was stopped (rq.error.stage_killed)."

func expireAtOnce(h *harness) *[]time.Duration {
	var asked []time.Duration
	h.env.After = func(d time.Duration) <-chan time.Time {
		asked = append(asked, d)
		fired := make(chan time.Time, 1)
		fired <- time.Time{}
		return fired
	}
	return &asked
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func killed(f *stacktest.Fake) []string {
	var out []string
	for _, c := range f.Calls() {
		if c.Method == "Kill" {
			out = append(out, c.Container)
		}
	}
	return out
}

func TestATesterStillRunningAfterTheStageBudgetPlus15sIsKilledAndTheRunIsAnError(t *testing.T) {
	for name, c := range map[string]struct {
		manifest string
		after    time.Duration
	}{
		"the default":        {"", 75 * time.Second},
		"a Boss":             {"kind: boss\n", 105 * time.Second},
		"the manifest's own": {"budgets: {stage_s: 20}\n", 35 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			h, repo, eng := labTestQuest(t)
			writeFile(t, filepath.Join(repo, "quests/fixture-lab/challenge/challenge.yml"), labChallengeYML+c.manifest)
			eng.RunHangs = true
			asked := expireAtOnce(h)

			code := h.run("test", "1")

			out := h.stdout.String()
			if code != 2 || !strings.Contains(out, msgStageKilled) {
				t.Fatalf("exit %d:\n%s%s", code, out, h.stderr.String())
			}
			if !slices.Equal(*asked, []time.Duration{c.after}) {
				t.Errorf("waited %v, want %v", *asked, c.after)
			}
			name := runCalls(eng)[0].Run.Name
			if got := killed(eng); !strings.HasPrefix(name, "rq-run-") || !slices.Equal(got, []string{name}) {
				t.Errorf("killed %q, want %q", got, name)
			}
			file, err := results.Read(filepath.Join(newestRun(t, repo), "results.json"))
			if err != nil || file.Status != results.Error || len(file.Stages) != 1 {
				t.Fatalf("results %+v, %v", file, err)
			}
			reqs := file.Stages[0].Requirements
			if len(reqs) != 1 || reqs[0].ID != "S1.R0" || reqs[0].Status != results.Error || reqs[0].Code != "rq.error.stage_killed" {
				t.Errorf("requirements %+v", reqs)
			}
			if errs := results.Validate(file, results.Catalog{}); len(errs) != 0 {
				t.Errorf("invalid: %v", errs)
			}
		})
	}
}

func TestTheRunBudgetLeftIsSmallerAfterEachStageByTheDurationOfItsPart(t *testing.T) {
	for name, c := range map[string]struct {
		manifest string
		want     []string
	}{
		"the default":        {"", []string{"120000", "75000"}},
		"a Boss":             {"kind: boss\n", []string{"300000", "255000"}},
		"the manifest's own": {"budgets: {run_s: 30}\n", []string{"30000", "0"}},
	} {
		t.Run(name, func(t *testing.T) {
			h, repo, eng := labTestQuest(t)
			writeFile(t, filepath.Join(repo, "quests/fixture-lab/challenge/challenge.yml"), labChallengeYML+c.manifest)
			s1, s2 := labPart("S1", results.Pass, passReq("S1.R1")), labPart("S2", results.Pass, passReq("S2.R1"))
			s1.Meta.DurationMs, s2.Meta.DurationMs = 45000, 1000
			testerByStage(t, eng, map[string]stageRun{"S1": {&s1, 0}, "S2": {&s2, 0}})

			if code := h.run("test", "--all", "--no-submit"); code != 0 {
				t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
			}

			var got []string
			for _, call := range runCalls(eng) {
				got = append(got, call.Run.Env["RQ_BUDGET_MS"])
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("RQ_BUDGET_MS %q, want %q", got, c.want)
			}
		})
	}
}

func TestAnOOMKilledBoxPrintsTheMemoryLineOnceAndTheExitCodeIsUnchanged(t *testing.T) {
	const line = "box ran out of memory (limit 512m). Your program used more than it may."
	for name, c := range map[string]struct {
		status results.Status
		exit   int
	}{
		"a passed Stage": {results.Pass, 0},
		"a failed Stage": {results.Fail, 1},
	} {
		t.Run(name, func(t *testing.T) {
			h, _, eng := labTestQuest(t)
			eng.Containers = []stack.Container{
				{Name: "quest-box", Service: "box", State: "running", Health: "healthy"},
				{Name: "quest-datasrv", Service: "datasrv", State: "running", Health: "healthy"},
			}
			eng.Inspections = map[string]stack.ContainerInfo{"quest-box": {OOMKilled: true}, "quest-datasrv": {}}
			p := labPart("S1", c.status, passReq("S1.R1"))
			if c.status == results.Fail {
				p = labPart("S1", c.status, failReq("S1.R1", "no", ""))
			}
			testerReturns(t, eng, &p, c.exit)

			code := h.run("test", "1", "--no-submit")

			if code != c.exit || strings.Count(h.stdout.String(), line) != 1 {
				t.Fatalf("exit %d, want %d:\n%s%s", code, c.exit, h.stdout.String(), h.stderr.String())
			}

			h.run("test", "1", "--no-submit", "--json")

			out := h.json()
			want := []any{map[string]any{"service": "box", "limit": "512m"}}
			if out["status"] == "error" || out["exit"] != float64(c.exit) || !reflect.DeepEqual(out["oom"], want) {
				t.Errorf("json %v", out)
			}
		})
	}
}

func TestAMemoryKillFromBeforeTheRunIsToldBeforeTheResetForgetsIt(t *testing.T) {
	h, _, eng := labTestQuest(t)
	eng.Containers = []stack.Container{
		{Name: "quest-box", Service: "box", State: "running", Health: "healthy"},
		{Name: "quest-datasrv", Service: "datasrv", State: "running", Health: "healthy"},
	}
	eng.Inspections = map[string]stack.ContainerInfo{"quest-box": {OOMKilled: true}, "quest-datasrv": {}}
	eng.UpFunc = func(_ stack.Project, o stack.UpOpts) error {
		if o.ForceRecreate {
			eng.Inspections["quest-box"] = stack.ContainerInfo{}
		}
		return nil
	}
	p := labPart("S1", results.Pass, passReq("S1.R1"))
	testerReturns(t, eng, &p, 0)

	code := h.run("test", "1", "--no-submit")

	if out := h.stdout.String(); code != 0 || !strings.Contains(out, "box ran out of memory (limit 512m)") {
		t.Fatalf("exit %d:\n%s%s", code, out, h.stderr.String())
	}
}

func TestCtrlCKillsTheTesterWritesNoResultAndExits130(t *testing.T) {
	_, repo, _ := labTestQuest(t)
	bin := buildRQ(t)
	ready := `{"Service":"box","State":"running","Health":"healthy"}` + "\n" + `{"Service":"datasrv","State":"running","Health":"healthy"}` + "\n"
	fake := stacktest.FakeDocker(t, map[string]stacktest.Reply{
		"info":            {Stdout: "27.0.1\n"},
		"compose_version": {Stdout: "2.29.0\n"},
		"compose_ps":      {Stdout: ready},
		"exec":            {Stdout: newHostKey(t)},
	})
	rest, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	running := filepath.Join(dir, "running")
	writeFile(t, filepath.Join(dir, "docker"), "#!/bin/sh\n"+rest+" \"$@\" || exit\ncase \" $* \" in *' describe '*) ;; *' run '*) touch "+running+"; sleep 20 ;; esac\n")
	if err := os.Chmod(filepath.Join(dir, "docker"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	cmd := exec.Command(bin, "test", "1")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "RQ_CONFIG_DIR="+t.TempDir(), "RQ_CACHE_DIR="+t.TempDir())
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(running); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the Tester never started:\n%s", output.String())
		}
	}

	interrupted := time.Now()
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	err = cmd.Wait()

	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 130 {
		t.Fatalf("want exit 130, got %v:\n%s", err, output.String())
	}
	if took := time.Since(interrupted); took > 10*time.Second {
		t.Errorf("rq took %s to stop", took)
	}
	var name string
	var lines []string
	for _, c := range fake.Calls(t) {
		if i := slices.Index(c.Args, "--name"); i >= 0 {
			name = c.Args[i+1]
		}
		lines = append(lines, strings.Join(c.Args, " "))
	}
	if !slices.Contains(lines, "kill "+name) {
		t.Errorf("no docker kill %s in %q", name, lines)
	}
	for _, l := range lines {
		if strings.Contains(l, " down") || strings.Contains(l, "compose stop") || strings.Contains(l, " rm quest-") {
			t.Errorf("the lab was touched: %q", l)
		}
	}
	for _, pattern := range []string{".rq/run/*/results.json", ".rq/outbox/*"} {
		if found, _ := filepath.Glob(filepath.Join(repo, pattern)); len(found) != 0 {
			t.Errorf("rq wrote %q", found)
		}
	}
}

func TestAStaleTesterOfThisProjectIsRemovedBeforeTheNextRun(t *testing.T) {
	h, _, eng := labTestQuest(t)
	eng.Containers = append(eng.Containers, stack.Container{Name: "rq-run-0123456789abcdef", Service: "test", State: "running"})
	p := labPart("S1", results.Pass, passReq("S1.R1"))
	testerReturns(t, eng, &p, 0)

	if code := h.run("test", "1", "--no-submit"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}

	var order []string
	for _, c := range eng.Calls() {
		switch c.Method {
		case "Kill":
			order = append(order, "kill "+c.Container)
		case "Run":
			order = append(order, "run "+strings.Join(c.Run.Args, " "))
		case "Ps":
			if c.Project.Name != labProject {
				t.Errorf("looked in %s", c.Project.Name)
			}
		}
	}
	if want := []string{"kill rq-run-0123456789abcdef", "run describe", "run "}; !slices.Equal(order, want) {
		t.Errorf("order %q, want %q", order, want)
	}
}

func TestARunWhoseTesterWasKilledIsNotQueued(t *testing.T) {
	h, repo, eng := labTestQuest(t)
	eng.RunHangs = true
	expireAtOnce(h)

	h.run("test", "1")

	if found, _ := filepath.Glob(filepath.Join(repo, ".rq", "outbox", "*")); len(found) != 0 {
		t.Errorf("queued %q", found)
	}
}

// A terminal sends Ctrl-C to docker too, so the Tester may end before rq looks at the signal.
func TestCtrlCThatAlsoEndsTheTesterStillWritesNoResult(t *testing.T) {
	for range 30 {
		h, repo, eng := labTestQuest(t)
		ctx, cancel := context.WithCancel(context.Background())
		ended := make(chan struct{})
		eng.RunFunc = func(o stack.RunOpts) (int, error) {
			if len(o.Args) > 0 {
				return 0, nil
			}
			defer close(ended)
			cancel()
			return 130, nil
		}
		h.env.After = func(time.Duration) <-chan time.Time {
			<-ended
			time.Sleep(time.Millisecond)
			return nil
		}

		code := run(ctx, []string{"test", "1"}, h.env)

		found, _ := filepath.Glob(filepath.Join(repo, ".rq", "run", "*", "results.json"))
		if code != 130 || len(found) != 0 || len(killed(eng)) != 1 {
			t.Fatalf("exit %d, results %q, killed %q", code, found, killed(eng))
		}
	}
}
