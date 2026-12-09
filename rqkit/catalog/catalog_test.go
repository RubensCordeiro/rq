package catalog_test

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit/catalog"
)

func TestCatalogSampleReadsAndWritesBackEqual(t *testing.T) {
	const path = "../testdata/catalog/catalog.json"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var c catalog.Catalog
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		t.Fatalf("%s: read into types: %v", path, err)
	}
	if c.Schema != 1 || len(c.Entries) != 1 || c.Entries[0].Slug != "fixture/hello-counter" || c.KitsBaseURL != "files/" {
		t.Errorf("%s: unexpected content %+v", path, c)
	}
	out, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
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

func TestFullShapeEntryWithBossAndToolsRoundTrips(t *testing.T) {
	const doc = `{"slug":"the-wire-boss","kind":"boss","challenge_version":"1.0.0","requires":["the-wire"],` +
		`"kits":{"python-fastapi":{"sha256":"3a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f6071829","size":51200,"unpacked_bytes":204800}},` +
		`"images":[{"role":"tester","ref":"127.0.0.1:5000/rq-the-wire-boss-tester@sha256:3333333333333333333333333333333333333333333333333333333333333333"}],` +
		`"tools":[{"name":"tofu","version":"1.13.11","platforms":{"linux_amd64":{"archive_sha256":"a1a6709a90d0e83a8ad8108df9a1aeec7e9d33127670e5a4ccbe244125a79e44","archive_size":35124664,"binary_sha256":"b1a6709a90d0e83a8ad8108df9a1aeec7e9d33127670e5a4ccbe244125a79e44"}},"provider_mirror":{"sha256":"c1a6709a90d0e83a8ad8108df9a1aeec7e9d33127670e5a4ccbe244125a79e44"}}]}`
	var e catalog.Entry
	if err := json.Unmarshal([]byte(doc), &e); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != doc {
		t.Errorf("round trip changed the entry\nwant: %s\ngot:  %s", doc, out)
	}
}
