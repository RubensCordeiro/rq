package results_test

import (
	"os"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit/results"
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func failFile(t *testing.T) results.File {
	t.Helper()
	f, err := results.Read("../testdata/results/fail.json")
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func failRequirement(f *results.File) *results.Requirement {
	return &f.Stages[0].Requirements[1]
}

func TestValidateAcceptsFileWhoseCodesAreAllInCatalog(t *testing.T) {
	if errs := results.Validate(failFile(t), sampleCatalog()); len(errs) != 0 {
		t.Errorf("want no errors, got %v", errs)
	}
}

func TestValidateNamesRequirementWithUnknownCode(t *testing.T) {
	f := failFile(t)
	failRequirement(&f).Code = "made_up"
	errs := results.Validate(f, sampleCatalog())
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "S1.R2") || !strings.Contains(errs[0].Error(), "made_up") {
		t.Errorf("want one error naming S1.R2 and made_up, got %v", errs)
	}
}

func TestValidateRefusesPassingRequirementWithCode(t *testing.T) {
	f := failFile(t)
	f.Stages[0].Requirements[0].Code = "counter_wrong_value"
	errs := results.Validate(f, sampleCatalog())
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "S1.R1") {
		t.Errorf("want one error naming S1.R1, got %v", errs)
	}
}

func TestValidateChecksParameterNamesKindsIdLengthAndPercent(t *testing.T) {
	cases := []struct {
		name   string
		code   string
		params map[string]any
	}{
		{"missing name", "counter_wrong_value", map[string]any{"got": 0, "path": "/c"}},
		{"extra name", "counter_wrong_value", map[string]any{"got": 0, "want": 1, "path": "/c", "x": 1}},
		{"wrong kind", "counter_wrong_value", map[string]any{"got": "0", "want": 1, "path": "/c"}},
		{"id over 64", "counter_wrong_value", map[string]any{"got": 0, "want": 1, "path": strings.Repeat("p", 65)}},
		{"pct over 100", "all_kinds", map[string]any{"a": 1, "b": 1, "c": 1, "d": 1, "e": 101, "f": "x"}},
		{"pct under 0", "all_kinds", map[string]any{"a": 1, "b": 1, "c": 1, "d": 1, "e": -1, "f": "x"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := failFile(t)
			r := failRequirement(&f)
			r.Code, r.Params = c.code, c.params
			errs := results.Validate(f, sampleCatalog())
			if len(errs) != 1 || !strings.Contains(errs[0].Error(), "S1.R2") {
				t.Errorf("want one error naming S1.R2, got %v", errs)
			}
		})
	}
}

func TestValidateAcceptsBuiltinRqCodesWithoutCatalogEntry(t *testing.T) {
	f := failFile(t)
	if errs := results.Validate(f, results.Catalog{Messages: map[string]results.CatalogEntry{
		"counter_wrong_value": sampleCatalog().Messages["counter_wrong_value"],
	}}); len(errs) != 0 {
		t.Errorf("rq.not_run.earlier_stage is built in, got %v", errs)
	}
	f.Stages[1].Requirements[0].Params = map[string]any{"x": 1}
	if errs := results.Validate(f, sampleCatalog()); len(errs) != 1 {
		t.Errorf("extra parameter on a built-in code must be refused, got %v", errs)
	}
}

func TestValidateReportsEachBadRequirementOnce(t *testing.T) {
	f := failFile(t)
	failRequirement(&f).Code = "made_up"
	f.Stages[1].Requirements[0].Code = "also_made_up"
	if errs := results.Validate(f, sampleCatalog()); len(errs) != 2 {
		t.Errorf("want 2 errors, got %v", errs)
	}
}
