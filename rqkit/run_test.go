package rqkit_test

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

var msgTooSmall = rqkit.Msg("value_too_small", "got {got:int}, expected at least {want:int}").Tip("raise the value")

func pass(id string) rqkit.Requirement {
	return rqkit.Requirement{ID: id, Title: "title " + id, Check: func(t *rqkit.T) {}}
}

func failing(id string) rqkit.Requirement {
	return rqkit.Requirement{ID: id, Title: "title " + id, Check: func(t *rqkit.T) {
		t.Check(false, msgTooSmall, rqkit.P{"got": 3, "want": 10})
		t.Detail("never reached")
	}}
}

func manifestFor(tt rqkit.Tester, channels ...string) []byte {
	var b strings.Builder
	b.WriteString("id: demo\nchallenge_version: 1.0.0\nkind: challenge\nchannels: [" + strings.Join(channels, ", ") + "]\nstages:\n")
	for _, s := range tt.Stages {
		b.WriteString("  - id: " + s.ID + "\n")
	}
	return []byte(b.String())
}

func runWith(t *testing.T, tt rqkit.Tester, stages string) (int, results.Part) {
	t.Helper()
	if tt.Manifest == nil {
		tt.Manifest = manifestFor(tt)
	}
	dir := t.TempDir()
	env := map[string]string{"RQ_STAGES": stages, "RQ_SEED": "abc", "RQ_NONCE": "n1", "RQ_OUT": dir}
	code := rqkit.RunGrace(tt, env, nil, 20*time.Millisecond)
	p, err := results.ReadPart(dir)
	if err != nil {
		t.Fatal(err)
	}
	return code, p
}

func TestRunTwoPassingRequirementsWritePassAndExitZero(t *testing.T) {
	tt := rqkit.Tester{Stages: []rqkit.Stage{{ID: "S1", Title: "First", Requirements: []rqkit.Requirement{pass("S1.R1"), pass("S1.R2")}}}}
	code, p := runWith(t, tt, "S1")
	if code != 0 {
		t.Fatalf("exit %d, want 0", code)
	}
	if p.Status != results.Pass || p.Integrity != results.IntegrityOK {
		t.Fatalf("status %q integrity %q", p.Status, p.Integrity)
	}
	if len(p.Stages) != 1 || p.Stages[0].Status != results.Pass || p.Stages[0].Title != "First" {
		t.Fatalf("stages: %+v", p.Stages)
	}
	if len(p.Stages[0].Requirements) != 2 || p.Stages[0].Requirements[1].Title != "title S1.R2" {
		t.Fatalf("requirements: %+v", p.Stages[0].Requirements)
	}
	m := p.Meta
	if m.Seed != "abc" || m.Nonce != "n1" || m.MachineSpeedFactor != 1.0 {
		t.Fatalf("meta: %+v", m)
	}
}

func TestRunFailingRequirementKeepsCodeParamsAndRenderedMessage(t *testing.T) {
	tt := rqkit.Tester{Stages: []rqkit.Stage{{ID: "S1", Title: "First", Requirements: []rqkit.Requirement{failing("S1.R1")}}}}
	code, p := runWith(t, tt, "S1")
	if code != 1 || p.Status != results.Fail || p.Stages[0].Status != results.Fail {
		t.Fatalf("exit %d, status %q, stage %q", code, p.Status, p.Stages[0].Status)
	}
	r := p.Stages[0].Requirements[0]
	if r.Status != results.Fail || r.Code != "value_too_small" {
		t.Fatalf("requirement: %+v", r)
	}
	if r.Message != "got 3, expected at least 10" || r.Tip != "raise the value" {
		t.Fatalf("message %q tip %q", r.Message, r.Tip)
	}
	if len(r.Params) != 2 || r.Params["want"] != float64(10) {
		t.Fatalf("params: %+v", r.Params)
	}
	if len(r.Detail) != 0 {
		t.Fatalf("code after Check ran: %v", r.Detail)
	}
}

