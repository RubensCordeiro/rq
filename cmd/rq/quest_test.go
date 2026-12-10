package main

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/rqkit/catalog"
	"github.com/klauspost/compress/zstd"
)

func buildKit(t *testing.T, files map[string]string) ([]byte, catalog.Kit) {
	t.Helper()
	var raw bytes.Buffer
	zw, err := zstd.NewWriter(&raw)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(zw)
	var unpacked int64
	for _, name := range []string{"challenge/SPEC.md", "challenge/starter/app.py", "quest.yml", "versions.yml"} {
		body, ok := files[name]
		if !ok {
			continue
		}
		_ = tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body)), Format: tar.FormatPAX})
		_, _ = tw.Write([]byte(body))
		unpacked += int64(len(body))
	}
	_ = tw.Close()
	_ = zw.Close()
	sum := sha256.Sum256(raw.Bytes())
	return raw.Bytes(), catalog.Kit{SHA256: hex.EncodeToString(sum[:]), Size: int64(raw.Len()), UnpackedBytes: unpacked}
}

type questSite struct {
	*httptest.Server
	cat     catalog.Catalog
	archive []byte
	kitHits atomic.Int32
}

func newQuestSite(t *testing.T) *questSite {
	t.Helper()
	files := map[string]string{
		"quest.yml":                "id: fixture/hello-counter\n",
		"versions.yml":             "images: {}\n",
		"challenge/SPEC.md":        "spec\n",
		"challenge/starter/app.py": "print(1)\n",
	}
	archive, kit := buildKit(t, files)
	s := &questSite{archive: archive, cat: catalog.Catalog{
		Schema: 1, Sequence: 3, RQMinVersion: "0.1.0", KitsBaseURL: "files/",
		Entries: []catalog.Entry{
			{Slug: "fixture/hello-counter", Kind: "quest", ChallengeVersion: "1.0.0", Kits: map[string]catalog.Kit{"python-fastapi": kit}},
			{Slug: "mini/quest", Kind: "quest", ChallengeVersion: "2.0.0", Kits: map[string]catalog.Kit{"python-fastapi": kit}},
		},
	}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /kits/catalog.json", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(s.cat)
	})
	mux.HandleFunc("GET /kits/files/", func(w http.ResponseWriter, r *http.Request) {
		s.kitHits.Add(1)
		_, _ = w.Write(s.archive)
	})
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func questHarness(t *testing.T, s *questSite) (*harness, string) {
	t.Helper()
	h := newHarness(t)
	h.env.Engine = goodEngine()
	h.env.Git = func(context.Context, string, ...string) error { return nil }
	h.vars["RQ_SERVER"] = s.URL
	repo := filepath.Join(h.env.Cwd, "practice")
	if code := h.run("init", repo); code != 0 {
		t.Fatalf("init: exit %d\n%s%s", code, h.stdout.String(), h.stderr.String())
	}
	h.env.Cwd = repo
	return h, repo
}

func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || strings.HasSuffix(p, filepath.Join(".rq", "lock")) {
			return nil
		}
		b, _ := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		out[rel] = string(b)
		return nil
	})
	return out
}

func TestQuestStartWithTheIdAndWithTheFolderNameGiveTheSameResult(t *testing.T) {
	s := newQuestSite(t)
	var trees []map[string]string
	var outs []string
	for _, name := range []string{"fixture/hello-counter", "fixture-hello-counter"} {
		h, repo := questHarness(t, s)
		if code := h.run("quest", "start", name); code != 0 {
			t.Fatalf("%s: exit %d\n%s%s", name, code, h.stdout.String(), h.stderr.String())
		}
		trees = append(trees, tree(t, repo))
		outs = append(outs, strings.ReplaceAll(h.stdout.String(), repo, "REPO"))
	}
	if len(trees[0]) == 0 || len(trees[0]) != len(trees[1]) {
		t.Fatalf("trees differ: %v vs %v", trees[0], trees[1])
	}
	for p, c := range trees[0] {
		if trees[1][p] != c {
			t.Errorf("%s differs", p)
		}
	}
	if outs[0] != outs[1] {
		t.Errorf("output differs:\n%s\n%s", outs[0], outs[1])
	}
	for _, p := range []string{"quests/fixture-hello-counter/quest.yml", "quests/fixture-hello-counter/challenge/SPEC.md"} {
		if _, ok := trees[0][p]; !ok {
			t.Errorf("missing %s", p)
		}
	}
}

