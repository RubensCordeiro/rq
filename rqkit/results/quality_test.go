package results_test

import (
	"testing"

	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/schemas"
)

func TestResultsSchema(t *testing.T) {
	cases := []struct {
		name    string
		quality map[string]string
		ok      bool
	}{
		{"empty quality map is valid", map[string]string{}, true},
		{"q1 to q5 valid", map[string]string{"Q1": "pass", "Q2": "warn", "Q3": "fail", "Q4": "pass", "Q5": "pass"}, true},
		{"q9 refused", map[string]string{"Q9": "pass"}, false},
		{"value ok refused", map[string]string{"Q1": "ok"}, false},
		{"value error refused", map[string]string{"Q1": "error"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := failFile(t)
			f.Quality = tc.quality
			out, err := results.Marshal(f)
			if err != nil {
				t.Fatal(err)
			}
			if got := schemas.Check(schemas.Results, out); (got == nil) != tc.ok {
				t.Errorf("schema: ok=%v, got %v", tc.ok, got)
			}
			errs := results.Validate(f, sampleCatalog())
			if (len(errs) == 0) != tc.ok {
				t.Errorf("Validate: ok=%v, got %v", tc.ok, errs)
			}
		})
	}
}
