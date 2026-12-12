package storescript_test

import (
	"encoding/base64"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit/storescript"
)

func generic(t *testing.T, b []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("not json: %v", err)
	}
	return v
}

func TestASeedWithTwoObjectsValidatesAndEncodesBack(t *testing.T) {
	raw := []byte(`{"schema":"rq.store-script/1","seed":[
		{"key":"exports/a.csv","content_type":"text/csv","text":"id\n1\n","cache_control":"max-age=60"},
		{"key":"img/b.png","content_type":"image/png","body_b64":"iVBORw=="}
	]}`)
	s, err := storescript.Decode(raw)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if errs := storescript.Validate(s); len(errs) != 0 {
		t.Fatalf("Validate: %v", errs)
	}
	out, err := storescript.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(generic(t, out), generic(t, raw)) {
		t.Fatalf("round trip differs:\n%s\n%s", out, raw)
	}
}

func TestTheBuilderMakesTheSameScriptAsTheJSON(t *testing.T) {
	s := storescript.Script{Seed: []storescript.Entry{
		storescript.Object("exports/a.csv").ContentType("text/csv").CacheControl("max-age=60").Text("id\n1\n"),
		storescript.Object("img/b.png").ContentType("image/png").BodyB64("iVBORw=="),
	}}
	got, err := storescript.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"schema":"rq.store-script/1","seed":[
		{"key":"exports/a.csv","content_type":"text/csv","text":"id\n1\n","cache_control":"max-age=60"},
		{"key":"img/b.png","content_type":"image/png","body_b64":"iVBORw=="}]}`
	if !reflect.DeepEqual(generic(t, got), generic(t, []byte(want))) {
		t.Fatalf("got %s", got)
	}
}

func TestAnEmptyScriptEncodesAnEmptySeed(t *testing.T) {
	out, err := storescript.Marshal(storescript.Script{})
	if err != nil || string(out) != `{"schema":"rq.store-script/1","seed":[]}` {
		t.Fatalf("%s %v", out, err)
	}
}

func TestDecode(t *testing.T) {
	for _, c := range []struct{ name, doc, want string }{
		{"unknown top field", `{"seed":[],"nope":1}`, "nope"},
		{"unknown object field", `{"seed":[{"key":"a","mode":"x"}]}`, "seed[0].mode"},
		{"bad json", `{"seed":`, "invalid JSON"},
		{"wrong type", `{"seed":[{"key":5}]}`, "seed[0].key"},
		{"trailing data", `{"seed":[]} {}`, "unexpected data"},
	} {
		t.Run(strings.ReplaceAll(c.name, " ", "_"), func(t *testing.T) {
			_, err := storescript.Decode([]byte(c.doc))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err %v, want %q", err, c.want)
			}
		})
	}
}

func text(key string) storescript.Entry { return storescript.Object(key).Text("x") }

func TestValidate(t *testing.T) {
	big := strings.Repeat("a", 600<<10)
	many := make([]storescript.Entry, 65)
	for i := range many {
		many[i] = text("k/" + strings.Repeat("a", i/10) + string(rune('a'+i%10)))
	}
	both := text("a")
	b64 := "eA=="
	both.Base64 = &b64
	for _, c := range []struct {
		name  string
		seed  []storescript.Entry
		path  string
		match string
	}{
		{"key with dotdot", []storescript.Entry{text("a/../b")}, "seed[0].key", ".."},
		{"key with space", []storescript.Entry{text("a b")}, "seed[0].key", "must match"},
		{"empty key", []storescript.Entry{text("")}, "seed[0].key", "must match"},
		{"key too long", []storescript.Entry{text(strings.Repeat("a", 201))}, "seed[0].key", "must match"},
		{"duplicate key", []storescript.Entry{text("a"), text("b"), text("a")}, "seed[2].key", "twice"},
		{"text and body_b64", []storescript.Entry{both}, "seed[0]", "at most one"},
		{"bad base64", []storescript.Entry{storescript.Object("a").BodyB64("!!")}, "seed[0].body_b64", "base64"},
		{"too many objects", many, "seed", "at most 64"},
		{"bodies over 1 MB", []storescript.Entry{
			storescript.Object("a").Text(big),
			storescript.Object("b").BodyB64(base64.StdEncoding.EncodeToString([]byte(big))),
		}, "seed", "1 MB"},
	} {
		t.Run(strings.ReplaceAll(c.name, " ", "_"), func(t *testing.T) {
			errs := storescript.Validate(storescript.Script{Seed: c.seed})
			for _, e := range errs {
				if e.Path == c.path && strings.Contains(e.Message, c.match) {
					return
				}
			}
			t.Fatalf("no error at %q matching %q in %v", c.path, c.match, errs)
		})
	}
	t.Run("wrong schema", func(t *testing.T) {
		errs := storescript.Validate(storescript.Script{Schema: "rq.store-script/2"})
		if len(errs) != 1 || errs[0].Path != "schema" {
			t.Fatalf("%v", errs)
		}
	})
	t.Run("a valid seed has no errors", func(t *testing.T) {
		if errs := storescript.Validate(storescript.Script{Seed: []storescript.Entry{text("a/b-c_d.txt"), text("z")}}); len(errs) != 0 {
			t.Fatalf("%v", errs)
		}
	})
}
