package results_test

import (
	"reflect"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/schemas"
)

func described() []results.Stage {
	return []results.Stage{
		{ID: "S1", Requirements: []results.Requirement{{ID: "S1.R1"}}},
		{ID: "S2", Requirements: []results.Requirement{{ID: "S2.R1"}, {ID: "S2.R2"}}},
		{ID: "S3", Requirements: []results.Requirement{{ID: "S3.R1"}}},
	}
}

func skipped(id string, reqs ...string) results.Stage {
	s := results.Stage{ID: id, Status: results.NotRun}
	for _, r := range reqs {
		s.Requirements = append(s.Requirements, results.Requirement{
			ID: r, Status: results.NotRun, Code: "rq.not_run.earlier_stage", Message: "not run: an earlier Stage failed",
		})
	}
	return s
}

func buildDescribed(t *testing.T, parts []results.Part, gate ...string) results.File {
	t.Helper()
	x := extra(gate...)
	x.Describe = described()
	f, err := results.Build(parts, x)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestAFailedFirstStageOfThreeGivesNotRunStagesTwoAndThreeWithTheirRequirements(t *testing.T) {
	f := buildDescribed(t, []results.Part{readPart(t, "testdata/fail")}, "S1", "S2", "S3")

	want := []results.Stage{skipped("S2", "S2.R1", "S2.R2"), skipped("S3", "S3.R1")}
	if len(f.Stages) != 3 || f.Stages[0].ID != "S1" || !reflect.DeepEqual(f.Stages[1:], want) {
		t.Errorf("stages %+v", f.Stages)
	}
}

func TestAPassingPartialOrErrorRunListsNoNotRunStage(t *testing.T) {
	failedButErrored := readPart(t, "testdata/fail")
	failedButErrored.Status = results.Error
	errored := readPart(t, "testdata/two-stages/1")
	errored.Status, errored.Stages[0].Status = results.Error, results.Error
	cases := map[string]struct {
		parts []results.Part
		want  results.Status
	}{
		"pass":                     {twoParts(t), results.Pass},
		"partial":                  {twoParts(t)[:1], results.Partial},
		"error":                    {[]results.Part{errored}, results.Error},
		"error with a failed part": {[]results.Part{failedButErrored}, results.Error},
	}
	for name, c := range cases {
		gate := []string{"S1", "S2", "S3"}
		if c.want == results.Pass {
			gate = gate[:2]
		}
		f := buildDescribed(t, c.parts, gate...)
		if f.Status != c.want || len(f.Stages) != len(c.parts) {
			t.Errorf("%s: status %q stages %+v", name, f.Status, f.Stages)
		}
	}
}

func TestValidateAcceptsAFileWithNotRunStagesAndTheStatusStaysFail(t *testing.T) {
	f := buildDescribed(t, []results.Part{readPart(t, "testdata/fail")}, "S1", "S2", "S3")

	entry, err := results.EntryFromTemplate("counter is {got:int}, expected {want:int}")
	if err != nil {
		t.Fatal(err)
	}
	catalog := results.Catalog{Messages: map[string]results.CatalogEntry{"counter_wrong_value": entry}}

	if len(f.Stages) != 3 || f.Stages[1].Status != results.NotRun || f.Stages[2].Status != results.NotRun {
		t.Fatalf("stages %+v", f.Stages)
	}
	if errs := results.Validate(f, catalog); len(errs) != 0 || f.Status != results.Fail {
		t.Errorf("status %q errors %v", f.Status, errs)
	}
	out, err := results.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := schemas.Check(schemas.Results, out); err != nil {
		t.Errorf("does not match the schema: %v", err)
	}
}
