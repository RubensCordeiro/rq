package results_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit/results"
)

func roundTrip[T any](t *testing.T, path string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v T
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("%s: read into types: %v", path, err)
	}
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("%s: write: %v", path, err)
	}
	var want, got any
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(want, got) {
		t.Errorf("%s: written JSON differs from the sample\nwant: %v\ngot:  %v", path, want, got)
	}
}

func TestEveryResultsSampleReadsAndWritesBackEqual(t *testing.T) {
	files, _ := filepath.Glob("../testdata/results/*.json")
	if len(files) != 7 {
		t.Fatalf("want 7 results samples, found %d", len(files))
	}
	for _, f := range files {
		roundTrip[results.File](t, f)
	}
}

func TestPassSampleHasTheFullShape(t *testing.T) {
	raw, err := os.ReadFile("../testdata/results/pass.json")
	if err != nil {
		t.Fatal(err)
	}
	var f results.File
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if f.Status != results.Pass || f.Integrity != "ok" {
		t.Errorf("status %q integrity %q", f.Status, f.Integrity)
	}
}

func TestModifiedAndSyntheticR0SamplesAreValidFailures(t *testing.T) {
	cases := map[string]string{"modified.json": "modified", "synthetic-r0.json": "ok"}
	for name, integrity := range cases {
		f, err := results.Read("../testdata/results/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if f.Status != results.Fail || f.Integrity != integrity {
			t.Errorf("%s: status %q integrity %q", name, f.Status, f.Integrity)
		}
		if errs := results.Validate(f, sampleCatalog()); len(errs) != 0 {
			t.Errorf("%s: %v", name, errs)
		}
	}
}

func TestEveryPartSampleReadsAndWritesBackEqual(t *testing.T) {
	files, _ := filepath.Glob("../testdata/part/*.json")
	if len(files) != 2 {
		t.Fatalf("want 2 part samples, found %d", len(files))
	}
	for _, f := range files {
		roundTrip[results.Part](t, f)
	}
}

func TestFailPartSampleKeepsTipAndDetail(t *testing.T) {
	raw, err := os.ReadFile("../testdata/part/fail.json")
	if err != nil {
		t.Fatal(err)
	}
	var p results.Part
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	r := p.Stages[0].Requirements[0]
	if r.Tip == "" || len(r.Detail) != 2 {
		t.Errorf("tip %q detail %v", r.Tip, r.Detail)
	}
}
