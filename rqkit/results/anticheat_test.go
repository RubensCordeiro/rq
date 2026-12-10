package results_test

import (
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/schemas"
)

func hiddenPart(t *testing.T, stage, req string, status results.Status) results.Part {
	t.Helper()
	p := twoParts(t)[0]
	p.Status = status
	r := results.PartRequirement{Requirement: results.Requirement{ID: req, Status: status, DurationMs: 5}, Title: "secret title"}
	if status != results.Pass {
		r.Code = "answers_fixed_data"
		r.Params = map[string]any{"got": 7}
		r.Message = "the service answered like fixed data"
		r.Tip = "secret tip"
		r.Detail = []string{"secret detail"}
	}
	p.Stages = []results.PartStage{}
	list := []results.PartStage{{ID: stage, Title: "secret stage", Status: status, Requirements: []results.PartRequirement{r}}}
	if strings.HasPrefix(stage, "AC") {
		p.AntiCheat = list
	} else {
		p.Extensions = list
	}
	return p
}

func TestAFailedAntiCheatRequirementGivesTopStatusFailWithTheCodeOnly(t *testing.T) {
	parts := append(twoParts(t), hiddenPart(t, "AC1", "AC1", results.Fail))
	f := build(t, parts, "S1", "S2", "AC1")
	if f.Status != results.Fail || len(f.Stages) != 2 || len(f.AntiCheat) != 1 {
		t.Fatalf("status %q stages %d anti_cheat %+v", f.Status, len(f.Stages), f.AntiCheat)
	}
	r := f.AntiCheat[0].Requirements[0]
	if r.Code != "answers_fixed_data" || r.Message != "" || r.Params != nil {
		t.Errorf("requirement %+v", r)
	}
	out, err := results.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "secret") {
		t.Errorf("results.json leaks: %s", out)
	}
	if err := schemas.Check(schemas.Results, out); err != nil {
		t.Error(err)
	}
	catalog := results.Catalog{Messages: map[string]results.CatalogEntry{
		"answers_fixed_data": {EN: "the service answered like fixed data {got:int}", Params: map[string]string{"got": "int"}},
	}}
	if errs := results.Validate(f, catalog); len(errs) != 0 {
		t.Errorf("a file with the code only must be valid: %v", errs)
	}
	if errs := results.Validate(f, results.Catalog{}); len(errs) != 1 {
		t.Errorf("an unknown anti-cheat code must still be refused: %v", errs)
	}
}

func TestAFailedExtensionShowsInItsListAndDoesNotChangeTheTopStatus(t *testing.T) {
	parts := append(twoParts(t), hiddenPart(t, "X1", "X1.R1", results.Fail))
	f := build(t, parts, "S1", "S2")
	if f.Status != results.Pass {
		t.Errorf("status %q", f.Status)
	}
	if len(f.Stages) != 2 || len(f.Extensions) != 1 {
		t.Fatalf("stages %d extensions %+v", len(f.Stages), f.Extensions)
	}
	r := f.Extensions[0].Requirements[0]
	if f.Extensions[0].Status != results.Fail || r.Code != "answers_fixed_data" || r.Message == "" {
		t.Errorf("extension %+v", f.Extensions[0])
	}
}

func TestARunNeedsEveryStageAndAntiCheatPassedToBeAPass(t *testing.T) {
	withAC := append(twoParts(t), hiddenPart(t, "AC1", "AC1", results.Pass))
	if f := build(t, withAC, "S1", "S2", "AC1"); f.Status != results.Pass {
		t.Errorf("every Stage and AC passed: status %q", f.Status)
	}
	if f := build(t, twoParts(t), "S1", "S2", "AC1"); f.Status != results.Partial {
		t.Errorf("without AC: status %q", f.Status)
	}
}

func TestAnExtensionThatEndsAsErrorDoesNotChangeTheTopStatus(t *testing.T) {
	parts := append(twoParts(t), hiddenPart(t, "X1", "X1.R1", results.Error))
	f := build(t, parts, "S1", "S2")
	if f.Status != results.Pass {
		t.Errorf("status %q", f.Status)
	}
	if len(f.Extensions) != 1 || f.Extensions[0].Status != results.Error {
		t.Errorf("extensions %+v", f.Extensions)
	}
}