func TestRunFailedStageStopsLaterStagesButRunsItsOwnRequirements(t *testing.T) {
	ran := false
	later := rqkit.Requirement{ID: "S2.R1", Title: "x", Check: func(t *rqkit.T) { ran = true }}
	tt := rqkit.Tester{Stages: []rqkit.Stage{
		{ID: "S1", Title: "One", Requirements: []rqkit.Requirement{failing("S1.R1"), pass("S1.R2")}},
		{ID: "S2", Title: "Two", Requirements: []rqkit.Requirement{later}},
	}}
	code, p := runWith(t, tt, "S1,S2")
	if code != 1 || ran {
		t.Fatalf("exit %d, later stage ran: %v", code, ran)
	}
	if len(p.Stages) != 1 || len(p.Stages[0].Requirements) != 2 || p.Stages[0].Requirements[1].Status != results.Pass {
		t.Fatalf("stages: %+v", p.Stages)
	}
}

func TestRunStagesRunInTheOrderRQStagesNames(t *testing.T) {
	var order []string
	mk := func(id string) rqkit.Stage {
		return rqkit.Stage{ID: id, Title: id, Requirements: []rqkit.Requirement{{ID: id + ".R1", Title: "x", Check: func(*rqkit.T) { order = append(order, id) }}}}
	}
	tt := rqkit.Tester{Stages: []rqkit.Stage{mk("S1"), mk("S2"), mk("S3")}}
	runWith(t, tt, "S3,S1")
	if strings.Join(order, ",") != "S3,S1" {
		t.Fatalf("order %v", order)
	}
}

func TestRunUnknownStageIdEndsAsErrorWithExitTwo(t *testing.T) {
	tt := rqkit.Tester{Stages: []rqkit.Stage{{ID: "S1", Title: "One", Requirements: []rqkit.Requirement{pass("S1.R1")}}}}
	code, p := runWith(t, tt, "S1,S9")
	if code != 2 || p.Status != results.Error {
		t.Fatalf("exit %d status %q", code, p.Status)
	}
}

func TestRunErrorStopsTheRestOfTheStageAndLaterStages(t *testing.T) {
	ran := false
	spy := rqkit.Requirement{ID: "S1.R2", Title: "x", Check: func(t *rqkit.T) { ran = true }}
	bad := rqkit.Requirement{ID: "S1.R1", Title: "x", Check: func(t *rqkit.T) {
		t.Error(rqkit.MsgHTTPRefused, rqkit.P{"service": "app"})
	}}
	tt := rqkit.Tester{Stages: []rqkit.Stage{
		{ID: "S1", Title: "One", Requirements: []rqkit.Requirement{bad, spy}},
		{ID: "S2", Title: "Two", Requirements: []rqkit.Requirement{{ID: "S2.R1", Title: "x", Check: func(t *rqkit.T) { ran = true }}}},
	}}
	code, p := runWith(t, tt, "S1,S2")
	if code != 2 || ran || len(p.Stages) != 1 || len(p.Stages[0].Requirements) != 1 {
		t.Fatalf("exit %d, ran %v, stages %+v", code, ran, p.Stages)
	}
}

func TestRunErrorFromACheckEndsAsErrorWithExitTwo(t *testing.T) {
	r := rqkit.Requirement{ID: "S1.R1", Title: "x", Check: func(t *rqkit.T) {
		t.Error(rqkit.MsgHTTPRefused, rqkit.P{"service": "app"})
	}}
	tt := rqkit.Tester{Stages: []rqkit.Stage{{ID: "S1", Title: "One", Requirements: []rqkit.Requirement{r}}}}
	code, p := runWith(t, tt, "S1")
	if code != 2 || p.Status != results.Error || p.Stages[0].Status != results.Error {
		t.Fatalf("exit %d status %q", code, p.Status)
	}
	if p.Stages[0].Requirements[0].Code != "rq.http.refused" {
		t.Fatalf("requirement: %+v", p.Stages[0].Requirements[0])
	}
}

func TestRunPassingCheckThatReturnsPasses(t *testing.T) {
	r := rqkit.Requirement{ID: "S1.R1", Title: "x", Check: func(t *rqkit.T) {
		t.Check(true, msgTooSmall, rqkit.P{"got": 11, "want": 10})
	}}
	tt := rqkit.Tester{Stages: []rqkit.Stage{{ID: "S1", Title: "One", Requirements: []rqkit.Requirement{r}}}}
	code, p := runWith(t, tt, "S1")
	if code != 0 || p.Stages[0].Requirements[0].Code != "" {
		t.Fatalf("exit %d: %+v", code, p.Stages[0].Requirements[0])
	}
}

func draw(t *rqkit.T) [3]uint64 {
	r := t.Rand()
	return [3]uint64{r.Uint64(), r.Uint64(), r.Uint64()}
}

