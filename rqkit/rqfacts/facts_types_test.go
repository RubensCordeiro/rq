package rqfacts_test

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/rqfacts"
)

func TestCacheHitDecodesCachedAndFirstUncached(t *testing.T) {
	var got rqfacts.CacheHit
	runGolden(t, "cache_hit.json", "", "cache_hit", func(t *rqkit.T) {
		got = rqfacts.Probe[rqfacts.CacheHit](t, "cache_hit")
	})
	r := got.Rebuild
	if r.Cached != 7 || r.Total != 9 || r.FirstUncached != 6 || len(r.Steps) != 2 || r.Steps[1].N != 2 || r.Steps[1].Instruction != "COPY app /app" || r.Steps[1].Cached || !r.Steps[0].Cached {
		t.Fatalf("rebuild %+v", r)
	}
	if got.FirstBuild.Steps != 9 {
		t.Fatalf("first build %+v", got.FirstBuild)
	}
}

func TestScanDecodesTheSummaryAndTheFindings(t *testing.T) {
	var got rqfacts.Scan
	runGolden(t, "scan.json", "", "scan", func(t *rqkit.T) {
		got = rqfacts.Probe[rqfacts.Scan](t, "scan")
	})
	if got.Scanner.Name != "trivy" || got.Scanner.Version != "0.60.0" || got.DB.Digest != "sha256:abc" || got.DB.BuiltAt != "2026-12-01T00:00:00Z" {
		t.Fatalf("scanner %+v db %+v", got.Scanner, got.DB)
	}
	if s := got.Summary; s.Critical != 0 || s.High != 1 || s.FixableCritical != 0 || s.FixableHigh != 1 {
		t.Fatalf("summary %+v", s)
	}
	f := got.Findings[0]
	if f.ID != "CVE-2026-0001" || f.Severity != "high" || f.Package != "openssl" || f.Installed != "3.0.1" || f.Fixed != "3.0.2" {
		t.Fatalf("finding %+v", f)
	}
}

func TestSecretLeakScanDecodesFoundAndScanned(t *testing.T) {
	var got rqfacts.SecretLeakScan
	runGolden(t, "secret_leak_scan.json", "", "secret_leak_scan", func(t *rqkit.T) {
		got = rqfacts.Probe[rqfacts.SecretLeakScan](t, "secret_leak_scan")
	})
	if len(got.Found) != 1 || got.Found[0].Needle != 0 || got.Found[0].Where != "inspect:container:api:Config.Env" {
		t.Fatalf("found %+v", got.Found)
	}
	if !reflect.DeepEqual(got.Scanned, []string{"inspect", "history", "layers", "compose_config"}) {
		t.Fatalf("scanned %v", got.Scanned)
	}
}

func TestHistoryDecodesTheLayersOfAnImage(t *testing.T) {
	var got rqfacts.History
	runGolden(t, "history.json", "history", "", func(t *rqkit.T) {
		got = rqfacts.Collector[rqfacts.History](t, "history")
	})
	im := got.Images[0]
	if im.Name != "rq-try-hello" || im.TotalBytes != 12582912 || len(im.Layers) != 2 || im.Layers[0].CreatedBy != "COPY app /app" || im.Layers[0].SizeBytes != 4096 || im.Layers[0].Empty || !im.Layers[1].Empty {
		t.Fatalf("image %+v", im)
	}
}

func TestComposeConfigDecodesTheServicesAndKeepsTheRestAsRawJSON(t *testing.T) {
	var got rqfacts.ComposeConfig
	runGolden(t, "compose_config.json", "compose_config", "", func(t *rqkit.T) {
		got = rqfacts.Collector[rqfacts.ComposeConfig](t, "compose_config")
	})
	s := got.Services["hello"]
	if s.Image != "rq-try-hello" || s.Environment["PORT"] == nil || *s.Environment["PORT"] != "8080" || *s.Environment["DB_PASSWORD"] != "<redacted>" {
		t.Fatalf("service %+v", s)
	}
	if p := s.Ports[0]; p.Target != 8080 || p.Published != "18080" || p.Protocol != "tcp" || p.HostIP != "127.0.0.1" || p.Mode != "ingress" {
		t.Fatalf("ports %+v", s.Ports)
	}
	if v := s.Volumes[0]; v.Type != "volume" || v.Source != "data" || v.Target != "/data" {
		t.Fatalf("volumes %+v", s.Volumes)
	}
	if _, ok := s.Networks["default"]; !ok {
		t.Fatalf("networks %+v", s.Networks)
	}
	if compact(t, s.Rest["restart"]) != `"unless-stopped"` || compact(t, s.Rest["command"]) != `["serve"]` {
		t.Fatalf("service rest %v", s.Rest)
	}
	if compact(t, got.Rest["name"]) != `"rq-try-hello"` || got.Rest["networks"] == nil || got.Rest["volumes"] == nil {
		t.Fatalf("rest %v", got.Rest)
	}
}

func TestAFieldTheTypeDoesNotKnowIsIgnored(t *testing.T) {
	var got rqfacts.CacheHit
	facts := `{"schema":1,"run":{"stage":"S1","images":{}},"collectors":{},"probes":{"cache_hit":{"status":"ok","data":{"from_a_newer_rq":{"x":1},"rebuild":{"total":3,"cached":2,"first_uncached":2,"extra":true,"steps":[]}}}}}`
	code, _ := run(t, goldenManifest("", "cache_hit"), factsEnv(t, facts), func(t *rqkit.T) {
		got = rqfacts.Probe[rqfacts.CacheHit](t, "cache_hit")
	})
	if code != 0 || got.Rebuild.Total != 3 || got.Rebuild.Cached != 2 {
		t.Fatalf("exit %d, got %+v", code, got)
	}
}

func TestEachGoldenFileRoundTrips(t *testing.T) {
	cases := []struct {
		file, kind, id string
		into           func() any
	}{
		{"inspect.json", "collectors", "inspect", func() any { return new(rqfacts.Inspect) }},
		{"history.json", "collectors", "history", func() any { return new(rqfacts.History) }},
		{"compose_config.json", "collectors", "compose_config", func() any { return new(rqfacts.ComposeConfig) }},
		{"cache_hit.json", "probes", "cache_hit", func() any { return new(rqfacts.CacheHit) }},
		{"scan.json", "probes", "scan", func() any { return new(rqfacts.Scan) }},
		{"secret_leak_scan.json", "probes", "secret_leak_scan", func() any { return new(rqfacts.SecretLeakScan) }},
	}
	for _, c := range cases {
		t.Run(c.id, func(t *testing.T) {
			raw, err := os.ReadFile("testdata/" + c.file)
			if err != nil {
				t.Fatal(err)
			}
			var f rqfacts.File
			if err := json.Unmarshal(raw, &f); err != nil {
				t.Fatal(err)
			}
			entries := f.Collectors
			if c.kind == "probes" {
				entries = f.Probes
			}
			want := entries[c.id].Data
			d := c.into()
			if err := json.Unmarshal(want, d); err != nil {
				t.Fatal(err)
			}
			got, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			var a, b any
			if err := json.Unmarshal(want, &a); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(got, &b); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(a, b) {
				t.Fatalf("want %s\ngot  %s", want, got)
			}
		})
	}
}

func compact(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		t.Fatal(err)
	}
	return b.String()
}
