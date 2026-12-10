package rqkit_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/internal/core"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

func one(r rqkit.Requirement) rqkit.Tester {
	return rqkit.Tester{Stages: []rqkit.Stage{{ID: "S1", Title: "One", Requirements: []rqkit.Requirement{r}}}}
}

func TestTimeoutDuringAPlayerChannelCallFailsWithRqTimeout(t *testing.T) {
	r := rqkit.Requirement{ID: "S1.R1", Title: "x", Timeout: 50 * time.Millisecond, Check: func(t *rqkit.T) {
		leave := core.Enter(t, "http", core.Player)
		defer leave()
		time.Sleep(time.Second)
	}}
	tt := one(r)
	tt.Manifest = manifestFor(tt, "http")
	code, p := runWith(t, tt, "S1")
	got := p.Stages[0].Requirements[0]
	if code != 1 || p.Status != results.Fail || got.Status != results.Fail || got.Code != "rq.timeout" {
		t.Fatalf("exit %d status %q requirement %+v", code, p.Status, got)
	}
	if got.Params["limit"] != float64(50) || got.Message != "did not answer in 50 ms" {
		t.Fatalf("params %v message %q", got.Params, got.Message)
	}
}

func TestTimeoutInPlainCodeEndsTheRunAsError(t *testing.T) {
	ran := false
	r := rqkit.Requirement{ID: "S1.R1", Title: "x", Timeout: 50 * time.Millisecond, Check: func(t *rqkit.T) {
		time.Sleep(time.Second)
	}}
	next := rqkit.Requirement{ID: "S1.R2", Title: "x", Check: func(t *rqkit.T) { ran = true }}
	tt := one(r)
	tt.Stages[0].Requirements = append(tt.Stages[0].Requirements, next)
	code, p := runWith(t, tt, "S1")
	got := p.Stages[0].Requirements[0]
	if code != 2 || p.Status != results.Error || got.Code != "rq.error.tester_timeout" || got.Params["req"] != "S1.R1" {
		t.Fatalf("exit %d status %q requirement %+v", code, p.Status, got)
	}
	if ran || len(p.Stages[0].Requirements) != 1 {
		t.Fatal("the run went on after the Tester timed out")
	}
}

func TestTimeoutAfterTheChannelCallReturnedIsTheTestersOwn(t *testing.T) {
	r := rqkit.Requirement{ID: "S1.R1", Title: "x", Timeout: 50 * time.Millisecond, Check: func(t *rqkit.T) {
		core.Enter(t, "http", core.Player)()
		time.Sleep(time.Second)
	}}
	tt := one(r)
	tt.Manifest = manifestFor(tt, "http")
	_, p := runWith(t, tt, "S1")
	if c := p.Stages[0].Requirements[0].Code; c != "rq.error.tester_timeout" {
		t.Fatalf("code %q", c)
	}
}

func TestCheckThatFinishesInTimePasses(t *testing.T) {
	r := rqkit.Requirement{ID: "S1.R1", Title: "x", Timeout: time.Second, Check: func(t *rqkit.T) {
		if _, ok := t.Context().Deadline(); !ok {
			t.Error(rqkit.MsgHTTPRefused, rqkit.P{"service": "no-deadline"})
		}
	}}
	code, _ := runWith(t, one(r), "S1")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
}

func TestPanicEndsAsErrorWritesThePartAndExitsTwo(t *testing.T) {
	r := rqkit.Requirement{ID: "S1.R1", Title: "x", Check: func(t *rqkit.T) {
		t.Detail("before the crash")
		var m map[string]int
		m["a"] = 1 //nolint:staticcheck // the nil map write is the crash under test
	}}
	var code int
	var p results.Part
	_, stderr := capture(t, func() { code, p = runWith(t, one(r), "S1") })
	got := p.Stages[0].Requirements[0]
	if code != 2 || p.Status != results.Error || got.Status != results.Error || got.Code != "rq.error.tester_panic" || got.Params["req"] != "S1.R1" {
		t.Fatalf("exit %d status %q requirement %+v", code, p.Status, got)
	}
	if !strings.Contains(stderr, "assignment to entry in nil map") {
		t.Fatalf("stderr: %q", stderr)
	}
}

