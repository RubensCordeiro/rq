package rqkit_test

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

const hiddenManifest = "id: demo\nchallenge_version: 1.0.0\nkind: challenge\nchannels: []\n" +
	"stages:\n  - id: S1\nanti_cheat: [AC1, AC2]\nextensions:\n  - {id: X1}\n"

func hiddenTester(ran *[]string) rqkit.Tester {
	stage := func(id, req string) rqkit.Stage {
		return rqkit.Stage{ID: id, Title: "stage " + id, Requirements: []rqkit.Requirement{{ID: req, Title: "title " + req, Check: func(*rqkit.T) { *ran = append(*ran, req) }}}}
	}
	return rqkit.Tester{
		Manifest:   []byte(hiddenManifest),
		Stages:     []rqkit.Stage{stage("S1", "S1.R1")},
		AntiCheat:  []rqkit.Stage{stage("AC1", "AC1"), stage("AC2", "AC2")},
		Extensions: []rqkit.Stage{stage("X1", "X1.R1")},
	}
}

func ids(stages []results.PartStage) string {
	var got []string
	for _, s := range stages {
		got = append(got, s.ID)
	}
	return strings.Join(got, ",")
}

func TestRQStagesACRunsEveryAntiCheatStageAndNothingElse(t *testing.T) {
	var ran []string
	code, p := runWith(t, hiddenTester(&ran), "AC")
	if code != 0 || strings.Join(ran, ",") != "AC1,AC2" {
		t.Fatalf("exit %d ran %v", code, ran)
	}
	if ids(p.AntiCheat) != "AC1,AC2" || len(p.Stages) != 0 || len(p.Extensions) != 0 {
		t.Fatalf("anti_cheat %q stages %q extensions %q", ids(p.AntiCheat), ids(p.Stages), ids(p.Extensions))
	}
}

func TestRQStagesX1RunsThatExtensionOnlyAndExitsOneWhenItFails(t *testing.T) {
	var ran []string
	tt := hiddenTester(&ran)
	tt.Extensions[0].Requirements = []rqkit.Requirement{failing("X1.R1")}
	code, p := runWith(t, tt, "X1")
	if code != 1 || p.Status != results.Fail || len(ran) != 0 {
		t.Fatalf("exit %d status %q ran %v", code, p.Status, ran)
	}
	if ids(p.Extensions) != "X1" || p.Extensions[0].Requirements[0].Status != results.Fail || len(p.Stages) != 0 || len(p.AntiCheat) != 0 {
		t.Fatalf("part %+v", p)
	}
}

func TestAMismatchBetweenAntiCheatOrExtensionCodeAndManifestEndsAsError(t *testing.T) {
	var ran []string
	cases := map[string]struct {
		change func(*rqkit.Tester)
		names  string
	}{
		"anti-cheat only in the code":     {func(tt *rqkit.Tester) { tt.AntiCheat = append(tt.AntiCheat, rqkit.Stage{ID: "AC3"}) }, "AC3"},
		"anti-cheat only in the manifest": {func(tt *rqkit.Tester) { tt.AntiCheat = tt.AntiCheat[:1] }, "AC2"},
		"Extension only in the code":      {func(tt *rqkit.Tester) { tt.Extensions = append(tt.Extensions, rqkit.Stage{ID: "X2"}) }, "X2"},
		"Extension only in the manifest":  {func(tt *rqkit.Tester) { tt.Extensions = nil }, "X1"},
		"bad anti-cheat Requirement id": {func(tt *rqkit.Tester) {
			tt.AntiCheat[0].Requirements = []rqkit.Requirement{pass("AC1.R1")}
		}, "AC1.R1"},
		"bad Extension Requirement id": {func(tt *rqkit.Tester) { tt.Extensions[0].Requirements = []rqkit.Requirement{pass("X1")} }, `"X1"`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			ran = nil
			tt := hiddenTester(&ran)
			c.change(&tt)
			var code int
			var p results.Part
			_, stderr := capture(t, func() { code, p = runWith(t, tt, "S1") })
			if code != 2 || p.Status != results.Error || len(ran) != 0 {
				t.Fatalf("exit %d status %q ran %v", code, p.Status, ran)
			}
			if !strings.Contains(stderr, "rq.error.tester_panic") || !strings.Contains(stderr, c.names) {
				t.Fatalf("stderr: %q", stderr)
			}
		})
	}
}

func TestAFailedAntiCheatLeavesOnlyTheCodesTextForTheTerminal(t *testing.T) {
	var ran []string
	tt := hiddenTester(&ran)
	tt.Messages = []rqkit.Message{msgTooSmall}
	tt.AntiCheat[0].Requirements = []rqkit.Requirement{{ID: "AC1", Title: "title AC1", Check: func(t *rqkit.T) {
		t.Detail("how we caught it")
		t.Fail(msgTooSmall, rqkit.P{"got": 3, "want": 10})
	}}}
	code, p := runWith(t, tt, "AC")
	if code != 1 || p.Status != results.Fail {
		t.Fatalf("exit %d status %q", code, p.Status)
	}
	r := p.AntiCheat[0].Requirements[0]
	if r.Code != "value_too_small" || r.Message != "got 3, expected at least 10" || r.Tip != "" || r.Detail != nil {
		t.Fatalf("requirement %+v", r)
	}
}

func TestDescribeListsAntiCheatAndExtensionStages(t *testing.T) {
	var ran []string
	code, out := runCmd(t, hiddenTester(&ran), "describe")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	type list []struct {
		ID           string
		Requirements []struct{ ID string }
	}
	var d struct {
		Stages     list
		AntiCheat  list `json:"anti_cheat"`
		Extensions list
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%v: %q", err, out)
	}
	flat := func(l list) string {
		var got []string
		for _, s := range l {
			got = append(got, s.ID)
			for _, r := range s.Requirements {
				got = append(got, r.ID)
			}
		}
		return strings.Join(got, ",")
	}
	if flat(d.Stages) != "S1,S1.R1" || flat(d.AntiCheat) != "AC1,AC1,AC2,AC2" || flat(d.Extensions) != "X1,X1.R1" {
		t.Fatalf("stages %q anti_cheat %q extensions %q", flat(d.Stages), flat(d.AntiCheat), flat(d.Extensions))
	}
}

func TestCatalogShowsExtensionTitlesButNoAntiCheatTitles(t *testing.T) {
	var ran []string
	code, out := runCmd(t, hiddenTester(&ran), "catalog")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	var c results.Catalog
	if err := json.Unmarshal([]byte(out), &c); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"S1": "stage S1", "S1.R1": "title S1.R1", "X1": "stage X1", "X1.R1": "title X1.R1"}
	if !maps.Equal(c.Titles, want) {
		t.Fatalf("titles: %v", c.Titles)
	}
}

func TestPartFileHoldsNoAntiCheatTitles(t *testing.T) {
	var ran []string
	_, p := runWith(t, hiddenTester(&ran), "AC")
	for _, s := range p.AntiCheat {
		if s.Title != "" || s.Requirements[0].Title != "" {
			t.Errorf("%s: stage title %q, requirement title %q", s.ID, s.Title, s.Requirements[0].Title)
		}
	}
}
