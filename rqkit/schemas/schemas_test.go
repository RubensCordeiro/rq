package schemas_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit/schemas"
)

func files(t *testing.T, pattern string) []string {
	t.Helper()
	m, err := filepath.Glob(pattern)
	if err != nil || len(m) == 0 {
		t.Fatalf("no files match %s", pattern)
	}
	return m
}

func check(t *testing.T, schema schemas.Name, path string) error {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := schemas.Check(schema, raw); err != nil {
		return &fileError{path, err}
	}
	return nil
}

type fileError struct {
	path string
	err  error
}

func (e *fileError) Error() string { return e.path + ": " + e.err.Error() }

func TestSchemaAcceptsEveryGoodSample(t *testing.T) {
	good := map[schemas.Name]string{
		schemas.Results:       "../testdata/results/*.json",
		schemas.Catalog:       "../testdata/catalog/catalog.json",
		schemas.QualityReport: "../testdata/quality/report.json",
	}
	for name, pattern := range good {
		for _, f := range files(t, pattern) {
			if err := check(t, name, f); err != nil {
				t.Errorf("schema disagrees with sample: %v", err)
			}
		}
	}
	for _, f := range files(t, "../testdata/catalog/signed/catalog.json") {
		if err := check(t, schemas.Catalog, f); err != nil {
			t.Errorf("schema disagrees with sample: %v", err)
		}
	}
	for _, f := range files(t, "../testdata/part/*.json") {
		if err := check(t, schemas.Results, f); err != nil {
			t.Errorf("schema disagrees with sample: %v", err)
		}
	}
}

func TestSchemaRefusesEveryBadSampleAndNamesFileAndPath(t *testing.T) {
	bad := []struct {
		schema  schemas.Name
		pattern string
	}{
		{schemas.Results, "../testdata/results/bad/*.json"},
		{schemas.Catalog, "../testdata/catalog/bad/*.json"},
		{schemas.QualityReport, "../testdata/quality/bad/*.json"},
	}
	for _, b := range bad {
		for _, f := range files(t, b.pattern) {
			err := check(t, b.schema, f)
			if err == nil {
				t.Errorf("%s: schema accepted a bad sample", f)
				continue
			}
			if !strings.Contains(err.Error(), filepath.Base(f)) || !strings.Contains(err.Error(), "/") {
				t.Errorf("message does not name file and path: %v", err)
			}
		}
	}
}

func TestUnknownTopStatusIsReportedAtStatusPath(t *testing.T) {
	err := check(t, schemas.Results, "../testdata/results/bad/unknown-top-status.json")
	if err == nil || !strings.Contains(err.Error(), "/status") {
		t.Fatalf("want an error at /status, got %v", err)
	}
}

func TestBrokenJSONIsRefused(t *testing.T) {
	if err := schemas.Check(schemas.Results, []byte("{")); err == nil {
		t.Fatal("want an error")
	}
}