func TestErrorFromACheckIsNeverAFailedRequirement(t *testing.T) {
	r := rqkit.Requirement{ID: "S1.R1", Title: "x", Check: func(t *rqkit.T) {
		t.Error(rqkit.MsgHTTPRefused, rqkit.P{"service": "app"})
	}}
	code, p := runWith(t, one(r), "S1")
	if code != 2 || p.Status != results.Error || p.Stages[0].Requirements[0].Status != results.Error {
		t.Fatalf("exit %d status %q", code, p.Status)
	}
}

func TestStageInCodeButNotInManifestEndsAsErrorBeforeAnyCheck(t *testing.T) {
	ran := false
	tt := rqkit.Tester{
		Manifest: []byte("id: demo\nkind: challenge\nchannels: []\nstages:\n  - id: S1\n"),
		Stages: []rqkit.Stage{
			{ID: "S1", Title: "One", Requirements: []rqkit.Requirement{{ID: "S1.R1", Title: "x", Check: func(*rqkit.T) { ran = true }}}},
			{ID: "S2", Title: "Two", Requirements: []rqkit.Requirement{pass("S2.R1")}},
		},
	}
	var code int
	var p results.Part
	_, stderr := capture(t, func() { code, p = runWith(t, tt, "S1") })
	if code != 2 || p.Status != results.Error || ran || len(p.Stages) != 0 {
		t.Fatalf("exit %d status %q ran %v stages %v", code, p.Status, ran, p.Stages)
	}
	if !strings.Contains(stderr, "rq.error.tester_panic") || !strings.Contains(stderr, "S2") {
		t.Fatalf("stderr: %q", stderr)
	}
}

func TestStageInManifestButNotInCodeEndsAsError(t *testing.T) {
	tt := one(pass("S1.R1"))
	tt.Manifest = []byte("id: demo\nkind: challenge\nchannels: []\nstages:\n  - id: S1\n  - id: S2\n")
	code, p := runWith(t, tt, "S1")
	if code != 2 || p.Status != results.Error {
		t.Fatalf("exit %d status %q", code, p.Status)
	}
}

func TestStartUpRefusesBadTesters(t *testing.T) {
	cases := map[string]rqkit.Tester{
		"timeout of 31 s":       one(rqkit.Requirement{ID: "S1.R1", Title: "x", Timeout: 31 * time.Second, Check: func(*rqkit.T) {}}),
		"negative timeout":      one(rqkit.Requirement{ID: "S1.R1", Title: "x", Timeout: -time.Second, Check: func(*rqkit.T) {}}),
		"bad requirement id":    one(pass("R1")),
		"duplicate requirement": {Stages: []rqkit.Stage{{ID: "S1", Title: "One", Requirements: []rqkit.Requirement{pass("S1.R1"), pass("S1.R1")}}}},
		"no manifest":           {Manifest: []byte(" "), Stages: one(pass("S1.R1")).Stages},
		"duplicate message code": func() rqkit.Tester {
			tt := one(pass("S1.R1"))
			tt.Messages = []rqkit.Message{msgTooSmall, msgTooSmall}
			return tt
		}(),
	}
	for name, tt := range cases {
		t.Run(name, func(t *testing.T) {
			var code int
			var p results.Part
			capture(t, func() { code, p = runWith(t, tt, "S1") })
			if code != 2 || p.Status != results.Error || len(p.Stages) != 0 {
				t.Fatalf("exit %d status %q stages %v", code, p.Status, p.Stages)
			}
		})
	}
}

