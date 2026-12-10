package main

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

const timingDescribe = `{"run_budget_ms": 120000, "stages": [
  {"id": "S1", "title": "It runs", "requirements": [{"id": "S1.R1", "timing": false}]},
  {"id": "S2", "title": "It counts", "requirements": [{"id": "S2.R1", "timing": false}, {"id": "S2.R2", "timing": true}]}
], "anti_cheat": [], "extensions": []}`

const slowCalibration = `{"machine_speed_factor": 1.2, "probe_ms": 94.2, "reference_ms": 78.5}`

func testerWithCalibration(t *testing.T, eng *stacktest.Fake, description, calibration string) {
	t.Helper()
	testerByStage(t, eng, bothPass())
	stages := eng.RunFunc
	eng.RunFunc = func(o stack.RunOpts) (int, error) {
		switch {
		case slices.Equal(o.Args, []string{"describe"}):
			_, err := io.WriteString(o.Stdout, description)
			return 0, err
		case slices.Equal(o.Args, []string{"calibrate"}):
			path := filepath.Join(hostPath(t, o, o.Env["RQ_OUT"]), "calibration.json")
			return 0, os.WriteFile(path, []byte(calibration), 0o644)
		}
		return stages(o)
	}
}

func callsWith(f *stacktest.Fake, subcommand string) []stacktest.Call {
	var out []stacktest.Call
	for _, c := range f.Calls() {
		if c.Method == "Run" && slices.Equal(c.Run.Args, []string{subcommand}) {
			out = append(out, c)
		}
	}
	return out
}

func TestAStageWithATimingRequirementRunsCalibrateOnce(t *testing.T) {
	h, _, eng := testQuest(t)
	testerWithCalibration(t, eng, timingDescribe, slowCalibration)

	mustRun(t, h, 0, "test", "--all", "--no-submit")

	calls := callsWith(eng, "calibrate")
	if len(calls) != 1 || calls[0].Run.Service != "test" || !slices.Equal(calls[0].Project.Profiles, []string{"test"}) {
		t.Fatalf("calibrate calls %+v", calls)
	}
}

func speedFactors(f *stacktest.Fake) []string {
	var out []string
	for _, c := range runCalls(f) {
		out = append(out, c.Run.Env["RQ_SPEED_FACTOR"])
	}
	return out
}

func TestARunWithNoTimingRequirementDoesNotCalibrate(t *testing.T) {
	h, _, eng := testQuest(t)
	testerWithCalibration(t, eng, timingDescribe, slowCalibration)

	mustRun(t, h, 0, "test", "1", "--no-submit")

	if n := len(callsWith(eng, "calibrate")); n != 0 {
		t.Errorf("calibrate ran %d times", n)
	}
	if got := speedFactors(eng); !slices.Equal(got, []string{"1.0"}) {
		t.Errorf("RQ_SPEED_FACTOR %q", got)
	}
	if out := h.stdout.String(); strings.Contains(out, "Machine speed factor") {
		t.Errorf("stdout:\n%s", out)
	}
}

func TestTheFactorReachesEveryTesterStart(t *testing.T) {
	h, repo, eng := testQuest(t)
	testerWithCalibration(t, eng, timingDescribe, slowCalibration)

	mustRun(t, h, 0, "test", "--all", "--no-submit")

	if got := speedFactors(eng); !slices.Equal(got, []string{"1.2", "1.2"}) {
		t.Errorf("RQ_SPEED_FACTOR %q", got)
	}
	if out := h.stdout.String(); strings.Count(out, "Machine speed factor: 1.2\n") != 1 {
		t.Errorf("stdout:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(newestRun(t, repo), "calibration.json")); err != nil {
		t.Errorf("calibration.json: %v", err)
	}
}

func TestABrokenCalibrationEndsTheRunWithExitTwoAndTheTestersLastLines(t *testing.T) {
	cases := map[string]struct {
		file  string
		exit  int
		cause string
	}{
		"calibrate fails":          {slowCalibration, 2, "calibrate exited 2"},
		"no calibration.json":      {"", 0, "no calibration.json was written"},
		"the file is not JSON":     {"{nope", 0, "calibration.json cannot be read"},
		"the file holds no factor": {`{"probe_ms": 94.2}`, 0, "calibration.json cannot be read"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h, repo, eng := testQuest(t)
			testerWithCalibration(t, eng, timingDescribe, c.file)
			answer := eng.RunFunc
			eng.RunFunc = func(o stack.RunOpts) (int, error) {
				if !slices.Equal(o.Args, []string{"calibrate"}) {
					return answer(o)
				}
				if o.Stderr != nil {
					_, _ = io.WriteString(o.Stderr, "calibrate: disk is full\n")
				}
				if c.file != "" {
					if _, err := answer(o); err != nil {
						t.Fatal(err)
					}
				}
				return c.exit, nil
			}

			code := h.run("test", "2", "--no-submit")

			msg := h.stderr.String()
			if code != 2 || !strings.Contains(msg, c.cause) || !strings.Contains(msg, "Tester output:\n  calibrate: disk is full") {
				t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), msg)
			}
			if n := len(runCalls(eng)); n != 0 {
				t.Errorf("%d Stages ran", n)
			}
			if found, _ := filepath.Glob(filepath.Join(repo, ".rq", "outbox", "*")); len(found) != 0 {
				t.Errorf("queued %q", found)
			}
		})
	}
}