func TestQuestStartPrintsTheFilesAndTheNextStep(t *testing.T) {
	s := newQuestSite(t)
	h, _ := questHarness(t, s)
	if code := h.run("quest", "start", "fixture/hello-counter"); code != 0 {
		t.Fatalf("exit %d\n%s", code, h.stderr.String())
	}
	out := h.stdout.String()
	for _, want := range []string{"quests/fixture-hello-counter/challenge/SPEC.md", "quests/fixture-hello-counter/challenge/starter/app.py", "rq start", "rq test"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestQuestStartWritesStateAndManifestAndWorksWithoutLogin(t *testing.T) {
	s := newQuestSite(t)
	h, repo := questHarness(t, s)
	if code := h.run("quest", "start", "fixture/hello-counter", "--json"); code != 0 {
		t.Fatalf("exit %d\n%s", code, h.stderr.String())
	}
	out := h.json()
	if out["quest"] != "fixture/hello-counter" || out["kit_sha256"] != s.cat.Entries[0].Kits["python-fastapi"].SHA256 {
		t.Errorf("json: %v", out)
	}
	if w, _ := out["written"].([]any); len(w) != 4 {
		t.Errorf("written: %v", out["written"])
	}
	var state struct {
		ActiveQuest string `json:"active_quest"`
	}
	if err := json.Unmarshal([]byte(read(t, filepath.Join(repo, ".rq", "state.json"))), &state); err != nil || state.ActiveQuest != "fixture/hello-counter" {
		t.Errorf("state: %v %+v", err, state)
	}
	man := read(t, filepath.Join(repo, ".rq", "manifest.json"))
	if !strings.Contains(man, "quests/fixture-hello-counter/challenge/SPEC.md") || strings.Contains(man, "starter/app.py") {
		t.Errorf("manifest:\n%s", man)
	}
}

func TestAKitWhoseBytesDifferFromTheCatalogExitsTwoAndChangesNothing(t *testing.T) {
	s := newQuestSite(t)
	s.archive = append(append([]byte{}, s.archive...), 0)
	h, repo := questHarness(t, s)
	before := tree(t, repo)
	if code := h.run("quest", "start", "fixture/hello-counter"); code != 2 {
		t.Fatalf("exit %d\n%s", code, h.stderr.String())
	}
	if !strings.Contains(h.stderr.String(), "mismatch") {
		t.Errorf("stderr: %s", h.stderr.String())
	}
	after := tree(t, repo)
	if len(after) != len(before) {
		t.Errorf("repo changed:\n%v\n%v", before, after)
	}
	if _, err := os.Stat(filepath.Join(repo, "quests", "fixture-hello-counter")); err == nil {
		t.Error("quest folder exists")
	}
}

func TestASecondQuestStartExitsOneWithAlreadyStarted(t *testing.T) {
	s := newQuestSite(t)
	h, _ := questHarness(t, s)
	if code := h.run("quest", "start", "fixture/hello-counter"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	hits := s.kitHits.Load()
	if code := h.run("quest", "start", "fixture-hello-counter"); code != 1 {
		t.Fatalf("exit %d\n%s", code, h.stderr.String())
	}
	if !strings.Contains(h.stderr.String(), "already started, use rq update") {
		t.Errorf("stderr: %s", h.stderr.String())
	}
	if s.kitHits.Load() != hits {
		t.Error("second start downloaded again")
	}
}

func TestACatalogKitsBaseURLOnAnotherHostIsRefused(t *testing.T) {
	s := newQuestSite(t)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(s.archive) }))
	defer other.Close()
	s.cat.KitsBaseURL = other.URL + "/files/"
	h, repo := questHarness(t, s)
	if code := h.run("quest", "start", "fixture/hello-counter"); code != 2 {
		t.Fatalf("exit %d\n%s", code, h.stderr.String())
	}
	if _, err := os.Stat(filepath.Join(repo, "quests", "fixture-hello-counter")); err == nil {
		t.Error("quest folder exists")
	}
}

func TestAnUnknownQuestExitsOneAndListsTheQuestsTheCatalogHas(t *testing.T) {
	s := newQuestSite(t)
	h, _ := questHarness(t, s)
	if code := h.run("quest", "start", "nope/nothing"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	for _, want := range []string{"fixture/hello-counter", "mini/quest"} {
		if !strings.Contains(h.stderr.String(), want) {
			t.Errorf("stderr lacks %q: %s", want, h.stderr.String())
		}
	}
}

func TestACatalogThisRqCannotReadIsRefused(t *testing.T) {
	cases := map[string]func(*catalog.Catalog){
		"schema 2":            func(c *catalog.Catalog) { c.Schema = 2 },
		"a newer rq required": func(c *catalog.Catalog) { c.RQMinVersion = "9.0.0" },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			s := newQuestSite(t)
			edit(&s.cat)
			h, _ := questHarness(t, s)
			h.env.Build.Version = "1.2.3"
			if code := h.run("quest", "start", "fixture/hello-counter"); code != 2 {
				t.Fatalf("exit %d\n%s", code, h.stderr.String())
			}
		})
	}
}

func TestCatalogURLFromTheConfigFileIsUsed(t *testing.T) {
	s := newQuestSite(t)
	h, _ := questHarness(t, s)
	h.vars["RQ_SERVER"] = "http://127.0.0.1:1"
	h.writeConfig(`{"catalog_url": "` + s.URL + `/kits/catalog.json"}`)
	if code := h.run("quest", "start", "fixture/hello-counter"); code != 0 {
		t.Fatalf("exit %d\n%s", code, h.stderr.String())
	}
}

func TestQuestStartOutsideAPracticeRepoExitsOne(t *testing.T) {
	s := newQuestSite(t)
	h := newHarness(t)
	h.vars["RQ_SERVER"] = s.URL
	if code := h.run("quest", "start", "fixture/hello-counter"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(h.stderr.String(), "rq init") {
		t.Errorf("stderr: %s", h.stderr.String())
	}
}

func TestQuestStartTakesTheRepoLock(t *testing.T) {
	s := newQuestSite(t)
	h, repo := questHarness(t, s)
	release, err := practice.Repo{Dir: repo}.Lock(99)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if code := h.run("quest", "start", "fixture/hello-counter"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(h.stderr.String(), "another rq command is running") {
		t.Errorf("stderr: %s", h.stderr.String())
	}
}

func TestQuestWithoutStartIsAPlayerError(t *testing.T) {
	s := newQuestSite(t)
	h, _ := questHarness(t, s)
	if code := h.run("quest"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if code := h.run("quest", "start"); code != 1 {
		t.Fatalf("exit %d", code)
	}
}