func TestTimeoutOfThirtySecondsIsAccepted(t *testing.T) {
	code, _ := runWith(t, one(rqkit.Requirement{ID: "S1.R1", Title: "x", Timeout: 30 * time.Second, Check: func(*rqkit.T) {}}), "S1")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
}

func TestChannelNotInTheManifestEndsAsErrorUndeclared(t *testing.T) {
	r := rqkit.Requirement{ID: "S1.R1", Title: "x", Check: func(t *rqkit.T) {
		core.Enter(t, "sql", core.Player)()
	}}
	tt := one(r)
	tt.Manifest = manifestFor(tt, "http")
	code, p := runWith(t, tt, "S1")
	got := p.Stages[0].Requirements[0]
	if code != 2 || got.Status != results.Error || got.Code != "rq.error.channel_undeclared" || got.Params["channel"] != "sql" {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
}

func runCmd(t *testing.T, tt rqkit.Tester, arg string) (int, string) {
	t.Helper()
	if tt.Manifest == nil {
		tt.Manifest = manifestFor(tt)
	}
	var code int
	stdout, _ := capture(t, func() { code = rqkit.RunGrace(tt, map[string]string{}, []string{arg}, 20*time.Millisecond) })
	return code, stdout
}

func TestDescribePrintsEveryStageAndRequirementInOrder(t *testing.T) {
	tt := rqkit.Tester{Stages: []rqkit.Stage{
		{ID: "S1", Title: "First", Requirements: []rqkit.Requirement{pass("S1.R1"), {ID: "S1.R2", Title: "slow", Timeout: 20 * time.Second, Check: func(*rqkit.T) {}}}},
		{ID: "S2", Title: "Second", Requirements: []rqkit.Requirement{pass("S2.R1")}},
	}}
	code, out := runCmd(t, tt, "describe")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	var d struct {
		Stages []struct {
			ID           string
			Title        string
			Requirements []struct {
				ID        string
				Title     string
				TimeoutMs int `json:"timeout_ms"`
			}
		}
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%v: %q", err, out)
	}
	var ids []string
	for _, s := range d.Stages {
		ids = append(ids, s.ID)
		for _, r := range s.Requirements {
			ids = append(ids, r.ID)
		}
	}
	if strings.Join(ids, ",") != "S1,S1.R1,S1.R2,S2,S2.R1" {
		t.Fatalf("ids %v", ids)
	}
	if d.Stages[0].Title != "First" || d.Stages[0].Requirements[0].Title != "title S1.R1" {
		t.Fatalf("titles: %+v", d)
	}
	if d.Stages[0].Requirements[0].TimeoutMs != 10000 || d.Stages[0].Requirements[1].TimeoutMs != 20000 {
		t.Fatalf("timeouts: %+v", d.Stages[0].Requirements)
	}
}

func TestCatalogPrintsEveryMessageWithItsParameterKinds(t *testing.T) {
	tt := one(pass("S1.R1"))
	tt.Messages = []rqkit.Message{msgTooSmall}
	code, out := runCmd(t, tt, "catalog")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	var c results.Catalog
	if err := json.Unmarshal([]byte(out), &c); err != nil {
		t.Fatal(err)
	}
	e := c.Messages["value_too_small"]
	if c.Challenge != "demo" || e.EN != "got {got}, expected at least {want}" || e.Params["got"] != "int" || e.Params["want"] != "int" || e.Tip != "raise the value" {
		t.Fatalf("catalog: %+v", c)
	}
	if c.Titles["S1"] != "One" || c.Titles["S1.R1"] != "title S1.R1" {
		t.Fatalf("titles: %v", c.Titles)
	}
}

func TestUnknownSubcommandExitsTwo(t *testing.T) {
	code, out := runCmd(t, one(pass("S1.R1")), "bogus")
	if code != 2 || out != "" {
		t.Fatalf("exit %d stdout %q", code, out)
	}
}
