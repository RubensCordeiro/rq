package rqkit_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/internal/core"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

func limitAt(t *testing.T, env map[string]string, d time.Duration) (time.Duration, results.Part) {
	t.Helper()
	var got time.Duration
	tt := one(rqkit.Requirement{ID: "S1.R1", Title: "x", Check: func(t *rqkit.T) { got = t.Limit(d) }})
	env["RQ_STAGES"] = "S1"
	code, p := runOnFakeClock(t, tt, env)
	if code != 0 {
		t.Fatalf("exit %d: %+v", code, p)
	}
	return got, p
}

func TestSpeedAMissingFactorMeans1(t *testing.T) {
	got, p := limitAt(t, map[string]string{}, time.Second)
	if got != time.Second || p.Meta.MachineSpeedFactor != 1.0 {
		t.Fatalf("limit %s, recorded %v", got, p.Meta.MachineSpeedFactor)
	}
}

func TestSpeedAFactorOf5IsClampedTo3ByLimitAndRecordedAs5(t *testing.T) {
	got, p := limitAt(t, map[string]string{"RQ_SPEED_FACTOR": "5"}, time.Second)
	if got != 3*time.Second || p.Meta.MachineSpeedFactor != 5 {
		t.Fatalf("limit %s, recorded %v", got, p.Meta.MachineSpeedFactor)
	}
}

func TestSpeedAFactorOfHalfIsClampedTo08(t *testing.T) {
	got, p := limitAt(t, map[string]string{"RQ_SPEED_FACTOR": "0.5"}, time.Second)
	if got != 800*time.Millisecond || p.Meta.MachineSpeedFactor != 0.5 {
		t.Fatalf("limit %s, recorded %v", got, p.Meta.MachineSpeedFactor)
	}
}

func TestSpeedAFactorThatIsNotANumberAbove0EndsTheRunAsError(t *testing.T) {
	for _, bad := range []string{"fast", "0", "-2", "NaN", "+Inf"} {
		t.Run(bad, func(t *testing.T) {
			ran := false
			tt := one(rqkit.Requirement{ID: "S1.R1", Title: "x", Check: func(*rqkit.T) { ran = true }})
			var code int
			var p results.Part
			_, stderr := capture(t, func() {
				code, p = runOnFakeClock(t, tt, map[string]string{"RQ_STAGES": "S1", "RQ_SPEED_FACTOR": bad})
			})
			if code != 2 || p.Status != results.Error || ran {
				t.Fatalf("exit %d status %q, check ran %v", code, p.Status, ran)
			}
			if !strings.Contains(stderr, "RQ_SPEED_FACTOR") {
				t.Fatalf("stderr does not say why: %q", stderr)
			}
		})
	}
}

func waitsForPlayer(timing bool) rqkit.Tester {
	tt := one(rqkit.Requirement{ID: "S1.R1", Title: "x", Timeout: 5 * time.Second, Timing: timing, Check: func(t *rqkit.T) {
		defer core.Enter(t, "http", core.Player)()
		<-t.Context().Done()
		core.FailTimeout(t)
	}})
	tt.Manifest = manifestFor(tt, "http")
	return tt
}

func TestSpeedATimingRequirementHasItsTimeoutScaledByLimit(t *testing.T) {
	cases := map[string]struct {
		timing bool
		factor string
		wantMs float64
	}{
		"timing, slow machine": {true, "2", 10000},
		"timing, fast machine": {true, "0.5", 4000},
		"not timing":           {false, "2", 5000},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, p := runOnFakeClock(t, waitsForPlayer(c.timing), map[string]string{"RQ_STAGES": "S1", "RQ_SPEED_FACTOR": c.factor})
			r := p.Stages[0].Requirements[0]
			if r.Code != "rq.timeout" || r.Params["limit"] != c.wantMs || float64(r.DurationMs) != c.wantMs {
				t.Fatalf("requirement: %+v", r)
			}
		})
	}
}

func timingReq(id string, soft bool, ran *bool) rqkit.Requirement {
	return rqkit.Requirement{ID: id, Title: "title " + id, Timing: true, Soft: soft, Check: func(*rqkit.T) { *ran = true }}
}

func TestSpeedANonSoftTimingRequirementAbove3EndsTheRunAsMachineTooSlow(t *testing.T) {
	ran := false
	tt := one(timingReq("S1.R1", false, &ran))
	code, p := runOnFakeClock(t, tt, map[string]string{"RQ_STAGES": "S1", "RQ_SPEED_FACTOR": "3.5"})
	if code != 2 || p.Status != results.Error || ran {
		t.Fatalf("exit %d status %q, check ran %v", code, p.Status, ran)
	}
	r := p.Stages[0].Requirements[0]
	if r.Status != results.Error || r.Code != "rq.error.machine_too_slow" || r.Params["req"] != "S1.R1" {
		t.Fatalf("requirement: %+v", r)
	}
	if r.Message != "this machine is too slow or busy for timing check S1.R1" {
		t.Fatalf("message %q", r.Message)
	}
}

func TestSpeedAFactorOfExactly3StillRunsTimingRequirements(t *testing.T) {
	ran := false
	code, _ := runOnFakeClock(t, one(timingReq("S1.R1", false, &ran)), map[string]string{"RQ_STAGES": "S1", "RQ_SPEED_FACTOR": "3"})
	if code != 0 || !ran {
		t.Fatalf("exit %d, check ran %v", code, ran)
	}
}

func TestSpeedASoftTimingRequirementAbove3IsNotRunAndTheStagePasses(t *testing.T) {
	ran, plain := false, false
	tt := one(timingReq("S1.R1", true, &ran))
	tt.Stages[0].Requirements = append(tt.Stages[0].Requirements, rqkit.Requirement{ID: "S1.R2", Title: "x", Check: func(*rqkit.T) { plain = true }})
	code, p := runOnFakeClock(t, tt, map[string]string{"RQ_STAGES": "S1", "RQ_SPEED_FACTOR": "3.5"})
	if code != 0 || p.Status != results.Pass || p.Stages[0].Status != results.Pass || ran || !plain {
		t.Fatalf("exit %d status %q stage %+v, soft ran %v, next ran %v", code, p.Status, p.Stages[0], ran, plain)
	}
	if got, want := outcomes(p.Stages[0]), "S1.R1=not_run rq.not_run.machine;S1.R2=pass ;"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	r := p.Stages[0].Requirements[0]
	if r.Message != "not run: this machine is too slow or busy for timing checks" || r.Title != "title S1.R1" {
		t.Fatalf("requirement: %+v", r)
	}
}

func TestSpeedDescribeListsTimingAndSoft(t *testing.T) {
	ran := false
	tt := one(pass("S1.R1"))
	tt.Stages[0].Requirements = append(tt.Stages[0].Requirements, timingReq("S1.R2", false, &ran), timingReq("S1.R3", true, &ran))
	code, out := runCmd(t, tt, "describe")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	var d struct {
		Stages []struct {
			Requirements []map[string]any
		}
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%v: %q", err, out)
	}
	got := ""
	for _, r := range d.Stages[0].Requirements {
		got += fmt.Sprintf("%v timing=%v soft=%v;", r["id"], r["timing"], r["soft"])
	}
	if want := "S1.R1 timing=false soft=false;S1.R2 timing=true soft=false;S1.R3 timing=true soft=true;"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}
