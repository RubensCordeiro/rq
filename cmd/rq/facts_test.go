package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/internal/facts"
	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/rqfacts"
)

const logsStage = `    facts: [container_logs]
    facts_params:
      container_logs: {services: [box], tail: 50}
`

func factsQuest(t *testing.T, s1 string) (*harness, string, *stacktest.Fake) {
	t.Helper()
	h, repo, eng := labTestQuest(t)
	yml := strings.Replace(labChallengeYML, "    name: It runs\n", "    name: It runs\n"+s1, 1)
	if err := os.WriteFile(filepath.Join(repo, "quests", "fixture-lab", "challenge", "challenge.yml"), []byte(yml), 0o644); err != nil {
		t.Fatal(err)
	}
	eng.Containers = []stack.Container{
		{Name: "quest-box", Service: "box", State: "running", Health: "healthy"},
		{Name: "quest-datasrv", Service: "datasrv", State: "running", Health: "healthy"},
	}
	eng.Inspections = map[string]stack.ContainerInfo{
		"quest-box":     {Image: "sha256:box"},
		"quest-datasrv": {Image: "sha256:datasrv"},
	}
	eng.Info = stack.EngineInfo{Docker: "28.0.1", Compose: "2.29.0"}
	eng.HostInfo = stack.HostInfo{Kind: stack.OrbStack, MemTotal: 8 << 30, CgroupVersion: "2"}
	return h, repo, eng
}

type seenFacts struct {
	env    map[string]string
	mounts []string
	raw    []byte
	file   rqfacts.File
}

