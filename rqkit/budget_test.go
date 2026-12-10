package rqkit_test

import (
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/internal/core"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

func sleeper(id string, d time.Duration) rqkit.Requirement {
	return rqkit.Requirement{ID: id, Title: "title " + id, Check: func(*rqkit.T) { time.Sleep(d) }}
}

func runOnFakeClock(t *testing.T, tt rqkit.Tester, env map[string]string) (code int, p results.Part) {
	t.Helper()
	if tt.Manifest == nil {
		tt.Manifest = manifestFor(tt)
	}
	dir := t.TempDir()
	env["RQ_OUT"] = dir
	synctest.Test(t, func(t *testing.T) {
		code = rqkit.Run(tt, env, nil)
		// Abandoned checks must finish before the bubble can close.
		time.Sleep(24 * time.Hour)
	})
	p, err := results.ReadPart(dir)
	if err != nil {
		t.Fatal(err)
	}
	return code, p
}

func outcomes(s results.PartStage) string {
	out := ""
	for _, r := range s.Requirements {
		out += r.ID + "=" + string(r.Status) + " " + r.Code + ";"
	}
	return out
}

func TestBudgetAStageOverItsBudgetMarksTheRestNotRunAndFails(t *testing.T) {
	tt := rqkit.Tester{Stages: []rqkit.Stage{{ID: "S1", Title: "One", Budget: 3 * time.Second, Requirements: []rqkit.Requirement{
		sleeper("S1.R1", 2*time.Second), sleeper("S1.R2", 2*time.Second), sleeper("S1.R3", 2*time.Second),
	}}}}
	code, p := runOnFakeClock(t, tt, map[string]string{"RQ_STAGES": "S1"})
	if code != 1 || p.Status != results.Fail || p.Stages[0].Status != results.Fail {
		t.Fatalf("exit %d status %q stage %q", code, p.Status, p.Stages[0].Status)
	}
	if got, want := outcomes(p.Stages[0]), "S1.R1=pass ;S1.R2=pass ;S1.R3=not_run rq.not_run.budget;"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	r := p.Stages[0].Requirements[2]
	if r.Message != "not run: the time budget of the run was used up" || r.Title != "title S1.R3" || r.DurationMs != 0 {
		t.Fatalf("not run requirement: %+v", r)
	}
	if p.Meta.DurationMs != 4000 {
		t.Fatalf("duration %d ms, the two checks took 4000", p.Meta.DurationMs)
	}
}

type budgets struct {
	RunBudgetMs int `json:"run_budget_ms"`
	Stages      []struct {
		ID       string
		BudgetMs int `json:"budget_ms"`
	}
}

func described(t *testing.T, tt rqkit.Tester) budgets {
	t.Helper()
	code, out := runCmd(t, tt, "describe")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	var b budgets
	if err := json.Unmarshal([]byte(out), &b); err != nil {
		t.Fatalf("%v: %q", err, out)
	}
	return b
}

func TestBudgetABossManifestGets90And300Seconds(t *testing.T) {
	tt := one(pass("S1.R1"))
	tt.Manifest = []byte("id: demo\nkind: boss\nstages:\n  - id: S1\n")
	b := described(t, tt)
	if b.Stages[0].BudgetMs != 90000 || b.RunBudgetMs != 300000 {
		t.Fatalf("stage %d ms, run %d ms", b.Stages[0].BudgetMs, b.RunBudgetMs)
	}
}

func TestBudgetRQBudgetMSSmallerThanTheStageBudgetWins(t *testing.T) {
	tt := one(sleeper("S1.R1", 2*time.Second))
	tt.Stages[0].Requirements = append(tt.Stages[0].Requirements, sleeper("S1.R2", 2*time.Second), sleeper("S1.R3", 2*time.Second))
	code, p := runOnFakeClock(t, tt, map[string]string{"RQ_STAGES": "S1", "RQ_BUDGET_MS": "3000"})
	if code != 1 {
		t.Fatalf("exit %d", code)
	}
	if got, want := outcomes(p.Stages[0]), "S1.R1=pass ;S1.R2=pass ;S1.R3=not_run rq.not_run.budget;"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestBudgetARequirementDeadlineShrinksToWhatIsLeft(t *testing.T) {
	cases := map[string]struct {
		stage  time.Duration
		env    map[string]string
		wantMs float64
	}{
		"of the Stage budget": {3 * time.Second, map[string]string{"RQ_STAGES": "S1"}, 1000},
		"of the run budget":   {time.Minute, map[string]string{"RQ_STAGES": "S1", "RQ_BUDGET_MS": "2500"}, 500},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			slowAnswer := rqkit.Requirement{ID: "S1.R2", Title: "x", Check: func(t *rqkit.T) {
				defer core.Enter(t, "http", core.Player)()
				<-t.Context().Done()
				core.FailTimeout(t)
			}}
			tt := rqkit.Tester{Stages: []rqkit.Stage{{ID: "S1", Title: "One", Budget: c.stage, Requirements: []rqkit.Requirement{sleeper("S1.R1", 2*time.Second), slowAnswer}}}}
			tt.Manifest = manifestFor(tt, "http")
			_, p := runOnFakeClock(t, tt, c.env)
			r := p.Stages[0].Requirements[1]
			if r.Code != "rq.timeout" || r.Params["limit"] != c.wantMs || float64(r.DurationMs) != c.wantMs {
				t.Fatalf("requirement: %+v", r)
			}
		})
	}
}

