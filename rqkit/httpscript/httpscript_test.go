package httpscript_test

import (
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit/httpscript"
)

func readSample(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func generic(t *testing.T, b []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("not json: %v", err)
	}
	return v
}

func TestTheSpecExampleDecodesValidatesAndEncodesBackToTheSameValue(t *testing.T) {
	raw := readSample(t, "spec-example.json")
	s, err := httpscript.Decode(raw)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if errs := httpscript.Validate(s); len(errs) != 0 {
		t.Fatalf("Validate: %v", errs)
	}
	out, err := httpscript.Marshal(s)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if !reflect.DeepEqual(generic(t, out), generic(t, raw)) {
		t.Fatalf("round trip differs:\n%s\n%s", out, raw)
	}
}

func TestTheBuilderMakesTheSameScriptAsTheSpecJSON(t *testing.T) {
	s := httpscript.Script{
		Profile: "healthy",
		Profiles: map[string]httpscript.Profile{
			"healthy": {Routes: []httpscript.Route{
				httpscript.Post("/rates").ID("rate").
					Respond(httpscript.Status(200).JSON(`{"price_cents": 1250}`)),
				httpscript.Post("/hooks/orders").ID("hook").
					VerifyHMAC("X-Signature", "RQ_HOOK_SECRET", "sha256=", "body").
					Respond(httpscript.Status(500).Times(2), httpscript.Status(200).JSON(`{"ok": true}`)),
			}},
			"slow": {Routes: []httpscript.Route{
				httpscript.Post("/rates").ID("rate").
					Respond(httpscript.Status(200).JSON(`{"price_cents": 1250}`).Delay(4000)),
			}},
		},
		Default: httpscript.Status(404).Ptr(),
	}
	out, err := httpscript.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(generic(t, out), generic(t, readSample(t, "spec-example.json"))) {
		t.Fatalf("builder output differs from the spec example:\n%s", out)
	}
}

