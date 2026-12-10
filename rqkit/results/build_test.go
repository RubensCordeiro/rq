package results_test

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/schemas"
)

var update = flag.Bool("update", false, "rewrite golden files")

func readPart(t *testing.T, path string) results.Part {
	t.Helper()
	p, err := results.ReadPart(path)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func twoParts(t *testing.T) []results.Part {
	t.Helper()
	return []results.Part{
		readPart(t, "testdata/two-stages/1"),
		readPart(t, "testdata/two-stages/2"),
	}
}

func extra(gate ...string) results.Extra {
	return results.Extra{
		PlayLanguage: "python-fastapi",
		ConfigHash:   strings.Repeat("0", 64),
		RepoTreeHash: strings.Repeat("1", 64),
		StartedAt:    "2026-12-09T10:00:00Z",
		Gate:         gate,
	}
}

func build(t *testing.T, parts []results.Part, gate ...string) results.File {
	t.Helper()
	f, err := results.Build(parts, extra(gate...))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestBuildOfTwoPassingPartsThatCoverTheGateGivesPass(t *testing.T) {
	f := build(t, twoParts(t), "S1", "S2")
	if f.Status != results.Pass {
		t.Errorf("status %q", f.Status)
	}
	if len(f.Stages) != 2 || f.Stages[0].ID != "S1" || f.Stages[1].ID != "S2" {
		t.Errorf("stages %+v", f.Stages)
	}
	if f.Meta.DurationMs != 1520 {
		t.Errorf("meta duration %d", f.Meta.DurationMs)
	}
	if f.Integrity != "ok" || f.Meta.Nonce != "nonce-0001" || f.Meta.StartedAt == "" {
		t.Errorf("integrity %q meta %+v", f.Integrity, f.Meta)
	}
}

func TestBuildOfOnePassingPartThatCoversPartOfTheGateGivesPartial(t *testing.T) {
	f := build(t, twoParts(t)[1:], "S1", "S2")
	if f.Status != results.Partial {
		t.Errorf("status %q", f.Status)
	}
}

func TestBuildOfAPartWithAFailedRequirementGivesFailEvenForASingleStage(t *testing.T) {
	p := readPart(t, "testdata/fail")
	f := build(t, []results.Part{p}, "S1", "S2")
	if f.Status != results.Fail {
		t.Errorf("status %q", f.Status)
	}
	r := f.Stages[0].Requirements[0]
	if r.Code != "counter_wrong_value" || r.Params["want"] != float64(1) || r.Message == "" || r.DurationMs != 40 {
		t.Errorf("requirement %+v", r)
	}
}

func TestBuildOfAnErrorPartStageOrRequirementGivesError(t *testing.T) {
	cases := map[string]func(*results.Part){
		"part":        func(p *results.Part) { p.Status = results.Error },
		"stage":       func(p *results.Part) { p.Stages[0].Status = results.Error },
		"requirement": func(p *results.Part) { p.Stages[0].Requirements[0].Status = results.Error },
	}
	for name, m := range cases {
		parts := twoParts(t)
		m(&parts[1])
		if f := build(t, parts, "S1", "S2"); f.Status != results.Error {
			t.Errorf("%s: status %q", name, f.Status)
		}
	}
}

func TestBuildOutputMatchesTheGoldenFileByteForByte(t *testing.T) {
	cases := map[string]struct {
		parts func(*testing.T) []results.Part
		gate  []string
	}{
		"pass.json":    {twoParts, []string{"S1", "S2"}},
		"partial.json": {func(t *testing.T) []results.Part { return twoParts(t)[1:] }, []string{"S1", "S2"}},
		"fail.json": {func(t *testing.T) []results.Part {
			return []results.Part{readPart(t, "testdata/fail")}
		}, []string{"S1"}},
	}
	for name, c := range cases {
		got, err := results.Marshal(build(t, c.parts(t), c.gate...))
		if err != nil {
			t.Fatal(err)
		}
		golden := filepath.Join("testdata", "golden", name)
		if *update {
			if err := os.WriteFile(golden, got, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(want, got) {
			t.Errorf("%s differs from the golden file; run with -update to rewrite it\n%s", name, got)
		}
		if err := schemas.Check(schemas.Results, got); err != nil {
			t.Errorf("%s does not match the schema: %v", name, err)
		}
	}
}

func TestBuildOutputDoesNotContainTitleTipOrDetail(t *testing.T) {
	p := readPart(t, "testdata/fail")
	out, err := results.Marshal(build(t, []results.Part{p}, "S1"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`"title"`, `"tip"`, `"detail"`, "The counter counts", "handler saves"} {
		if strings.Contains(string(out), s) {
			t.Errorf("output contains %s", s)
		}
	}
}

func TestBuildRefusesPartsThatDoNotBelongTogether(t *testing.T) {
	mutate := map[string]func(*results.Part){
		"nonce":             func(p *results.Part) { p.Meta.Nonce = "other" },
		"challenge":         func(p *results.Part) { p.Challenge = "other/challenge" },
		"challenge version": func(p *results.Part) { p.ChallengeVersion = "2.0.0" },
		"version":           func(p *results.Part) { p.Version = 2 },
		"duplicate stage":   func(p *results.Part) { p.Stages[0].ID = "S1" },
	}
	for name, m := range mutate {
		parts := twoParts(t)
		m(&parts[1])
		if _, err := results.Build(parts, extra("S1", "S2")); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	if _, err := results.Build(nil, extra("S1")); err == nil {
		t.Error("no parts: want an error")
	}
	if _, err := results.Build(twoParts(t), extra()); err == nil {
		t.Error("empty Gate: want an error")
	}
}

func TestWriteThenReadGivesTheSameFile(t *testing.T) {
	f := build(t, twoParts(t), "S1", "S2")
	path := filepath.Join(t.TempDir(), "results.json")
	if err := results.Write(path, f); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := results.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := results.Write(path, got); err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) || !bytes.HasSuffix(first, []byte("}\n")) {
		t.Errorf("bytes changed after a read and write")
	}
}

func TestWritePartThenReadPartKeepsTitleTipAndDetail(t *testing.T) {
	want := readPart(t, "testdata/fail")
	dir := t.TempDir()
	if err := results.WritePart(dir, want); err != nil {
		t.Fatal(err)
	}
	got, err := results.ReadPart(dir)
	if err != nil {
		t.Fatal(err)
	}
	r := got.Stages[0].Requirements[0]
	if got.Stages[0].Title != "The counter counts" || r.Title == "" || r.Tip == "" || len(r.Detail) != 2 {
		t.Errorf("part %+v", got)
	}
}

func TestBuildOfAPartialRunThatCoversTheWholeGateAndPassesGivesPartial(t *testing.T) {
	x := extra("S1", "S2")
	x.Partial = true
	f, err := results.Build(twoParts(t), x)
	if err != nil {
		t.Fatal(err)
	}
	if f.Status != results.Partial {
		t.Errorf("status %q", f.Status)
	}
}

func TestBuildOfAPartialRunWithAFailedRequirementGivesFail(t *testing.T) {
	x := extra("S1", "S2")
	x.Partial = true
	f, err := results.Build([]results.Part{readPart(t, "testdata/fail")}, x)
	if err != nil {
		t.Fatal(err)
	}
	if f.Status != results.Fail {
		t.Errorf("status %q", f.Status)
	}
}
