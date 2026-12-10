package rqkit_test

import (
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

func TestAFailingIntegrityRequirementSkipsTheStagesAndExitsOne(t *testing.T) {
	ran := false
	stage := func(id string) rqkit.Stage {
		return rqkit.Stage{ID: id, Title: id, Requirements: []rqkit.Requirement{
			{ID: id + ".R1", Title: "x", Check: func(*rqkit.T) { ran = true }},
		}}
	}
	tt := rqkit.Tester{
		Integrity: []rqkit.Requirement{failing("I1"), pass("I2")},
		Stages:    []rqkit.Stage{stage("S1"), stage("S2")},
	}
	code, p := runWith(t, tt, "S1,S2")
	if code != 1 || p.Status != results.Fail || p.Integrity != "modified" || ran {
		t.Fatalf("exit %d, status %q, integrity %q, Stage ran: %v", code, p.Status, p.Integrity, ran)
	}
	if len(p.IntegrityChecks) != 1 || p.IntegrityChecks[0].ID != "I" || p.IntegrityChecks[0].Status != results.Fail {
		t.Fatalf("integrity_checks: %+v", p.IntegrityChecks)
	}
	if got, want := outcomes(p.IntegrityChecks[0]), "I1=fail value_too_small;I2=pass ;"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if len(p.Stages) != 2 || p.Stages[0].Status != results.NotRun || p.Stages[1].Status != results.NotRun {
		t.Fatalf("stages: %+v", p.Stages)
	}
	if got, want := outcomes(p.Stages[0])+outcomes(p.Stages[1]), "S1.R1=not_run rq.not_run.integrity;S2.R1=not_run rq.not_run.integrity;"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestAnIntegrityRequirementThatCrashesEndsTheRunAsErrorWithoutRunningTheStages(t *testing.T) {
	ran := false
	tt := rqkit.Tester{
		Integrity: []rqkit.Requirement{{ID: "I1", Title: "x", Check: func(*rqkit.T) { panic("boom") }}},
		Stages: []rqkit.Stage{{ID: "S1", Title: "One", Requirements: []rqkit.Requirement{
			{ID: "S1.R1", Title: "x", Check: func(*rqkit.T) { ran = true }},
		}}},
	}
	code, p := runWith(t, tt, "S1")
	if code != 2 || p.Status != results.Error || p.Integrity != results.IntegrityOK || ran {
		t.Fatalf("exit %d, status %q, integrity %q, Stage ran: %v", code, p.Status, p.Integrity, ran)
	}
}

func TestAnIntegrityRequirementMustHaveAnIdLikeI1(t *testing.T) {
	tt := rqkit.Tester{
		Integrity: []rqkit.Requirement{pass("S1.R2")},
		Stages:    []rqkit.Stage{{ID: "S1", Title: "One", Requirements: []rqkit.Requirement{pass("S1.R1")}}},
	}
	code, p := runWith(t, tt, "S1")
	if code != 2 || p.Status != results.Error {
		t.Fatalf("exit %d, status %q", code, p.Status)
	}
}

func TestIntegrityRequirementsRunBeforeTheStagesButNotInCalibrate(t *testing.T) {
	var order []string
	mk := func(id string) rqkit.Requirement {
		return rqkit.Requirement{ID: id, Title: id, Check: func(*rqkit.T) { order = append(order, id) }}
	}
	tt := rqkit.Tester{
		Integrity: []rqkit.Requirement{mk("I1")},
		Stages:    []rqkit.Stage{{ID: "S1", Title: "One", Requirements: []rqkit.Requirement{mk("S1.R1")}}},
	}
	tt.Manifest = manifestFor(tt)
	if code := rqkit.RunGrace(tt, map[string]string{"RQ_OUT": t.TempDir()}, []string{"calibrate"}, time.Second); code != 0 || len(order) != 0 {
		t.Fatalf("calibrate: exit %d, ran %v", code, order)
	}
	code, p := runWith(t, tt, "S1")
	if code != 0 || p.Integrity != results.IntegrityOK || strings.Join(order, ",") != "I1,S1.R1" {
		t.Fatalf("exit %d, integrity %q, ran %v", code, p.Integrity, order)
	}
	if len(p.IntegrityChecks) != 1 || p.IntegrityChecks[0].Status != results.Pass || len(p.Stages) != 1 {
		t.Fatalf("integrity_checks %+v stages %+v", p.IntegrityChecks, p.Stages)
	}
}

func TestIntegrityChecksThatUseUpTheirBudgetKeepTheStagesFromRunning(t *testing.T) {
	ran := false
	tt := rqkit.Tester{
		Integrity: []rqkit.Requirement{
			{ID: "I1", Title: "slow", Check: func(t *rqkit.T) { <-t.Context().Done() }},
			pass("I2"),
		},
		Stages: []rqkit.Stage{{ID: "S1", Title: "One", Requirements: []rqkit.Requirement{
			{ID: "S1.R1", Title: "x", Check: func(*rqkit.T) { ran = true }},
		}}},
	}
	tt.Manifest = append(manifestFor(tt), []byte("budgets:\n  stage_s: 1\n")...)
	code, p := runWith(t, tt, "S1")
	if code != 1 || p.Status != results.Fail || p.Integrity != results.IntegrityOK || ran {
		t.Fatalf("exit %d, status %q, integrity %q, Stage ran: %v", code, p.Status, p.Integrity, ran)
	}
	if got, want := outcomes(p.IntegrityChecks[0])+outcomes(p.Stages[0]), "I1=pass ;I2=not_run rq.not_run.budget;S1.R1=not_run rq.not_run.budget;"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if p.Stages[0].Status != results.NotRun {
		t.Fatalf("stage status %q", p.Stages[0].Status)
	}
}