func watchFacts(t *testing.T, eng *stacktest.Fake, part results.Part) *seenFacts {
	t.Helper()
	seen := &seenFacts{}
	eng.RunFunc = func(o stack.RunOpts) (int, error) {
		if len(o.Args) > 0 {
			return 0, nil
		}
		seen.env, seen.mounts = o.Env, o.Mounts
		for _, m := range o.Mounts {
			parts := strings.Split(m, ":")
			if o.Env["RQ_FACTS"] != "" && parts[1] == o.Env["RQ_FACTS"] {
				raw, err := os.ReadFile(parts[0])
				if err != nil {
					t.Fatal(err)
				}
				seen.raw = raw
				if err := json.Unmarshal(raw, &seen.file); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := results.WritePart(hostPath(t, o, o.Env["RQ_OUT"]), part); err != nil {
			t.Fatal(err)
		}
		return 0, nil
	}
	return seen
}

func TestFactsOfAStageThatListsContainerLogsHaveTheTailAndTheHashIsInTheEnvironment(t *testing.T) {
	h, repo, eng := factsQuest(t, logsStage)
	eng.LogsOf = map[string]string{"quest-box": "started\nready\n"}
	seen := watchFacts(t, eng, labPart("S1", results.Pass, passReq("S1.R1")))

	if code := h.run("test", "1", "--no-submit"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}

	if seen.raw == nil {
		t.Fatalf("the Tester saw no facts file: env %v mounts %q", seen.env, seen.mounts)
	}
	sum := sha256.Sum256(seen.raw)
	if seen.env["RQ_FACTS_SHA256"] != hex.EncodeToString(sum[:]) {
		t.Errorf("RQ_FACTS_SHA256 %q does not match the file", seen.env["RQ_FACTS_SHA256"])
	}
	onHost := filepath.Join(newestRun(t, repo), "facts.json")
	if want := onHost + ":" + seen.env["RQ_FACTS"] + ":ro"; !strings.Contains(strings.Join(seen.mounts, "\n"), want) {
		t.Errorf("mounts %q lack %q", seen.mounts, want)
	}
	var asked []string
	for _, c := range eng.Calls() {
		if c.Method == "ContainerLogs" {
			asked = append(asked, c.Container)
		}
	}
	if !slices.Equal(asked, []string{"quest-box"}) {
		t.Errorf("logs asked of %q", asked)
	}
	entry := seen.file.Collectors["container_logs"]
	var logs rqfacts.ContainerLogs
	if err := json.Unmarshal(entry.Data, &logs); err != nil {
		t.Fatalf("data %s: %v", entry.Data, err)
	}
	want := rqfacts.ContainerLogs{"box": {Tail: []string{"started", "ready"}, Lines: 2}}
	if entry.Status != rqfacts.OK || !reflect.DeepEqual(logs, want) {
		t.Errorf("entry %+v logs %+v", entry, logs)
	}
}

func TestAStageWithNoFactsGetsNoFactsFile(t *testing.T) {
	h, repo, eng := factsQuest(t, logsStage)
	seen := watchFacts(t, eng, labPart("S2", results.Pass, passReq("S2.R1")))

	if code := h.run("test", "2", "--no-submit"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}

	if _, ok := seen.env["RQ_FACTS"]; ok {
		t.Errorf("RQ_FACTS is set: %v", seen.env)
	}
	if _, ok := seen.env["RQ_FACTS_SHA256"]; ok {
		t.Errorf("RQ_FACTS_SHA256 is set: %v", seen.env)
	}
	if _, err := os.Stat(filepath.Join(newestRun(t, repo), "facts.json")); !os.IsNotExist(err) {
		t.Errorf("facts.json: %v", err)
	}
}

func TestTheRunBlockOfTheFactsSaysWhichRunEngineAndImages(t *testing.T) {
	h, _, eng := factsQuest(t, logsStage)
	seen := watchFacts(t, eng, labPart("S1", results.Pass, passReq("S1.R1")))

	if code := h.run("test", "1", "--no-submit"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}

	want := rqfacts.RunInfo{
		Challenge: "fixture/lab", ChallengeVersion: "1.0.0", Stage: "S1",
		Nonce: seen.env["RQ_NONCE"], Seed: seen.env["RQ_SEED"],
		RQVersion: "1.2.3", WrittenAt: "2026-01-02T03:04:05Z",
		Engine: rqfacts.Engine{Name: "orbstack", Version: "28.0.1", Cgroup: "v2", Arch: runtime.GOARCH, MemTotalMB: 8192},
		Images: map[string]string{"box": "sha256:box", "datasrv": "sha256:datasrv"},
	}
	if !reflect.DeepEqual(seen.file.Run, want) {
		t.Errorf("run %+v\nwant %+v", seen.file.Run, want)
	}
	var raw struct{ Run map[string]any }
	if err := json.Unmarshal(seen.raw, &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"wall_ms", "generator_lag_p99_ms"} {
		if raw.Run[key] != float64(0) {
			t.Errorf("run.%s = %v, want 0", key, raw.Run[key])
		}
	}
}

func TestContainerLogsInTheFactsAreCutAtEightKilobytesKeepingTheEnd(t *testing.T) {
	h, _, eng := factsQuest(t, logsStage)
	var long strings.Builder
	for i := 1; i <= 200; i++ {
		fmt.Fprintf(&long, "line %03d %s\n", i, strings.Repeat("x", 90))
	}
	eng.LogsOf = map[string]string{"quest-box": long.String()}
	seen := watchFacts(t, eng, labPart("S1", results.Pass, passReq("S1.R1")))

	if code := h.run("test", "1", "--no-submit"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}

	var logs rqfacts.ContainerLogs
	if err := json.Unmarshal(seen.file.Collectors["container_logs"].Data, &logs); err != nil {
		t.Fatal(err)
	}
	// Each line is 99 bytes and a newline, so 81 whole lines fit in 8192 bytes.
	box := logs["box"]
	if box.Lines != 81 || len(box.Tail) != 81 || !strings.HasPrefix(box.Tail[0], "line 120 ") || !strings.HasPrefix(box.Tail[80], "line 200 ") {
		t.Errorf("%d lines, first %.12q", box.Lines, box.Tail[0])
	}
}

func TestAnUnknownFactsOrProbeIDExitsTwoNamingTheStageBeforeAnythingRuns(t *testing.T) {
	cases := map[string]struct {
		lines, want string
		args        []string
	}{
		"collector":       {"    facts: [inspekt]\n", `Stage S1 lists the facts collector "inspekt"`, []string{"test", "1"}},
		"probe":           {"    probes: [nope]\n", `Stage S1 lists the probe "nope"`, []string{"test", "1"}},
		"probe recipe":    {"    probes:\n      - {id: nope, timeout_s: 5}\n", `Stage S1 lists the probe "nope"`, []string{"test", "--all"}},
		"no log services": {"    facts: [container_logs]\n", `Stage S1 lists the facts collector "container_logs" without services and a tail`, []string{"test", "1"}},
		"no log tail":     {"    facts: [container_logs]\n    facts_params:\n      container_logs: {services: [box]}\n", `Stage S1 lists the facts collector "container_logs" without services and a tail`, []string{"test", "1"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h, repo, eng := factsQuest(t, c.lines)

			code := h.run(c.args...)

			if code != 2 || !strings.Contains(h.stderr.String(), c.want) {
				t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
			}
			if calls := eng.Calls(); len(calls) != 0 {
				t.Errorf("Docker was called: %+v", calls)
			}
			if _, err := os.Stat(filepath.Join(repo, ".rq", "run")); !os.IsNotExist(err) {
				t.Errorf("a run folder was made: %v", err)
			}
		})
	}
}

const fakeProbeStage = "    probes: [fake]\n"

func writeScript(t *testing.T, repo, name, body string) {
	t.Helper()
	path := filepath.Join(repo, "quests", "fixture-lab", "challenge", name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func scriptProbe(path string) facts.Registry {
	return facts.Registry{"fake": func(ctx context.Context, h *facts.Host) (any, error) {
		out, err := h.Script(ctx, path)
		return out, err
	}}
}

func TestAProbeWhoseScriptExitsOneIsPlayerFailed(t *testing.T) {
	h, repo, eng := factsQuest(t, fakeProbeStage)
	writeScript(t, repo, "boot.sh", "echo starting\necho 'no such file' >&2\nexit 1\n")
	h.env.Probes = scriptProbe("challenge/boot.sh")
	seen := watchFacts(t, eng, labPart("S1", results.Pass, passReq("S1.R1")))

	if code := h.run("test", "1", "--no-submit"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}

	entry := seen.file.Probes["fake"]
	var data map[string]any
	if err := json.Unmarshal(entry.Data, &data); err != nil {
		t.Fatalf("entry %+v: %v", entry, err)
	}
	if entry.Status != rqfacts.PlayerFailed || entry.Code != "script_failed" {
		t.Errorf("entry %+v", entry)
	}
	if data["exit_code"] != float64(1) || data["stdout_tail"] != "starting\n" || data["stderr_tail"] != "no such file\n" {
		t.Errorf("data %v", data)
	}
	if !strings.Contains(h.stdout.String(), "Running probe fake...\n") {
		t.Errorf("no progress line:\n%s", h.stdout.String())
	}
}

func smallTester(t *testing.T, eng *stacktest.Fake, manifest string, check func(t *rqkit.T)) {
	t.Helper()
	eng.RunFunc = func(o stack.RunOpts) (int, error) {
		if len(o.Args) > 0 {
			return 0, nil
		}
		env := maps.Clone(o.Env)
		env["RQ_OUT"] = hostPath(t, o, o.Env["RQ_OUT"])
		for _, m := range o.Mounts {
			if parts := strings.Split(m, ":"); parts[1] == o.Env["RQ_FACTS"] {
				env["RQ_FACTS"] = parts[0]
			}
		}
		return rqkit.Run(rqkit.Tester{
			Manifest: []byte(manifest),
			Stages: []rqkit.Stage{{ID: "S1", Title: "It runs", Requirements: []rqkit.Requirement{
				{ID: "S1.R1", Title: "It boots", Check: check},
			}}},
		}, env, nil), nil
	}
}

const probeManifest = `id: fixture/lab
challenge_version: 1.0.0
kind: challenge
channels: [facts]
stages:
  - id: S1
    probes: [fake]
`

func readFakeProbe(t *rqkit.T) { rqfacts.Probe[map[string]any](t, "fake") }

func TestAProbeThatFailsOnOurSideGivesErrorAndExitTwo(t *testing.T) {
	h, _, eng := factsQuest(t, fakeProbeStage)
	h.env.Probes = facts.Registry{"fake": func(context.Context, *facts.Host) (any, error) {
		return nil, errors.New("the scanner is missing")
	}}
	smallTester(t, eng, probeManifest, readFakeProbe)

	code := h.run("test", "1", "--no-submit")

	out := h.stdout.String()
	if code != 2 || !strings.Contains(out, "S1.R1 error: rq could not collect fake") || !strings.Contains(out, "probe_failed: the scanner is missing") {
		t.Fatalf("exit %d:\n%s%s", code, out, h.stderr.String())
	}
}

func TestAProbeScriptSeesNoRQVariableOnlyPathAndATempHomeInTheQuestFolder(t *testing.T) {
	h, repo, eng := factsQuest(t, fakeProbeStage)
	t.Setenv("RQ_SERVER", "https://example.test")
	t.Setenv("RQ_FACTS_SHA256", "abc")
	t.Setenv("SOME_TOKEN", "secret")
	writeScript(t, repo, "env.sh", "env\necho \"cwd=$(pwd -P)\"\ntest -d \"$HOME\" && echo home-exists\n")
	h.env.Probes = scriptProbe("challenge/env.sh")
	seen := watchFacts(t, eng, labPart("S1", results.Pass, passReq("S1.R1")))

	if code := h.run("test", "1", "--no-submit"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}

	var out facts.ScriptResult
	if err := json.Unmarshal(seen.file.Probes["fake"].Data, &out); err != nil || seen.file.Probes["fake"].Status != rqfacts.OK {
		t.Fatalf("entry %+v: %v", seen.file.Probes["fake"], err)
	}
	env := out.StdoutTail
	quest, err := filepath.EvalSymlinks(filepath.Join(repo, "quests", "fixture-lab"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"PATH=" + os.Getenv("PATH") + "\n", "HOME=", "cwd=" + quest + "\n", "home-exists\n"} {
		if !strings.Contains(env, want) {
			t.Errorf("lacks %q:\n%s", want, env)
		}
	}
	for _, never := range []string{"RQ_", "SOME_TOKEN", "HOME=" + os.Getenv("HOME") + "\n"} {
		if strings.Contains(env, never) {
			t.Errorf("holds %q:\n%s", never, env)
		}
	}
}

func dockerProbe(target string) facts.Registry {
	return facts.Registry{"fake": func(ctx context.Context, h *facts.Host) (any, error) {
		name, err := h.Container(ctx, target)
		return map[string]string{"container": name}, err
	}}
}

func TestAProbeIsRefusedADockerTargetOutsideThisQuest(t *testing.T) {
	cases := map[string]struct {
		target string
		labels map[string]string
		want   rqfacts.Status
	}{
		"the Quest's project": {"quest-box", map[string]string{"com.docker.compose.project": "rq-fixture-lab"}, rqfacts.OK},
		"the Quest's label":   {"mine", map[string]string{"rq.quest": "fixture/lab"}, rqfacts.OK},
		"the rq-try- prefix":  {"rq-try-api", nil, rqfacts.OK},
		"another project":     {"shop-db", map[string]string{"com.docker.compose.project": "shop"}, rqfacts.Error},
		"another Quest":       {"other", map[string]string{"rq.quest": "fixture/other"}, rqfacts.Error},
		"no labels at all":    {"postgres", nil, rqfacts.Error},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h, _, eng := factsQuest(t, fakeProbeStage)
			eng.Inspections[c.target] = stack.ContainerInfo{Image: "sha256:x", Labels: c.labels}
			h.env.Probes = dockerProbe(c.target)
			seen := watchFacts(t, eng, labPart("S1", results.Pass, passReq("S1.R1")))

			if code := h.run("test", "1", "--no-submit"); code != 0 {
				t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
			}

			entry := seen.file.Probes["fake"]
			if entry.Status != c.want {
				t.Fatalf("entry %+v", entry)
			}
			if c.want == rqfacts.Error && (entry.Code != "refused_target" || !strings.Contains(entry.Message, c.target)) {
				t.Errorf("entry %+v", entry)
			}
		})
	}
}

func TestAProbeThatIgnoresARefusedTargetIsStillAnError(t *testing.T) {
	h, _, eng := factsQuest(t, fakeProbeStage)
	h.env.Probes = facts.Registry{"fake": func(ctx context.Context, h *facts.Host) (any, error) {
		_, _ = h.Container(ctx, "shop-db")
		return map[string]string{}, nil
	}}
	seen := watchFacts(t, eng, labPart("S1", results.Pass, passReq("S1.R1")))

	if code := h.run("test", "1", "--no-submit"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}

	if entry := seen.file.Probes["fake"]; entry.Status != rqfacts.Error || entry.Code != "refused_target" {
		t.Errorf("entry %+v", entry)
	}
}

func waitForever(ctx context.Context, _ *facts.Host) (any, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestAProbeOverItsTimeoutSaysWhoseFaultItWas(t *testing.T) {
	h, repo, eng := factsQuest(t, "    probes:\n      - {id: slow_script, timeout_s: 1}\n      - {id: stuck, timeout_s: 1}\n")
	writeScript(t, repo, "slow.sh", "echo working\nsleep 30\n")
	h.env.Probes = facts.Registry{
		"slow_script": scriptProbe("challenge/slow.sh")["fake"],
		"stuck":       waitForever,
	}
	seen := watchFacts(t, eng, labPart("S1", results.Pass, passReq("S1.R1")))
	began := time.Now()

	if code := h.run("test", "1", "--no-submit"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}

	if took := time.Since(began); took > 10*time.Second {
		t.Errorf("took %s", took)
	}
	if e := seen.file.Probes["slow_script"]; e.Status != rqfacts.PlayerFailed || e.Code != "script_timeout" || !strings.Contains(string(e.Data), "working") {
		t.Errorf("slow_script %+v %s", e, e.Data)
	}
	if e := seen.file.Probes["stuck"]; e.Status != rqfacts.Error || e.Code != "probe_timeout" {
		t.Errorf("stuck %+v", e)
	}
}

func withTopLevel(t *testing.T, repo, line string) {
	t.Helper()
	path := filepath.Join(repo, "quests", "fixture-lab", "challenge", "challenge.yml")
	yml, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append([]byte(line+"\n"), yml...), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAllProbesOfAStageShareTheProbeBudget(t *testing.T) {
	h, repo, eng := factsQuest(t, "    probes: [stuck, late]\n")
	withTopLevel(t, repo, "probe_budget_s: 1")
	lateRan := false
	h.env.Probes = facts.Registry{
		"stuck": waitForever,
		"late": func(context.Context, *facts.Host) (any, error) {
			lateRan = true
			return nil, nil
		},
	}
	seen := watchFacts(t, eng, labPart("S1", results.Pass, passReq("S1.R1")))

	if code := h.run("test", "1", "--no-submit"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}

	if e := seen.file.Probes["late"]; lateRan || e.Status != rqfacts.Error || e.Code != "probe_timeout" {
		t.Errorf("late ran=%v %+v", lateRan, e)
	}
}

func TestTheProbeBudgetIs120SecondsByDefaultAndNeverAbove300(t *testing.T) {
	cases := map[string]struct {
		line string
		want time.Duration
	}{
		"default": {"", 120 * time.Second},
		"raised":  {"probe_budget_s: 200", 200 * time.Second},
		"too big": {"probe_budget_s: 900", 300 * time.Second},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h, repo, eng := factsQuest(t, "    probes:\n      - {id: fake, timeout_s: 1000}\n")
			withTopLevel(t, repo, c.line)
			var left time.Duration
			h.env.Probes = facts.Registry{"fake": func(ctx context.Context, _ *facts.Host) (any, error) {
				deadline, _ := ctx.Deadline()
				left = time.Until(deadline)
				return nil, nil
			}}
			watchFacts(t, eng, labPart("S1", results.Pass, passReq("S1.R1")))

			if code := h.run("test", "1", "--no-submit"); code != 0 {
				t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
			}

			if left > c.want || left < c.want-5*time.Second {
				t.Errorf("the probe had %s, want %s", left, c.want)
			}
		})
	}
}

func TestTheFactsTimeIsOutsideTheCheckBudget(t *testing.T) {
	h, _, eng := factsQuest(t, fakeProbeStage)
	now := h.env.Now()
	h.env.Now = func() time.Time { return now }
	h.env.Probes = facts.Registry{"fake": func(context.Context, *facts.Host) (any, error) {
		now = now.Add(90 * time.Second)
		return nil, nil
	}}
	seen := watchFacts(t, eng, labPart("S1", results.Pass, passReq("S1.R1")))

	if code := h.run("test", "1", "--no-submit"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}

	if seen.env["RQ_BUDGET_MS"] != "120000" {
		t.Errorf("RQ_BUDGET_MS %s, want the whole 120000", seen.env["RQ_BUDGET_MS"])
	}
	if seen.file.Run.WallMs != 90000 || seen.file.Probes["fake"].DurationMs != 90000 {
		t.Errorf("wall_ms %d, probe %+v", seen.file.Run.WallMs, seen.file.Probes["fake"])
	}
}

func TestAListedServiceWithNoContainerMakesTheFactsEntryAnError(t *testing.T) {
	h, _, eng := factsQuest(t, strings.Replace(logsStage, "[box]", "[box, ghost]", 1))
	seen := watchFacts(t, eng, labPart("S1", results.Pass, passReq("S1.R1")))

	if code := h.run("test", "1", "--no-submit"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}

	e := seen.file.Collectors["container_logs"]
	if e.Status != rqfacts.Error || e.Code != "engine_unavailable" || !strings.Contains(e.Message, "ghost") {
		t.Errorf("entry %+v", e)
	}
}

func TestAProbeScriptThePlayerLeftUnrunnableIsPlayerFailed(t *testing.T) {
	cases := map[string]struct {
		make     bool
		exitCode int
	}{"missing": {false, 127}, "not executable": {true, 126}}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h, repo, eng := factsQuest(t, fakeProbeStage)
			if c.make {
				if err := os.WriteFile(filepath.Join(repo, "quests", "fixture-lab", "challenge", "boot.sh"), []byte("#!/bin/sh\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			h.env.Probes = scriptProbe("challenge/boot.sh")
			seen := watchFacts(t, eng, labPart("S1", results.Pass, passReq("S1.R1")))

			if code := h.run("test", "1", "--no-submit"); code != 0 {
				t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
			}

			e := seen.file.Probes["fake"]
			var out facts.ScriptResult
			if err := json.Unmarshal(e.Data, &out); err != nil {
				t.Fatalf("entry %+v: %v", e, err)
			}
			if e.Status != rqfacts.PlayerFailed || out.ExitCode != c.exitCode || !strings.Contains(out.StderrTail, "boot.sh") {
				t.Errorf("entry %+v data %+v", e, out)
			}
		})
	}
}

func TestFactsOverFiveMegabytesEndTheRunWithExitTwo(t *testing.T) {
	h, _, eng := factsQuest(t, fakeProbeStage)
	h.env.Probes = facts.Registry{"fake": func(context.Context, *facts.Host) (any, error) {
		return strings.Repeat("x", 5<<20), nil
	}}
	seen := watchFacts(t, eng, labPart("S1", results.Pass, passReq("S1.R1")))

	code := h.run("test", "1", "--no-submit")

	if code != 2 || !strings.Contains(h.stderr.String(), "facts.json would be") || seen.env != nil {
		t.Fatalf("exit %d, Tester env %v:\n%s%s", code, seen.env, h.stdout.String(), h.stderr.String())
	}
}

func TestNoResetStartsTheTesterOncePerStageWhenAStageNeedsFacts(t *testing.T) {
	h, _, eng := factsQuest(t, logsStage)
	var starts []string
	eng.RunFunc = func(o stack.RunOpts) (int, error) {
		if len(o.Args) > 0 {
			return 0, nil
		}
		id := o.Env["RQ_STAGES"]
		starts = append(starts, id+" "+o.Env["RQ_FACTS"])
		if err := results.WritePart(hostPath(t, o, o.Env["RQ_OUT"]), labPart(id, results.Pass, passReq(id+".R1"))); err != nil {
			t.Fatal(err)
		}
		return 0, nil
	}

	h.run("test", "--all", "--no-reset", "--no-submit")

	if len(starts) < 2 || starts[0] != "S1 "+testerFactsPath || starts[1] != "S2 " {
		t.Errorf("starts %q", starts)
	}
}

func TestProbesAfterAPlayersScriptUsedUpTheProbeBudgetAreSkippedNotErrors(t *testing.T) {
	cases := map[string]struct {
		budget, probes string
	}{
		"no time left to start": {"probe_budget_s: 1", "    probes: [hang, later]\n"},
		"cut off while running": {"probe_budget_s: 3", "    probes:\n      - {id: hang, timeout_s: 2}\n      - {id: later}\n"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h, repo, eng := factsQuest(t, c.probes)
			withTopLevel(t, repo, c.budget)
			writeScript(t, repo, "hang.sh", "sleep 30\n")
			h.env.Probes = facts.Registry{"hang": scriptProbe("challenge/hang.sh")["fake"], "later": waitForever}
			seen := watchFacts(t, eng, labPart("S1", results.Pass, passReq("S1.R1")))

			if code := h.run("test", "1", "--no-submit"); code != 0 {
				t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
			}

			if e := seen.file.Probes["hang"]; e.Status != rqfacts.PlayerFailed || e.Code != "script_timeout" {
				t.Errorf("hang %+v", e)
			}
			if e := seen.file.Probes["later"]; e.Status != rqfacts.Skipped || e.Code != "probe_budget_used" {
				t.Errorf("later %+v", e)
			}
		})
	}
}

func TestAProbeOfOursThatRunsOutTheBudgetAfterAQuickScriptStaysAnError(t *testing.T) {
	h, repo, eng := factsQuest(t, "    probes: [quick, stuck, later]\n")
	withTopLevel(t, repo, "probe_budget_s: 1")
	writeScript(t, repo, "quick.sh", "exit 0\n")
	h.env.Probes = facts.Registry{"quick": scriptProbe("challenge/quick.sh")["fake"], "stuck": waitForever, "later": waitForever}
	seen := watchFacts(t, eng, labPart("S1", results.Pass, passReq("S1.R1")))

	if code := h.run("test", "1", "--no-submit"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}

	for _, id := range []string{"stuck", "later"} {
		if e := seen.file.Probes[id]; e.Status != rqfacts.Error || e.Code != "probe_timeout" {
			t.Errorf("%s %+v", id, e)
		}
	}
}

func TestAProbeScriptOutsideTheChallengeFolderIsRefusedAndNeverRun(t *testing.T) {
	cases := map[string]func(quest, outside string) string{
		"in the Quest folder": func(string, string) string { return "outside.sh" },
		"through dot dot":     func(string, string) string { return "challenge/../outside.sh" },
		"an absolute path":    func(_, outside string) string { return outside },
		"through a symlink": func(quest, outside string) string {
			if err := os.Symlink(outside, filepath.Join(quest, "challenge", "link.sh")); err != nil {
				t.Fatal(err)
			}
			return "challenge/link.sh"
		},
	}
	for name, path := range cases {
		t.Run(name, func(t *testing.T) {
			h, repo, eng := factsQuest(t, fakeProbeStage)
			quest := filepath.Join(repo, "quests", "fixture-lab")
			outside := filepath.Join(quest, "outside.sh")
			ran := filepath.Join(t.TempDir(), "ran")
			if err := os.WriteFile(outside, []byte("#!/bin/sh\ntouch '"+ran+"'\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			h.env.Probes = scriptProbe(path(quest, outside))
			seen := watchFacts(t, eng, labPart("S1", results.Pass, passReq("S1.R1")))

			if code := h.run("test", "1", "--no-submit"); code != 0 {
				t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
			}

			if e := seen.file.Probes["fake"]; e.Status != rqfacts.Error || !strings.Contains(e.Message, "outside challenge/") {
				t.Errorf("entry %+v", e)
			}
			if _, err := os.Stat(ran); !os.IsNotExist(err) {
				t.Errorf("the script ran: %v", err)
			}
		})
	}
}
