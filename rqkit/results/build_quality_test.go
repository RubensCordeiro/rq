package results_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/schemas"
)

func TestBuildQualityGivesTheSameBytesForTheSameInput(t *testing.T) {
	x := extra("S1", "S2")
	x.Quality = map[string]string{"Q5": "pass", "Q1": "fail", "Q3": "warn", "Q2": "pass", "Q4": "pass"}
	var first []byte
	for i := range 5 {
		f, err := results.Build(twoParts(t), x)
		if err != nil {
			t.Fatal(err)
		}
		out, err := results.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = out
			if !strings.Contains(string(out), `"Q1": "fail"`) {
				t.Fatalf("no quality in %s", out)
			}
			if err := schemas.Check(schemas.Results, out); err != nil {
				t.Fatalf("schema: %v", err)
			}
		} else if !bytes.Equal(first, out) {
			t.Fatalf("bytes differ on build %d", i)
		}
	}
}

func TestBuildWithoutQualityWritesAnEmptyMap(t *testing.T) {
	f := build(t, twoParts(t), "S1", "S2")
	if f.Quality == nil || len(f.Quality) != 0 {
		t.Errorf("quality %v", f.Quality)
	}
}
