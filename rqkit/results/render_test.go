package results_test

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/rqkit/results"
)

func sampleCatalog() results.Catalog {
	return results.Catalog{
		Challenge: "fixture/hello-counter",
		Messages: map[string]results.CatalogEntry{
			"slow": {
				EN:     "{path} took {took} for {requests} requests",
				Tip:    "add an index",
				Params: map[string]string{"path": "id", "took": "ms", "requests": "int"},
			},
			"counter_wrong_value": {
				EN:     "counter is {got}, expected {want} at {path}",
				Params: map[string]string{"got": "int", "want": "int", "path": "id"},
			},
			"all_kinds": {
				EN:     "{a}|{b}|{c}|{d}|{e}|{f}",
				Params: map[string]string{"a": "int", "b": "num", "c": "ms", "d": "bytes", "e": "pct", "f": "id"},
			},
		},
		Titles: map[string]string{},
	}
}

func TestRenderFillsIntMsAndIDInEnglishText(t *testing.T) {
	got, err := results.Render(sampleCatalog(), "slow", map[string]any{
		"path": "/orders", "took": 1840, "requests": 12500,
	}, "en")
	if err != nil {
		t.Fatal(err)
	}
	if want := "/orders took 1,840 ms for 12,500 requests"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRenderFormatsEachKind(t *testing.T) {
	cases := []struct {
		name string
		in   map[string]any
		want string
	}{
		{"go values", map[string]any{"a": 1840, "b": 1840.5, "c": 1840, "d": 12 * 1024 * 1024, "e": 80, "f": "x/y"}, "1,840|1,840.5|1,840 ms|12 MB|80%|x/y"},
		{"json values", map[string]any{"a": float64(-1234567), "b": 0.25, "c": float64(5), "d": float64(512), "e": 12.5, "f": "id"}, "-1,234,567|0.25|5 ms|512 B|12.5%|id"},
		{"duration for ms", map[string]any{"a": 0, "b": 2, "c": 1840 * time.Millisecond, "d": 1536, "e": 0, "f": ""}, "0|2|1,840 ms|1.5 KB|0%|"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := results.Render(sampleCatalog(), "all_kinds", c.in, "en")
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestRenderRefusesBadParameters(t *testing.T) {
	good := func() map[string]any {
		return map[string]any{"got": 0, "want": 1, "path": "/counter"}
	}
	cases := []struct {
		name   string
		mutate func(map[string]any)
		code   string
		errHas string
	}{
		{"missing", func(p map[string]any) { delete(p, "want") }, "counter_wrong_value", "want"},
		{"extra", func(p map[string]any) { p["more"] = 1 }, "counter_wrong_value", "more"},
		{"wrong kind", func(p map[string]any) { p["got"] = "zero" }, "counter_wrong_value", "got"},
		{"fraction for int", func(p map[string]any) { p["got"] = 1.5 }, "counter_wrong_value", "got"},
		{"id too long", func(p map[string]any) { p["path"] = strings.Repeat("a", 65) }, "counter_wrong_value", "path"},
		{"unknown code", func(p map[string]any) {}, "nope", "nope"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := good()
			c.mutate(p)
			_, err := results.Render(sampleCatalog(), c.code, p, "en")
			if err == nil || !strings.Contains(err.Error(), c.errHas) {
				t.Errorf("want an error naming %q, got %v", c.errHas, err)
			}
		})
	}
	if _, err := results.Render(sampleCatalog(), "counter_wrong_value", good(), "pt-BR"); err == nil {
		t.Error("pt-BR is not built yet and must be refused")
	}
}

func TestRenderRefusesOutOfRangePercent(t *testing.T) {
	p := map[string]any{"a": 1, "b": 1, "c": 1, "d": 1, "e": 100.5, "f": "x"}
	if _, err := results.Render(sampleCatalog(), "all_kinds", p, "en"); err == nil {
		t.Error("101% must be refused")
	}
}

func TestEveryBuiltinRqCodeRendersWithSampleParameters(t *testing.T) {
	cases := []struct {
		code   string
		params map[string]any
		want   string
	}{
		{"rq.timeout", map[string]any{"limit": 1500}, "did not answer in 1,500 ms"},
		{"rq.http.refused", map[string]any{"service": "app"}, "connection to app refused"},
		{"rq.http.status", map[string]any{"method": "GET", "path": "/health", "got": 404, "want": 200}, "GET /health returned 404, expected 200"},
		{"rq.http.bad_json", map[string]any{"path": "/orders"}, "/orders did not return valid JSON"},
		{"rq.files.missing", map[string]any{"file": "REPORT.md"}, "REPORT.md does not exist"},
		{"rq.files.section_missing", map[string]any{"file": "REPORT.md", "section": "Notes"}, `REPORT.md has no section "Notes"`},
		{"rq.files.outside_repo", map[string]any{"file": "../secret"}, "../secret points outside the repo"},
		{"rq.files.not_a_file", map[string]any{"file": "REPORT.md"}, "REPORT.md is not a regular file"},
		{"rq.files.too_large", map[string]any{"file": "REPORT.md", "limit": 4 << 20}, "REPORT.md is larger than 4 MB"},
		{"rq.not_run.earlier_stage", nil, "not run: an earlier Stage failed"},
		{"rq.not_run.budget", nil, "not run: the time budget of the run was used up"},
		{"rq.not_run.machine", nil, "not run: this machine is too slow or busy for timing checks"},
		{"rq.not_run.integrity", nil, "not run: an integrity check failed"},
		{"rq.integrity.image_modified", map[string]any{"service": "app"}, "app is running an image that is not the pinned one"},
		{"rq.start.not_healthy", map[string]any{"service": "app"}, "app did not become healthy"},
		{"rq.start.oom", map[string]any{"service": "app"}, "app was killed: it ran out of memory"},
		{"rq.error.machine_too_slow", map[string]any{"req": "S1.R2"}, "this machine is too slow or busy for timing check S1.R2"},
		{"rq.error.tester_timeout", map[string]any{"req": "S1.R2"}, "the Tester itself ran out of time in S1.R2"},
		{"rq.error.tester_panic", map[string]any{"req": "S1.R2"}, "the Tester crashed in S1.R2"},
		{"rq.error.stage_killed", nil, "The Tester ran over its time and was stopped"},
		{"rq.error.channel_undeclared", map[string]any{"channel": "sql"}, "channel sql is not listed in the manifest"},
		{"rq.exec.unreachable", map[string]any{"machine": "box"}, "could not reach box over SSH on port 2222"},
		{"rq.error.exec_hostkey", map[string]any{"machine": "box"}, "the host key of box does not match known_hosts"},
		{"rq.error.exec_auth", map[string]any{"machine": "box"}, "box refused the Tester's SSH key"},
		{"rq.exec.file_missing", map[string]any{"path": "/work/out.txt"}, "could not read the file /work/out.txt"},
		{"rq.error.exec_as_refused", map[string]any{"machine": "box", "as": "root"}, "the Tester may not run commands as root on box"},
		{"rq.probe.player_failed", map[string]any{"probe": "cache_hit", "exit_code": 1}, "cache_hit failed: exit code 1"},
		{"rq.error.probe_failed", map[string]any{"probe": "inspect"}, "rq could not collect inspect"},
		{"rq.probe.skipped", map[string]any{"probe": "scan"}, "scan did not run because an earlier step failed"},
		{"rq.error.facts_changed", nil, "facts.json changed after rq wrote it"},

		{"rq.error.fake_unreachable", map[string]any{"fake": "mailer"}, "the Fake mailer did not answer on its admin side"},
		{"rq.error.fake_too_old", map[string]any{"fake": "mailer", "version": "1.0.0", "min_version": "1.2.0"}, "the Fake mailer is version 1.0.0, this Challenge needs 1.2.0 or newer"},
		{"rq.error.fake_script_invalid", map[string]any{"fake": "mailer"}, "the Fake mailer did not accept the script"},
		{"rq.error.fake_log_dropped", map[string]any{"fake": "mailer", "dropped": 3}, "the Fake mailer lost 3 log entries"},

		{"rq.net.refused", map[string]any{"addr": "127.0.0.1:8080"}, "connection to 127.0.0.1:8080 refused"},
		{"rq.net.reset", map[string]any{"addr": "127.0.0.1:8080"}, "127.0.0.1:8080 reset the connection"},
		{"rq.net.short_read", map[string]any{"got": 4, "want": 10}, "read 4 bytes, expected 10"},
		{"rq.net.closed_early", map[string]any{"got": 4, "want": 10}, "the connection closed after 4 bytes, expected 10"},
		{"rq.net.no_delimiter", map[string]any{"got": 7}, "read 7 bytes and did not find the end marker"},
		{"rq.net.tls_untrusted", map[string]any{}, "the server's certificate is not signed by an authority in the trust file"},
		{"rq.net.tls_name", map[string]any{"want": "app.test"}, "the server's certificate is not valid for app.test"},
		{"rq.net.tls_expired", map[string]any{}, "the server's certificate has expired or is not valid yet"},
		{"rq.net.tls_version", map[string]any{"got": "1.2", "want": "1.3 or newer"}, "the server's TLS version is 1.2, expected 1.3 or newer"},

		{"rq.exec.start_failed", map[string]any{"machine": "box", "exit_code": 7}, "the program on box stopped with exit code 7 before its port opened"},
		{"rq.exec.not_listening", map[string]any{"port": "8080", "limit": 5000}, "nothing listened on port 8080 within 5,000 ms"},
	}
	for _, c := range cases {
		got, err := results.Render(results.Catalog{}, c.code, c.params, "en")
		if err != nil {
			t.Errorf("%s: %v", c.code, err)
			continue
		}
		if got != c.want {
			t.Errorf("%s: got %q, want %q", c.code, got, c.want)
		}
	}
	if n := len(results.Builtin()); n != len(cases) {
		t.Errorf("%d built-in codes, %d covered by this test", n, len(cases))
	}
}

func TestCatalogReadsAndWritesThroughGoType(t *testing.T) {
	path := filepath.Join(t.TempDir(), "messages.en.json")
	want := sampleCatalog()
	if err := results.WriteCatalog(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := results.ReadCatalog(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round trip changed the catalog\nwant %+v\ngot  %+v", want, got)
	}
}

func TestCatalogWritesEmptyTitlesAsObject(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.json")
	if err := results.WriteCatalog(path, results.Catalog{Challenge: "c"}); err != nil {
		t.Fatal(err)
	}
	raw := readFile(t, path)
	if !strings.Contains(raw, `"messages": {}`) || !strings.Contains(raw, `"titles": {}`) {
		t.Errorf("empty maps must be written as {}:\n%s", raw)
	}
}

func TestBuiltinCodesKeepTheirParameterNamesAndKinds(t *testing.T) {
	golden := map[string]map[string]string{
		"rq.timeout":                  {"limit": "ms"},
		"rq.http.refused":             {"service": "id"},
		"rq.http.status":              {"method": "id", "path": "id", "got": "int", "want": "int"},
		"rq.http.bad_json":            {"path": "id"},
		"rq.files.missing":            {"file": "id"},
		"rq.files.section_missing":    {"file": "id", "section": "id"},
		"rq.files.outside_repo":       {"file": "id"},
		"rq.files.not_a_file":         {"file": "id"},
		"rq.files.too_large":          {"file": "id", "limit": "bytes"},
		"rq.not_run.earlier_stage":    {},
		"rq.not_run.budget":           {},
		"rq.not_run.machine":          {},
		"rq.not_run.integrity":        {},
		"rq.integrity.image_modified": {"service": "id"},
		"rq.start.not_healthy":        {"service": "id"},
		"rq.start.oom":                {"service": "id"},
		"rq.error.machine_too_slow":   {"req": "id"},
		"rq.error.tester_timeout":     {"req": "id"},
		"rq.error.tester_panic":       {"req": "id"},
		"rq.error.stage_killed":       {},
		"rq.error.channel_undeclared": {"channel": "id"},
		"rq.exec.unreachable":         {"machine": "id"},
		"rq.error.exec_hostkey":       {"machine": "id"},
		"rq.error.exec_auth":          {"machine": "id"},
		"rq.exec.file_missing":        {"path": "id"},
		"rq.error.exec_as_refused":    {"machine": "id", "as": "id"},
		"rq.error.facts_changed":      {},
		"rq.probe.skipped":            {"probe": "id"},
		"rq.error.probe_failed":       {"probe": "id"},
		"rq.probe.player_failed":      {"probe": "id", "exit_code": "int"},

		"rq.net.refused":      {"addr": "id"},
		"rq.net.reset":        {"addr": "id"},
		"rq.net.short_read":   {"got": "int", "want": "int"},
		"rq.net.closed_early": {"got": "int", "want": "int"},
		"rq.net.no_delimiter": {"got": "int"},

		"rq.net.tls_untrusted": {},
		"rq.net.tls_name":      {"want": "id"},
		"rq.net.tls_expired":   {},
		"rq.net.tls_version":   {"got": "id", "want": "id"},

		"rq.exec.start_failed":  {"machine": "id", "exit_code": "int"},
		"rq.exec.not_listening": {"port": "id", "limit": "ms"},

		"rq.error.fake_unreachable":    {"fake": "id"},
		"rq.error.fake_too_old":        {"fake": "id", "version": "id", "min_version": "id"},
		"rq.error.fake_script_invalid": {"fake": "id"},
		"rq.error.fake_log_dropped":    {"fake": "id", "dropped": "int"},
	}
	built := results.Builtin()
	if len(built) != len(golden) {
		t.Fatalf("%d built-in codes, golden list has %d: update the golden list and bump the version note", len(built), len(golden))
	}
	for _, b := range built {
		e, ok := results.BuiltinEntry(b.Code)
		want, listed := golden[b.Code]
		if !ok || !listed || !reflect.DeepEqual(e.Params, want) {
			t.Errorf("%s: parameters are %v, golden list says %v: a changed parameter is a new code, bump the version note", b.Code, e.Params, want)
		}
	}
}