func collect(t *testing.T, seed string, ids ...string) map[string][3]uint64 {
	t.Helper()
	got := map[string][3]uint64{}
	var reqs []rqkit.Requirement
	for _, id := range ids {
		id := id
		reqs = append(reqs, rqkit.Requirement{ID: id, Title: id, Check: func(t *rqkit.T) { got[id] = draw(t) }})
	}
	tt := rqkit.Tester{Stages: []rqkit.Stage{{ID: "S1", Title: "One", Requirements: reqs}}}
	tt.Manifest = manifestFor(tt)
	env := map[string]string{"RQ_STAGES": "S1", "RQ_SEED": seed, "RQ_NONCE": "n", "RQ_OUT": t.TempDir()}
	rqkit.RunGrace(tt, env, nil, 20*time.Millisecond)
	return got
}

func TestRunRandIsStablePerSeedAndRequirementAndAddingOneShiftsNothing(t *testing.T) {
	a := collect(t, "abc", "S1.R1", "S1.R2")
	b := collect(t, "abc", "S1.R0", "S1.R1", "S1.R2")
	if a["S1.R1"] != b["S1.R1"] || a["S1.R2"] != b["S1.R2"] {
		t.Fatalf("values shifted: %v vs %v", a, b)
	}
	if a["S1.R1"] == a["S1.R2"] {
		t.Fatal("two Requirements got the same values")
	}
	if c := collect(t, "other", "S1.R1"); c["S1.R1"] == a["S1.R1"] {
		t.Fatal("a new seed gave the same values")
	}
}

func capture(t *testing.T, f func()) (stdout, stderr string) {
	t.Helper()
	ro, wo, _ := os.Pipe()
	re, we, _ := os.Pipe()
	oldO, oldE := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = wo, we
	func() {
		defer func() { os.Stdout, os.Stderr = oldO, oldE }()
		f()
	}()
	_ = wo.Close()
	_ = we.Close()
	o, _ := io.ReadAll(ro)
	e, _ := io.ReadAll(re)
	return string(o), string(e)
}

func TestRunDetailGoesOnlyToThePartFileAndLogfOnlyToStderr(t *testing.T) {
	r := rqkit.Requirement{ID: "S1.R1", Title: "x", Check: func(t *rqkit.T) {
		t.Detail("secret detail %d", 7)
		t.Logf("debug line %d", 8)
	}}
	tt := rqkit.Tester{Stages: []rqkit.Stage{{ID: "S1", Title: "One", Requirements: []rqkit.Requirement{r}}}}
	var p results.Part
	stdout, stderr := capture(t, func() { _, p = runWith(t, tt, "S1") })
	if stdout != "" {
		t.Fatalf("stdout: %q", stdout)
	}
	if strings.Contains(stderr, "secret detail") || strings.TrimSpace(stderr) != "debug line 8" {
		t.Fatalf("stderr: %q", stderr)
	}
	if d := p.Stages[0].Requirements[0].Detail; len(d) != 1 || d[0] != "secret detail 7" {
		t.Fatalf("detail: %v", d)
	}
}

func TestRunDetailKeepsTwentyLinesOfTwoHundredCharacters(t *testing.T) {
	r := rqkit.Requirement{ID: "S1.R1", Title: "x", Check: func(t *rqkit.T) {
		for i := 0; i < 25; i++ {
			t.Detail("%s", strings.Repeat("é", 300))
		}
	}}
	tt := rqkit.Tester{Stages: []rqkit.Stage{{ID: "S1", Title: "One", Requirements: []rqkit.Requirement{r}}}}
	_, p := runWith(t, tt, "S1")
	d := p.Stages[0].Requirements[0].Detail
	if len(d) != 20 || len([]rune(d[0])) != 200 {
		t.Fatalf("%d lines, first has %d characters", len(d), len([]rune(d[0])))
	}
}

func TestRunReadsChallengeVersionFromAKitManifest(t *testing.T) {
	tt := rqkit.Tester{
		Manifest: []byte("id: demo/quest\nchallenge_version: 2.1.0\nstages:\n  - id: S1\n"),
		Stages:   []rqkit.Stage{{ID: "S1", Title: "First", Requirements: []rqkit.Requirement{pass("S1.R1")}}},
	}
	_, p := runWith(t, tt, "S1")
	if p.ChallengeVersion != "2.1.0" || p.Challenge != "demo/quest" {
		t.Fatalf("challenge %q version %q", p.Challenge, p.ChallengeVersion)
	}
}
