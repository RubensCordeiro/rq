package rqkit_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

func TestTesterIgnoresTheBriefFieldsOfTheManifestAndWritesTheSamePart(t *testing.T) {
	plain := "id: demo\nchallenge_version: 1.0.0\nstages:\n  - id: S1\n"
	briefed := plain + `    ask: SECRET-ASK
    decision_points:
      - {id: S1.DP1, part: settings, ask: SECRET-QUESTION}
brief_template: guided
`
	var parts []string
	for _, yml := range []string{plain, briefed} {
		tt := rqkit.Tester{Manifest: []byte(yml), Stages: []rqkit.Stage{{ID: "S1", Title: "First", Requirements: []rqkit.Requirement{pass("S1.R1")}}}}
		code, p := runWith(t, tt, "S1")
		if code != 0 {
			t.Fatalf("exit %d for\n%s", code, yml)
		}
		p.Meta.DurationMs = 0
		p.Stages[0].Requirements[0].DurationMs = 0
		b, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		parts = append(parts, string(b))
	}
	if parts[0] != parts[1] {
		t.Errorf("parts differ:\n%s\n%s", parts[0], parts[1])
	}
	for _, leaked := range []string{"SECRET", "brief", "decision", "S1.DP1"} {
		if strings.Contains(parts[1], leaked) {
			t.Errorf("part holds %q: %s", leaked, parts[1])
		}
	}
}

func TestTesterRefusesAManifestWithABadBriefTemplate(t *testing.T) {
	tt := one(pass("S1.R1"))
	tt.Manifest = []byte("id: demo\nchallenge_version: 1.0.0\nbrief_template: freeform\nstages:\n  - id: S1\n")
	var code int
	var p results.Part
	_, stderr := capture(t, func() { code, p = runWith(t, tt, "S1") })
	if code != 2 || p.Status != results.Error || p.Challenge != "demo" || len(p.Stages) != 0 {
		t.Fatalf("exit %d part %+v", code, p)
	}
	if !strings.Contains(stderr, "brief_template") {
		t.Fatalf("stderr: %q", stderr)
	}
}