func TestTheFactorIsInResultsJSON(t *testing.T) {
	h, repo, eng := testQuest(t)
	testerWithCalibration(t, eng, timingDescribe, slowCalibration)

	mustRun(t, h, 0, "test", "2", "--no-submit")

	if f := runResults(t, repo); f.Meta.MachineSpeedFactor != 1.2 {
		t.Errorf("meta.machine_speed_factor %v", f.Meta.MachineSpeedFactor)
	}
}

func TestDescribeRunsOnceForCalibrateAndTheNotRunStagesTogether(t *testing.T) {
	h, _, eng := testQuest(t)
	testerWithCalibration(t, eng, timingDescribe, slowCalibration)
	answer := eng.RunFunc
	failing := firstStageFails()["S1"]
	eng.RunFunc = func(o stack.RunOpts) (int, error) {
		if o.Env["RQ_STAGES"] != "S1" {
			return answer(o)
		}
		return failing.exit, results.WritePart(hostPath(t, o, o.Env["RQ_OUT"]), *failing.part)
	}

	mustRun(t, h, 1, "test", "--all", "--no-submit")

	if d, c := len(callsWith(eng, "describe")), len(callsWith(eng, "calibrate")); d != 1 || c != 1 {
		t.Errorf("describe ran %d times, calibrate %d times", d, c)
	}
	if out := h.stdout.String(); !strings.Contains(out, "S2 not run: an earlier Stage failed\n") {
		t.Errorf("stdout:\n%s", out)
	}
}

func TestTestJSONHasTheMachineSpeedFactor(t *testing.T) {
	for args, want := range map[string]float64{"1": 1.0, "2": 1.2} {
		h, _, eng := testQuest(t)
		testerWithCalibration(t, eng, timingDescribe, slowCalibration)

		mustRun(t, h, 0, "test", args, "--no-submit", "--json")

		if got := h.json()["machine_speed_factor"]; got != want {
			t.Errorf("Stage %s: machine_speed_factor %v, want %v", args, got, want)
		}
	}
}

func TestTheRunBudgetDoesNotPayForCalibrate(t *testing.T) {
	h, _, eng := testQuest(t)
	testerWithCalibration(t, eng, timingDescribe, slowCalibration)
	answer := eng.RunFunc
	now := h.env.Now()
	h.env.Now = func() time.Time { return now }
	eng.RunFunc = func(o stack.RunOpts) (int, error) {
		if slices.Equal(o.Args, []string{"calibrate"}) {
			now = now.Add(40 * time.Second)
		}
		return answer(o)
	}

	mustRun(t, h, 0, "test", "2", "--no-submit")

	if got := runCalls(eng)[0].Run.Env["RQ_BUDGET_MS"]; got != "120000" {
		t.Errorf("RQ_BUDGET_MS %s", got)
	}
}

func TestATimingRequirementInTheAntiCheatCheckOrAnExtensionCalibratesOnlyWhenItRuns(t *testing.T) {
	const plain = `"stages": [{"id": "S1", "requirements": [{"id": "S1.R1"}]}, {"id": "S2", "requirements": [{"id": "S2.R1"}]}]`
	const timedAC = `{` + plain + `, "anti_cheat": [{"id": "AC1", "requirements": [{"id": "AC1", "timing": true}]}], "extensions": []}`
	const timedX = `{` + plain + `, "anti_cheat": [], "extensions": [{"id": "X1", "requirements": [{"id": "X1.R1", "timing": true}]}]}`
	cases := map[string]struct {
		describe string
		args     []string
		want     int
	}{
		"anti-cheat with --all": {timedAC, []string{"--all"}, 1},
		"anti-cheat, one Stage": {timedAC, []string{"1"}, 0},
		"Extension with --all":  {timedX, []string{"--all"}, 1},
		"Extension on its own":  {timedX, []string{"X1"}, 1},
		"Extension, one Stage":  {timedX, []string{"1"}, 0},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h, repo, eng := testQuest(t)
			writeManifest(t, repo, gateYML)
			testerWithCalibration(t, eng, c.describe, slowCalibration)
			answer := eng.RunFunc
			runs := gateRuns()
			eng.RunFunc = func(o stack.RunOpts) (int, error) {
				if len(o.Args) > 0 {
					return answer(o)
				}
				r := runs[o.Env["RQ_STAGES"]]
				p := *r.part
				p.Meta.Nonce, p.Meta.Seed = o.Env["RQ_NONCE"], o.Env["RQ_SEED"]
				return r.exit, results.WritePart(hostPath(t, o, o.Env["RQ_OUT"]), p)
			}

			mustRun(t, h, 0, append([]string{"test", "--no-submit"}, c.args...)...)

			if n := len(callsWith(eng, "calibrate")); n != c.want {
				t.Errorf("calibrate ran %d times, want %d", n, c.want)
			}
		})
	}
}

func TestAFailedDescribeWarnsThatTimeLimitsAreNotAdjusted(t *testing.T) {
	h, _, eng := testQuest(t)
	testerWithDescribe(t, eng, bothPass(), "", 2)

	code := h.run("test", "1", "--no-submit")

	if code != 0 || !strings.Contains(h.stderr.String(), "time limits are not adjusted") {
		t.Errorf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}
}
