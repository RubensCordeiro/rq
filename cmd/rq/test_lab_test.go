package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

const labChallengeYML = `id: fixture/lab
title: Fixture Lab
challenge_version: 1.0.0
exec_as:
  box: [player]
stages:
  - id: S1
    name: It runs
  - id: S2
    name: It counts
`

func labTestQuest(t *testing.T) (*harness, string, *stacktest.Fake) {
	t.Helper()
	h, repo, eng := labQuest(t)
	for path, body := range map[string]string{
		"quests/fixture-lab/challenge/challenge.yml":  labChallengeYML,
		"quests/fixture-lab/challenge/starter/logsum": "#!/bin/sh\n",
		"rq.yml": "schema: 1\nplay_language: python-fastapi\nui_language: en\n",
	} {
		full := filepath.Join(repo, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	eng.Containers = []stack.Container{
		{Service: "box", State: "running", Health: "healthy"},
		{Service: "datasrv", State: "running", Health: "healthy"},
	}
	return h, repo, eng
}

func labPart(stage string, status results.Status, reqs ...results.PartRequirement) results.Part {
	p := stagePart(stage, status, reqs...)
	p.Challenge = "fixture/lab"
	return p
}

func TestALabTesterGetsRQSandboxLabAndRQExecForTheBoxDoor(t *testing.T) {
	h, _, eng := labTestQuest(t)
	p := labPart("S1", results.Pass, passReq("S1.R1"))
	testerReturns(t, eng, &p, 0)

	if code := h.run("test", "1"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}

	runs := runCalls(eng)
	if len(runs) != 1 {
		t.Fatalf("runs %+v", runs)
	}
	env := runs[0].Run.Env
	if env["RQ_SANDBOX"] != "lab" || env["RQ_STAGES"] != "S1" || env["RQ_OUT"] != "/out/S1" || env["RQ_REPO"] != "/repo" || env["RQ_BUDGET_MS"] != "120000" {
		t.Errorf("env %v", env)
	}
	if _, ok := env["RQ_APP_URL"]; ok {
		t.Errorf("a lab has no app: %v", env)
	}
	var got any
	if err := json.Unmarshal([]byte(env["RQ_EXEC"]), &got); err != nil {
		t.Fatalf("RQ_EXEC %q: %v", env["RQ_EXEC"], err)
	}
	want := map[string]any{
		"key_file":         "/run/rq/keys/tester",
		"known_hosts_file": "/run/rq/keys/known_hosts",
		"machines": map[string]any{
			"box": map[string]any{"host": "box", "port": float64(2222), "user": "tester", "as": []any{"player"}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("RQ_EXEC %v, want %v", got, want)
	}
}

func TestExecAsThatNamesAMachineWithoutADoorExitsTwoBeforeAnythingStarts(t *testing.T) {
	for name, c := range map[string]struct{ execAs, machine string }{
		"a peer that is not testable": {"  datasrv: [player]\n", "datasrv"},
		"a machine not in quest.yml":  {"  ghost: [root]\n", "ghost"},
		"root on the box":             {"  box: [player, root]\n", "box"},
		"a value that is not a user":  {"  box: [tester]\n", "box"},
	} {
		t.Run(name, func(t *testing.T) {
			h, repo, eng := labTestQuest(t)
			challenge := strings.Replace(labChallengeYML, "  box: [player]\n", c.execAs, 1)
			if err := os.WriteFile(filepath.Join(repo, "quests/fixture-lab/challenge/challenge.yml"), []byte(challenge), 0o644); err != nil {
				t.Fatal(err)
			}

			code := h.run("test", "1")

			if code != 2 || !strings.Contains(h.stderr.String(), c.machine) || !strings.Contains(h.stderr.String(), "exec_as") {
				t.Errorf("exit %d, stderr %q; want 2 and a line naming exec_as and %s", code, h.stderr.String(), c.machine)
			}
			if calls := eng.Calls(); len(calls) != 0 {
				t.Errorf("the engine was called: %+v", calls)
			}
		})
	}
}

func TestALabRunLineMountsOnlyTheKeysTheRunFolderAndTheQuestFolder(t *testing.T) {
	h, repo, _ := labTestQuest(t)
	h.env.Engine = nil
	ready := `{"Service":"box","State":"running","Health":"healthy"}` + "\n" + `{"Service":"datasrv","State":"running","Health":"healthy"}` + "\n"
	fake := stacktest.FakeDocker(t, map[string]stacktest.Reply{
		"info":            {Stdout: "27.0.1\n"},
		"compose_version": {Stdout: "2.29.0\n"},
		"compose_ps":      {Stdout: ready},
		"exec":            {Stdout: newHostKey(t)},
	})

	h.run("test", "1")

	var line []string
	var env map[string]string
	for _, c := range fake.Calls(t) {
		if slices.Contains(c.Args, "run") {
			line, env = c.Args, c.Env
		}
	}
	if line == nil {
		t.Fatalf("no docker compose run:\n%s%s", h.stdout.String(), h.stderr.String())
	}
	quest := filepath.Join(repo, "quests", "fixture-lab")
	var mounts []string
	for i, a := range line {
		if a == "-v" || a == "--volume" || strings.HasPrefix(a, "--mount") || strings.HasPrefix(a, "--volumes-from") {
			mounts = append(mounts, line[i+1])
		}
	}
	nonce := ""
	for i, a := range line {
		if a == "-e" && strings.HasPrefix(line[i+1], "RQ_NONCE=") {
			nonce = strings.TrimPrefix(line[i+1], "RQ_NONCE=")
		}
	}
	want := []string{filepath.Join(repo, ".rq", "run", nonce) + ":/out", quest + ":/repo:ro"}
	if !slices.Equal(mounts, want) {
		t.Errorf("mounts %q, want %q\nline %q", mounts, want, line)
	}
	if got := env["RQ_KEYS_DIR"]; got != filepath.Join(repo, ".rq", "keys", "fixture-lab") {
		t.Errorf("RQ_KEYS_DIR %q, want the Quest's key folder", got)
	}
	if env["RQ_UID"] != strconv.Itoa(os.Getuid()) || env["RQ_GID"] != strconv.Itoa(os.Getgid()) {
		t.Errorf("RQ_UID %q RQ_GID %q", env["RQ_UID"], env["RQ_GID"])
	}
	run := slices.Index(line, "run")
	if got := line[run+1 : run+4]; !slices.Equal(got, []string{"--rm", "--no-deps", "-T"}) {
		t.Errorf("run flags %q", got)
	}
	if !slices.Contains(line, "--name") || line[slices.Index(line, "--name")+1] != "rq-run-"+nonce {
		t.Errorf("want the container named rq-run-%s: %q", nonce, line)
	}
	if line[len(line)-1] != "test" || !slices.Contains(line, "--profile") {
		t.Errorf("line %q", line)
	}
}

func labSteps(f *stacktest.Fake) []string {
	var out []string
	for _, c := range f.Calls() {
		switch c.Method {
		case "Up":
			if c.Up.ForceRecreate {
				out = append(out, "recreate")
			} else {
				out = append(out, "up")
			}
		case "Network":
			out = append(out, string(c.NetOp))
		case "Run", "Stop", "Down":
			out = append(out, c.Method+" "+strings.Join(c.Run.Args, " ")+c.Run.Env["RQ_STAGES"])
		}
	}
	return out
}

func TestTheLabIsResetBeforeEveryStageButNotRecreatedRightAfterUp(t *testing.T) {
	t.Run("lab up", func(t *testing.T) {
		h, _, eng := labTestQuest(t)
		p := labPart("S2", results.Pass, passReq("S2.R1"))
		testerReturns(t, eng, &p, 0)

		if code := h.run("test", "2"); code != 0 {
			t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
		}

		if got, want := labSteps(eng), []string{"Run describe", "recreate", "disconnect", "Run S2"}; !slices.Equal(got, want) {
			t.Errorf("steps %q, want %q", got, want)
		}
	})
	t.Run("lab down", func(t *testing.T) {
		h, _, eng := labTestQuest(t)
		eng.Containers = nil
		s1, s2 := labPart("S1", results.Pass, passReq("S1.R1")), labPart("S2", results.Pass, passReq("S2.R1"))
		testerByStage(t, eng, map[string]stageRun{"S1": {&s1, 0}, "S2": {&s2, 0}})

		if code := h.run("test", "--all", "--no-submit"); code != 0 {
			t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
		}

		want := []string{"up", "Run describe", "disconnect", "Run S1", "recreate", "disconnect", "Run S2"}
		if got := labSteps(eng); !slices.Equal(got, want) {
			t.Errorf("steps %q, want %q", got, want)
		}
	})
}

func TestAPassingLabPartExitsZeroAndIsPartialForOneStage(t *testing.T) {
	h, repo, eng := labTestQuest(t)
	p := labPart("S1", results.Pass, passReq("S1.R1"), passReq("S1.R2"))
	testerReturns(t, eng, &p, 0)

	code := h.run("test", "S1", "--no-submit")

	out := h.stdout.String()
	if code != 0 || !strings.Contains(out, "fixture/lab") || !strings.Contains(out, "S1.R1 pass\n") || !strings.Contains(out, "partial: 1 of 2 Stages") {
		t.Fatalf("exit %d:\n%s%s", code, out, h.stderr.String())
	}
	file, err := results.Read(filepath.Join(newestRun(t, repo), "results.json"))
	if err != nil || file.Status != results.Partial {
		t.Fatalf("results %+v, %v", file, err)
	}
}

func TestAHostKeyMismatchEndsTheLabRunWithErrorAndExitTwo(t *testing.T) {
	h, _, eng := labTestQuest(t)
	p := labPart("S1", results.Error)
	p.Stages[0].Requirements = []results.PartRequirement{{
		Requirement: results.Requirement{ID: "S1.R1", Status: results.Error, Code: "rq.error.exec_hostkey", Message: "the box's host key does not match known_hosts"},
		Title:       "S1.R1",
	}}
	testerReturns(t, eng, &p, 2)

	code := h.run("test", "1", "--no-submit")

	out := h.stdout.String()
	if code != 2 || !strings.Contains(out, "S1.R1 error: the box's host key does not match known_hosts") || !strings.Contains(out, "error: 0 of 2 Stages") {
		t.Fatalf("exit %d:\n%s%s", code, out, h.stderr.String())
	}
}

func TestDockerUnreachableExitsTwoBeforeTheLabIsTouched(t *testing.T) {
	h, repo, eng := labTestQuest(t)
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
	if _, err := os.Stat(filepath.Join(repo, ".rq", "keys")); err == nil {
		t.Error("no key should be made")
	}
}

func TestLabTestJSONHasTheStageRequirementsAndMachines(t *testing.T) {
	h, _, eng := labTestQuest(t)
	p := labPart("S1", results.Fail, failReq("S1.R1", "/work/logsum is not executable", ""), passReq("S1.R2"))
	testerReturns(t, eng, &p, 1)

	h.run("test", "1", "--no-submit", "--json")

	out := h.json()
	stages, _ := out["stages"].([]any)
	if len(stages) != 2 {
		t.Fatalf("json %v", out)
	}
	s1, _ := stages[0].(map[string]any)
	if reqs, _ := s1["requirements"].([]any); s1["id"] != "S1" || len(reqs) != 2 {
		t.Errorf("stage %v", s1)
	}
	machines := []any{
		map[string]any{"name": "box", "address": "10.77.0.10"},
		map[string]any{"name": "datasrv", "address": "10.77.0.11"},
	}
	if !reflect.DeepEqual(out["machines"], machines) {
		t.Errorf("machines %v, want %v", out["machines"], machines)
	}
}

func TestALabWithAStoppedMachineIsBroughtUpAndThenResetBeforeTheFirstStage(t *testing.T) {
	h, _, eng := labTestQuest(t)
	eng.Containers = []stack.Container{
		{Service: "box", State: "exited", ExitCode: 137},
		{Service: "datasrv", State: "running", Health: "healthy"},
	}
	p := labPart("S1", results.Pass, passReq("S1.R1"))
	testerReturns(t, eng, &p, 0)

	if code := h.run("test", "1", "--no-submit"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}

	if got, want := labSteps(eng), []string{"up", "Run describe", "recreate", "disconnect", "Run S1"}; !slices.Equal(got, want) {
		t.Errorf("steps %q, want %q", got, want)
	}
}

func TestAMissingLabTesterImageNamesTheLabMakeTarget(t *testing.T) {
	h, _, eng := labTestQuest(t)
	eng.RunFunc = func(o stack.RunOpts) (int, error) {
		if len(o.Args) > 0 {
			return 1, nil
		}
		_, _ = o.Stderr.Write([]byte("Error response from daemon: No such image: rq-fixture-lab-tester:local\n"))
		return 1, nil
	}

	code := h.run("test", "1", "--no-submit")

	if out := h.stdout.String(); code != 2 || !strings.Contains(out, "Tester image not found. Run make fixture-lab-tester-image in the rq repo.") {
		t.Fatalf("exit %d:\n%s%s", code, out, h.stderr.String())
	}
}
