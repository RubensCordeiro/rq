package results_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/schemas"
)

func checkSchema(t *testing.T, v any) error {
	t.Helper()
	out, err := results.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return schemas.Check(schemas.Results, out)
}

func TestExtraIntegrityModifiedGivesFailEvenWhenEveryStagePassed(t *testing.T) {
	x := extra("S1", "S2")
	x.Integrity = results.IntegrityModified
	f, err := results.Build(twoParts(t), x)
	if err != nil {
		t.Fatal(err)
	}
	if f.Status != results.Fail || f.Integrity != "modified" {
		t.Errorf("status %q integrity %q", f.Status, f.Integrity)
	}
	if err := checkSchema(t, f); err != nil {
		t.Error(err)
	}
}

func TestAPartialRunWithModifiedIntegrityIsFail(t *testing.T) {
	x := extra("S1", "S2")
	x.Integrity = results.IntegrityModified
	f, err := results.Build(twoParts(t)[1:], x)
	if err != nil {
		t.Fatal(err)
	}
	if f.Status != results.Fail {
		t.Errorf("status %q", f.Status)
	}
}

func withChecks(p results.Part, integrity string, statuses ...results.Status) results.Part {
	s := results.PartStage{ID: "I", Title: "Integrity checks", Status: results.Pass}
	for i, st := range statuses {
		r := results.PartRequirement{Requirement: results.Requirement{ID: "I" + strconv.Itoa(i+1), Status: st}}
		if st != results.Pass {
			r.Code, s.Status = "setting_changed", st
		}
		s.Requirements = append(s.Requirements, r)
	}
	p.IntegrityChecks = []results.PartStage{s}
	p.Integrity = integrity
	return p
}

func TestBuildJoinsTheIntegrityChecksOfEveryPartIntoOneStage(t *testing.T) {
	parts := twoParts(t)
	parts[0] = withChecks(parts[0], "ok", results.Pass, results.Pass)
	parts[1] = withChecks(parts[1], "modified", results.Pass, results.Fail)
	f := build(t, parts, "S1", "S2")
	if f.Status != results.Fail || f.Integrity != "modified" {
		t.Fatalf("status %q integrity %q", f.Status, f.Integrity)
	}
	if len(f.IntegrityChecks) != 1 || f.IntegrityChecks[0].Status != results.Fail {
		t.Fatalf("integrity_checks %+v", f.IntegrityChecks)
	}
	got := f.IntegrityChecks[0].Requirements
	if len(got) != 2 || got[0].ID != "I1" || got[0].Status != results.Pass || got[1].ID != "I2" || got[1].Status != results.Fail || got[1].Code != "setting_changed" {
		t.Errorf("requirements %+v", got)
	}
}

func TestAFileWithModifiedIntegrityIsFailEvenWhenSomethingEndedAsError(t *testing.T) {
	parts := twoParts(t)
	parts[0] = withChecks(parts[0], "modified", results.Fail, results.Error)
	if f := build(t, parts, "S1", "S2"); f.Status != results.Fail {
		t.Errorf("status %q", f.Status)
	}
}

func TestASyntheticR0WithAStartCodeValidates(t *testing.T) {
	for _, code := range []string{"rq.start.not_healthy", "rq.start.oom", "rq.integrity.image_modified"} {
		p := syntheticPart(t, code)
		f := build(t, []results.Part{p}, "S1")
		if f.Status != results.Fail || f.Stages[0].Requirements[0].ID != "S1.R0" {
			t.Fatalf("%s: status %q stages %+v", code, f.Status, f.Stages)
		}
		if errs := results.Validate(f, results.Catalog{}); len(errs) != 0 {
			t.Errorf("%s: %v", code, errs)
		}
		if err := checkSchema(t, f); err != nil {
			t.Errorf("%s: results: %v", code, err)
		}
		if err := checkSchema(t, p); err != nil {
			t.Errorf("%s: part: %v", code, err)
		}
	}
}

func syntheticPart(t *testing.T, code string) results.Part {
	t.Helper()
	p := twoParts(t)[0]
	p.Status = results.Fail
	p.Stages = []results.PartStage{{ID: "S1", Status: results.Fail, Requirements: []results.PartRequirement{
		{Requirement: results.Requirement{ID: "S1.R0", Status: results.Fail, Code: code, Params: map[string]any{"service": "app"}}},
	}}}
	return p
}

func TestASyntheticR0ForAKilledTesterValidatesAsAnError(t *testing.T) {
	p := twoParts(t)[0]
	p.Status = results.Error
	p.Stages = []results.PartStage{{ID: "S1", Status: results.Error, Requirements: []results.PartRequirement{
		{Requirement: results.Requirement{ID: "S1.R0", Status: results.Error, Code: "rq.error.stage_killed"}},
	}}}
	f := build(t, []results.Part{p}, "S1")
	if errs := results.Validate(f, results.Catalog{}); f.Status != results.Error || len(errs) != 0 {
		t.Errorf("status %q, %v", f.Status, errs)
	}
	if err := checkSchema(t, f); err != nil {
		t.Error(err)
	}
}

func TestASyntheticR0WithAnyOtherCodeIsRefused(t *testing.T) {
	cases := map[string]results.Requirement{
		"another built-in code": {ID: "S1.R0", Status: results.Fail, Code: "rq.http.refused", Params: map[string]any{"service": "app"}},
		"a pass":                {ID: "S1.R0", Status: results.Pass},
	}
	for name, r := range cases {
		f := build(t, []results.Part{syntheticPart(t, "rq.start.oom")}, "S1")
		f.Stages[0].Requirements[0] = r
		if errs := results.Validate(f, results.Catalog{}); len(errs) != 1 || !strings.Contains(errs[0].Error(), "S1.R0") {
			t.Errorf("%s: Validate: want one error naming S1.R0, got %v", name, errs)
		}
		if err := checkSchema(t, f); err == nil {
			t.Errorf("%s: the schema accepted it", name)
		}
	}
}

func TestTheSchemaRefusesModifiedIntegrityWithAPassOrPartialStatus(t *testing.T) {
	for _, status := range []results.Status{results.Pass, results.Partial} {
		f := build(t, twoParts(t), "S1", "S2")
		f.Integrity, f.Status = results.IntegrityModified, status
		if err := checkSchema(t, f); err == nil || !strings.Contains(err.Error(), "/status") {
			t.Errorf("results %s: want an error at /status, got %v", status, err)
		}
		p := twoParts(t)[0]
		p.Integrity, p.Status = results.IntegrityModified, status
		if err := checkSchema(t, p); err == nil || !strings.Contains(err.Error(), "/status") {
			t.Errorf("part %s: want an error at /status, got %v", status, err)
		}
	}
}

func TestValidateRefusesModifiedIntegrityWithAPassOrPartialStatus(t *testing.T) {
	for _, status := range []results.Status{results.Pass, results.Partial} {
		f := build(t, twoParts(t), "S1", "S2")
		f.Integrity, f.Status = results.IntegrityModified, status
		errs := results.Validate(f, sampleCatalog())
		if len(errs) != 1 || !strings.Contains(errs[0].Error(), "modified") {
			t.Errorf("%s: want one error about modified integrity, got %v", status, errs)
		}
	}
}