func TestBudgetACheckStuckPastItsDeadlinePlus2sIsAbandonedAndTheRunGoesOn(t *testing.T) {
	stuck := rqkit.Requirement{ID: "S1.R1", Title: "x", Timeout: 5 * time.Second, Check: func(t *rqkit.T) {
		defer core.Enter(t, "http", core.Player)()
		time.Sleep(time.Hour)
	}}
	tt := one(stuck)
	tt.Stages[0].Requirements = append(tt.Stages[0].Requirements, pass("S1.R2"))
	tt.Manifest = manifestFor(tt, "http")
	code, p := runOnFakeClock(t, tt, map[string]string{"RQ_STAGES": "S1"})
	if got, want := outcomes(p.Stages[0]), "S1.R1=fail rq.timeout;S1.R2=pass ;"; code != 1 || got != want {
		t.Fatalf("exit %d, got %s, want %s", code, got, want)
	}
	if d := p.Stages[0].Requirements[0].DurationMs; d != 7000 {
		t.Fatalf("abandoned after %d ms, want 7000", d)
	}
}

func TestBudgetACheckStuckInTheTestersOwnWorkIsATesterTimeout(t *testing.T) {
	r := sleeper("S1.R1", time.Hour)
	r.Timeout = 5 * time.Second
	code, p := runOnFakeClock(t, one(r), map[string]string{"RQ_STAGES": "S1"})
	got := p.Stages[0].Requirements[0]
	if code != 2 || got.Code != "rq.error.tester_timeout" || got.DurationMs != 7000 {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
}

func TestBudgetLaterStagesAreNotRunWhenTheRunBudgetIsGone(t *testing.T) {
	tt := rqkit.Tester{
		Manifest: []byte("id: demo\nbudgets: {run_s: 3}\nstages:\n  - id: S1\n  - id: S2\n  - id: S3\n"),
		Stages: []rqkit.Stage{
			{ID: "S1", Title: "One", Requirements: []rqkit.Requirement{sleeper("S1.R1", 2*time.Second), sleeper("S1.R2", 2*time.Second)}},
			{ID: "S2", Title: "Two", Requirements: []rqkit.Requirement{pass("S2.R1"), pass("S2.R2")}},
			{ID: "S3", Title: "Three", Requirements: []rqkit.Requirement{pass("S3.R1")}},
		},
	}
	code, p := runOnFakeClock(t, tt, map[string]string{"RQ_STAGES": "S1,S2,S3"})
	if code != 1 || p.Status != results.Fail || len(p.Stages) != 3 {
		t.Fatalf("exit %d status %q stages %+v", code, p.Status, p.Stages)
	}
	if p.Stages[0].Status != results.Pass || p.Stages[1].Status != results.Fail || p.Stages[2].Status != results.Fail {
		t.Fatalf("stages: %+v", p.Stages)
	}
	if got, want := outcomes(p.Stages[1])+outcomes(p.Stages[2]), "S2.R1=not_run rq.not_run.budget;S2.R2=not_run rq.not_run.budget;S3.R1=not_run rq.not_run.budget;"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestBudgetDescribeShowsTheEffectiveBudgets(t *testing.T) {
	stages := []rqkit.Stage{
		{ID: "S1", Title: "One", Requirements: []rqkit.Requirement{pass("S1.R1")}},
		{ID: "S2", Title: "Two", Budget: 5 * time.Second, Requirements: []rqkit.Requirement{pass("S2.R1")}},
	}
	cases := map[string]struct {
		manifest        string
		s1Ms, s2Ms, run int
	}{
		"defaults":      {"kind: challenge\n", 60000, 5000, 120000},
		"from manifest": {"kind: boss\nbudgets: {stage_s: 75, run_s: 240}\n", 75000, 5000, 240000},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			b := described(t, rqkit.Tester{Stages: stages, Manifest: []byte("id: demo\n" + c.manifest + "stages:\n  - id: S1\n  - id: S2\n")})
			if b.Stages[0].BudgetMs != c.s1Ms || b.Stages[1].BudgetMs != c.s2Ms || b.RunBudgetMs != c.run {
				t.Fatalf("budgets: %+v", b)
			}
		})
	}
}