func TestTheBuilderWritesGuardsAndEveryBodyKind(t *testing.T) {
	r := httpscript.Get("/q/*").ID("q").ETag("v1").BodyParse("ndjson").
		When(httpscript.JSON("zone", "B"), httpscript.Query("a", "1"), httpscript.Header("X-K", "v")).
		Respond(
			httpscript.Status(200).Header("X-A", "b").Text("hi"),
			httpscript.Status(200).BodyB64("aGk="),
			httpscript.Status(200).Hang(),
			httpscript.Status(200).Reset(),
			httpscript.Status(200).SlowBody(100),
		)
	s := httpscript.Script{Profile: "p", Profiles: map[string]httpscript.Profile{"p": {Routes: []httpscript.Route{r}}}}
	out, err := httpscript.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"schema":"rq.http-script/1","profile":"p","profiles":{"p":{"routes":[{"id":"q","method":"GET","path":"/q/*",
	"when":{"query":{"a":"1"},"headers":{"X-K":"v"},"json":{"zone":"B"}},"etag":"v1","body_parse":"ndjson",
	"respond":[{"status":200,"headers":{"X-A":"b"},"text":"hi"},{"status":200,"body_b64":"aGk="},
	{"status":200,"behavior":"hang"},{"status":200,"behavior":"reset"},{"status":200,"behavior":"slow_body","bytes_per_s":100}]}]}}}`
	if !reflect.DeepEqual(generic(t, out), generic(t, []byte(want))) {
		t.Fatalf("got %s", out)
	}
	if errs := httpscript.Validate(s); len(errs) != 0 {
		t.Fatalf("Validate: %v", errs)
	}
}

func TestAnUnknownFieldIsAnErrorWithItsPath(t *testing.T) {
	raw := `{"profiles":{"healthy":{"routes":[{"path":"/a","respnd":[]}]}}}`
	_, err := httpscript.Decode([]byte(raw))
	var de *httpscript.DecodeError
	if !errors.As(err, &de) {
		t.Fatalf("want DecodeError, got %v", err)
	}
	if de.Path != "profiles.healthy.routes[0].respnd" {
		t.Fatalf("path = %q", de.Path)
	}
}

func TestBadJSONIsAnErrorWithTheByteOffset(t *testing.T) {
	_, err := httpscript.Decode([]byte(`{"profiles": }`))
	var de *httpscript.DecodeError
	if !errors.As(err, &de) {
		t.Fatalf("want DecodeError, got %v", err)
	}
	if de.Offset != 14 {
		t.Fatalf("offset = %d", de.Offset)
	}
}

var badSamples = []struct {
	name, file, path string
}{
	{"profile not found", "profile-not-found.json", "profile"},
	{"schema differs", "schema-differs.json", "schema"},
	{"duplicate route id", "duplicate-route-id.json", "profiles.p.routes[1].id"},
	{"path without slash", "path-without-slash.json", "profiles.p.routes[0].path"},
	{"star in the middle", "star-in-the-middle.json", "profiles.p.routes[0].path"},
	{"empty name segment", "empty-name-segment.json", "profiles.p.routes[0].path"},
	{"status too low", "status-too-low.json", "profiles.p.routes[0].respond[0].status"},
	{"status too high", "status-too-high.json", "profiles.p.routes[0].respond[0].status"},
	{"times below one", "times-below-one.json", "profiles.p.routes[0].respond[0].times"},
	{"json and text", "json-and-text.json", "profiles.p.routes[0].respond[0]"},
	{"slow body without rate", "slow-body-without-rate.json", "profiles.p.routes[0].respond[0].bytes_per_s"},
	{"delay too long", "delay-too-long.json", "profiles.p.routes[0].respond[0].delay_ms"},
	{"verify without header", "verify-without-header.json", "profiles.p.routes[0].verify.hmac_sha256.header"},
	{"verify without secret env", "verify-without-secret-env.json", "profiles.p.routes[0].verify.hmac_sha256.secret_env"},
	{"default without status", "default-without-status.json", "default.status"},
	{"too many routes", "too-many-routes.json", "profiles.p.routes"},
	{"too many profiles", "too-many-profiles.json", "profiles"},
	{"unknown field", "unknown-field.json", "profiles.p.routes[0].respnd"},
	{"bad json", "bad-json.json", ""},
}

func problems(raw []byte) []httpscript.Error {
	s, err := httpscript.Decode(raw)
	if err != nil {
		var de *httpscript.DecodeError
		if errors.As(err, &de) {
			return []httpscript.Error{{Path: de.Path, Message: de.Message}}
		}
		return []httpscript.Error{{Message: err.Error()}}
	}
	return httpscript.Validate(s)
}

func TestValidate(t *testing.T) {
	for _, c := range badSamples {
		t.Run(strings.ReplaceAll(c.name, " ", "_"), func(t *testing.T) {
			errs := problems(readSample(t, filepath.Join("bad", c.file)))
			if len(errs) == 0 {
				t.Fatalf("%s was accepted", c.file)
			}
			for _, e := range errs {
				if e.Path == c.path {
					return
				}
			}
			t.Fatalf("%s: no error at %q, got %v", c.file, c.path, errs)
		})
	}
}

func TestEveryFileInBadIsInTheTable(t *testing.T) {
	files, err := os.ReadDir(filepath.Join("testdata", "bad"))
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, c := range badSamples {
		known[c.file] = true
	}
	for _, f := range files {
		if !known[f.Name()] {
			t.Errorf("%s is in testdata/bad but has no row in badSamples", f.Name())
		}
	}
	if len(files) != len(badSamples) {
		t.Errorf("%d files, %d rows", len(files), len(badSamples))
	}
}

func TestAScriptOverOneMegabyteIsReported(t *testing.T) {
	big := strings.Repeat("x", httpscript.MaxScriptBytes)
	s := httpscript.Script{Profiles: map[string]httpscript.Profile{"p": {Routes: []httpscript.Route{
		httpscript.Get("/a").Respond(httpscript.Status(200).Text(big)),
	}}}}
	errs := httpscript.Validate(s)
	if len(errs) != 1 || errs[0].Path != "" {
		t.Fatalf("got %v", errs)
	}
	raw, err := httpscript.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if errs := problems(raw); len(errs) == 0 {
		t.Fatal("decoded script over 1 MB was accepted")
	}
}

func TestAScriptWithNoSchemaGetsTheDefault(t *testing.T) {
	s, err := httpscript.Decode([]byte(`{"profiles":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.Schema != "rq.http-script/1" {
		t.Fatalf("schema = %q", s.Schema)
	}
}

func TestThePackageImportsOnlyTheStandardLibrary(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range parsed.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if strings.Contains(strings.SplitN(path, "/", 2)[0], ".") {
				t.Errorf("%s imports %s", f, path)
			}
		}
	}
}
