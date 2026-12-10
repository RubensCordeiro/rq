package kits

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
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

type item struct {
	name     string
	body     string
	typeflag byte
	link     string
	mode     int64
}

func makeArchive(t *testing.T, items []item) []byte {
	t.Helper()
	var raw bytes.Buffer
	zw, err := zstd.NewWriter(&raw)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(zw)
	for _, it := range items {
		flag := it.typeflag
		if flag == 0 {
			flag = tar.TypeReg
		}
		mode := it.mode
		if mode == 0 {
			mode = 0o644
		}
		hdr := &tar.Header{Name: it.name, Typeflag: flag, Mode: mode, Linkname: it.link, Format: tar.FormatPAX}
		if flag == tar.TypeReg {
			hdr.Size = int64(len(it.body))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if flag == tar.TypeReg {
			_, _ = tw.Write([]byte(it.body))
		}
	}
	_ = tw.Close()
	_ = zw.Close()
	return raw.Bytes()
}

func goodItems() []item {
	return []item{
		{name: "quest.yml", body: "id: mini/quest\n"},
		{name: "versions.yml", body: "images: {}\n"},
		{name: "challenge/", typeflag: tar.TypeDir, mode: 0o755},
		{name: "challenge/SPEC.md", body: "spec\n"},
		{name: "challenge/starter/app.py", body: "print('x')\n"},
		{name: "challenge/briefs/S1.md", body: "brief\n"},
		{name: "challenge/NOTES.md", body: "notes\n"},
		{name: "challenge/migrations/001_schema.sql", body: "create table t();\n"},
		{name: "challenge/migrations/002_mine.sql", body: "-- mine\n"},
		{name: "bin/run.sh", body: "#!/bin/sh\n", mode: 0o755},
	}
}

type rig struct {
	t        *testing.T
	srv      *httptest.Server
	hits     atomic.Int32
	archive  []byte
	sha      string
	repo     string
	cache    string
	opts     Options
	override func(w http.ResponseWriter, r *http.Request) bool
}

func newRig(t *testing.T, archive []byte) *rig {
	t.Helper()
	sum := sha256.Sum256(archive)
	r := &rig{t: t, archive: archive, sha: hex.EncodeToString(sum[:]), repo: t.TempDir(), cache: t.TempDir()}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if r.override != nil && r.override(w, req) {
			return
		}
		if req.URL.Path == "/kits/files/"+r.sha+".tar.zst" {
			r.hits.Add(1)
			_, _ = w.Write(r.archive)
			return
		}
		http.NotFound(w, req)
	}))
	t.Cleanup(r.srv.Close)
	if err := os.MkdirAll(filepath.Join(r.repo, ".rq"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.repo, ".rq", "manifest.json"), []byte(`{"schema":1,"files":[{"path":"ruff.toml","sha256":"abc","owner":"managed"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	r.opts = Options{
		CatalogURL:  r.srv.URL + "/kits/catalog.json",
		KitsBaseURL: "files/",
		Entry: catalog.Entry{
			Slug:             "mini/quest",
			Kind:             "quest",
			ChallengeVersion: "1.2.0",
			Kits: map[string]catalog.Kit{"python-fastapi": {
				SHA256:        r.sha,
				Size:          int64(len(archive)),
				UnpackedBytes: 1000,
			}},
		},
		Lang:     "python-fastapi",
		CacheDir: r.cache,
		Repo:     practice.Repo{Dir: r.repo},
	}
	return r
}

func (r *rig) install() (Result, error) {
	r.t.Helper()
	return Install(context.Background(), r.opts)
}

func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			out[rel+"/"] = ""
			return nil
		}
		b, _ := os.ReadFile(p)
		out[rel] = string(b)
		return nil
	})
	return out
}

func wantKind(t *testing.T, err error, kind Kind) *Error {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Kind != kind {
		t.Fatalf("want error kind %d, got %v", kind, err)
	}
	return e
}

func TestInstallUnpacksTheKitIntoTheQuestFolder(t *testing.T) {
	r := newRig(t, makeArchive(t, goodItems()))
	res, err := r.install()
	if err != nil {
		t.Fatal(err)
	}
	if res.Folder != "mini-quest" || res.KitSHA256 != r.sha || res.ChallengeVersion != "1.2.0" {
		t.Fatalf("bad result %+v", res)
	}
	b, err := os.ReadFile(filepath.Join(r.repo, "quests", "mini-quest", "challenge", "SPEC.md"))
	if err != nil || string(b) != "spec\n" {
		t.Fatalf("SPEC.md: %q %v", b, err)
	}
	info, err := os.Stat(filepath.Join(r.repo, "quests", "mini-quest", "bin", "run.sh"))
	if err != nil || info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("run.sh should stay executable: %v %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(r.repo, ".rq", "staging")); !os.IsNotExist(err) {
		t.Fatalf("staging should be gone: %v", err)
	}
	cached := filepath.Join(r.cache, "kits", r.sha+".tar.zst")
	if _, err := os.Stat(cached); err != nil {
		t.Fatalf("kit not cached: %v", err)
	}
}

func TestManifestListsEveryManagedFileWithItsHashAndLeavesYoursOut(t *testing.T) {
	r := newRig(t, makeArchive(t, goodItems()))
	res, err := r.install()
	if err != nil {
		t.Fatal(err)
	}
	var man struct {
		Schema int
		Files  []struct{ Path, Sha256, Owner string }
	}
	data, err := os.ReadFile(filepath.Join(r.repo, ".rq", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &man); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range man.Files {
		if f.Owner != "managed" {
			t.Errorf("%s owner %q", f.Path, f.Owner)
		}
		got[f.Path] = f.Sha256
	}
	sum := sha256.Sum256([]byte("spec\n"))
	want := map[string]string{
		"ruff.toml":                                             "abc",
		"quests/mini-quest/quest.yml":                           "",
		"quests/mini-quest/versions.yml":                        "",
		"quests/mini-quest/challenge/SPEC.md":                   hex.EncodeToString(sum[:]),
		"quests/mini-quest/bin/run.sh":                          "",
		"quests/mini-quest/challenge/migrations/001_schema.sql": "",
	}
	for p, h := range want {
		g, ok := got[p]
		if !ok {
			t.Errorf("manifest lacks %s", p)
		} else if h != "" && g != h {
			t.Errorf("%s hash %s, want %s", p, g, h)
		}
	}
	for p := range got {
		if _, ok := want[p]; !ok {
			t.Errorf("manifest should not list %s", p)
		}
	}
	var yours []string
	for _, f := range res.Files {
		if f.Owner == "yours" {
			yours = append(yours, f.Path)
		}
	}
	if len(yours) != 4 {
		t.Errorf("yours files: %v", yours)
	}
}

func TestInstallWritesTheActiveQuestAndKitIntoState(t *testing.T) {
	r := newRig(t, makeArchive(t, goodItems()))
	if err := os.WriteFile(filepath.Join(r.repo, ".rq", "state.json"), []byte(`{"keep":"me"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	var st map[string]any
	data, _ := os.ReadFile(filepath.Join(r.repo, ".rq", "state.json"))
	if err := json.Unmarshal(data, &st); err != nil {
		t.Fatal(err)
	}
	if st["active_quest"] != "mini/quest" || st["keep"] != "me" {
		t.Fatalf("state: %v", st)
	}
	q := st["quests"].(map[string]any)["mini/quest"].(map[string]any)
	if q["kit_sha256"] != r.sha || q["challenge_version"] != "1.2.0" {
		t.Fatalf("quest state: %v", q)
	}
}

func TestAKitWhoseBytesDifferFromTheCatalogIsRefusedAndTheRepoIsUnchanged(t *testing.T) {
	r := newRig(t, makeArchive(t, goodItems()))
	tampered := append([]byte{}, r.archive...)
	tampered[len(tampered)-1] ^= 0xff
	r.archive = tampered
	before := snapshot(t, r.repo)
	_, err := r.install()
	_ = wantKind(t, err, Integrity)
	if !strings.Contains(err.Error(), "sha256") {
		t.Errorf("message should name the hash: %v", err)
	}
	if after := snapshot(t, r.repo); len(after) != len(before) {
		t.Errorf("repo changed:\n%v\n%v", before, after)
	}
	if _, err := os.Stat(filepath.Join(r.cache, "kits", r.sha+".tar.zst")); !os.IsNotExist(err) {
		t.Errorf("bad file should not be cached: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(r.cache, "kits"))
	if len(entries) != 0 {
		t.Errorf("cache folder should hold nothing: %v", entries)
	}
}

func TestAKitLongerThanTheCatalogSizePlusOneKBIsRefused(t *testing.T) {
	r := newRig(t, makeArchive(t, goodItems()))
	kit := r.opts.Entry.Kits["python-fastapi"]
	kit.Size = 10
	r.opts.Entry.Kits["python-fastapi"] = kit
	pad := make([]byte, 5000)
	r.override = func(w http.ResponseWriter, req *http.Request) bool {
		_, _ = w.Write(r.archive)
		_, _ = w.Write(pad)
		return true
	}
	_, err := r.install()
	_ = wantKind(t, err, Integrity)
	if !strings.Contains(err.Error(), "size") {
		t.Errorf("message: %v", err)
	}
}

func TestACachedKitIsNotDownloadedAgain(t *testing.T) {
	r := newRig(t, makeArchive(t, goodItems()))
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	if r.hits.Load() != 1 {
		t.Fatalf("hits %d", r.hits.Load())
	}
	if err := os.RemoveAll(filepath.Join(r.repo, "quests")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	if r.hits.Load() != 1 {
		t.Fatalf("second install downloaded again: %d", r.hits.Load())
	}
}

func TestACachedKitThatNoLongerMatchesIsDownloadedAgain(t *testing.T) {
	r := newRig(t, makeArchive(t, goodItems()))
	dir := filepath.Join(r.cache, "kits")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, r.sha+".tar.zst"), []byte("rotten"), 0o644)
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	if r.hits.Load() != 1 {
		t.Fatalf("hits %d", r.hits.Load())
	}
}

func TestUnsafeArchivesAreRefusedAndLeaveNothingBehind(t *testing.T) {
	cases := map[string][]item{
		"a .. path":                     {{name: "versions.yml", body: "x"}, {name: "../evil.txt", body: "x"}},
		"a nested .. path":              {{name: "versions.yml", body: "x"}, {name: "a/../../evil.txt", body: "x"}},
		"an absolute path":              {{name: "versions.yml", body: "x"}, {name: "/etc/evil", body: "x"}},
		"a symlink":                     {{name: "versions.yml", body: "x"}, {name: "link", typeflag: tar.TypeSymlink, link: "/etc/passwd"}},
		"a hard link":                   {{name: "versions.yml", body: "x"}, {name: "link", typeflag: tar.TypeLink, link: "versions.yml"}},
		"a device file":                 {{name: "versions.yml", body: "x"}, {name: "dev", typeflag: tar.TypeChar}},
		"a duplicate path":              {{name: "versions.yml", body: "x"}, {name: "versions.yml", body: "y"}},
		"a case-only duplicate":         {{name: "versions.yml", body: "x"}, {name: "A.txt", body: "x"}, {name: "a.txt", body: "y"}},
		"a ./ path":                     {{name: "versions.yml", body: "x"}, {name: "./x", body: "x"}},
		"a drive-letter path":           {{name: "versions.yml", body: "x"}, {name: "C:/evil", body: "x"}},
		"a FIFO":                        {{name: "versions.yml", body: "x"}, {name: "pipe", typeflag: tar.TypeFifo}},
		"a file then a folder under it": {{name: "versions.yml", body: "x"}, {name: "a", body: "x"}, {name: "a/b", body: "y"}},
		"no versions.yml":               {{name: "quest.yml", body: "x"}},
	}
	for name, items := range cases {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, makeArchive(t, items))
			before := snapshot(t, r.repo)
			_, err := r.install()
			_ = wantKind(t, err, Integrity)
			after := snapshot(t, r.repo)
			if len(after) != len(before) {
				t.Errorf("repo changed:\n%v\n%v", before, after)
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(r.repo), "evil.txt")); err == nil {
				t.Error("file escaped the staging folder")
			}
		})
	}
}

func TestAnArchiveThatUnpacksToMoreThanTheCatalogSaysIsRefused(t *testing.T) {
	r := newRig(t, makeArchive(t, []item{{name: "versions.yml", body: "x"}, {name: "big.bin", body: strings.Repeat("a", 2000)}}))
	_, err := r.install()
	_ = wantKind(t, err, Integrity)
	if !strings.Contains(err.Error(), "unpacked") {
		t.Errorf("message: %v", err)
	}
}

func TestAnAbsoluteKitsBaseURLOnAnotherHostIsRefused(t *testing.T) {
	r := newRig(t, makeArchive(t, goodItems()))
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		r.hits.Add(100)
		_, _ = w.Write(r.archive)
	}))
	defer other.Close()
	r.opts.KitsBaseURL = other.URL + "/files/"
	_, err := r.install()
	_ = wantKind(t, err, Integrity)
	if r.hits.Load() != 0 {
		t.Fatal("rq contacted the other host")
	}
}

func TestPlainHTTPToANonLoopbackHostIsRefused(t *testing.T) {
	r := newRig(t, makeArchive(t, goodItems()))
	r.opts.CatalogURL = "http://example.com/kits/catalog.json"
	_, err := r.install()
	_ = wantKind(t, err, Integrity)
}

func TestARedirectIsRefused(t *testing.T) {
	r := newRig(t, makeArchive(t, goodItems()))
	r.override = func(w http.ResponseWriter, req *http.Request) bool {
		http.Redirect(w, req, "/kits/elsewhere", http.StatusFound)
		return true
	}
	_, err := r.install()
	_ = wantKind(t, err, Integrity)
	if !strings.Contains(err.Error(), "redirect") {
		t.Errorf("message: %v", err)
	}
}

func TestAKitTheCatalogDoesNotHaveForThisLanguageIsAPlayerError(t *testing.T) {
	r := newRig(t, makeArchive(t, goodItems()))
	r.opts.Lang = "go"
	_, err := r.install()
	_ = wantKind(t, err, Player)
}

func TestInstallRefusesWhenTheQuestFolderExists(t *testing.T) {
	r := newRig(t, makeArchive(t, goodItems()))
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	_, err := r.install()
	e := wantKind(t, err, Player)
	if !strings.Contains(e.Msg, "already started, use rq update") {
		t.Errorf("message: %v", e.Msg)
	}
}

func TestAnUnreachableServerIsAnOfflineError(t *testing.T) {
	r := newRig(t, makeArchive(t, goodItems()))
	r.srv.Close()
	_, err := r.install()
	_ = wantKind(t, err, Offline)
}

func TestAHashThatIsNotHexCannotBuildACachePath(t *testing.T) {
	r := newRig(t, makeArchive(t, goodItems()))
	kit := r.opts.Entry.Kits["python-fastapi"]
	kit.SHA256 = "../../x"
	r.opts.Entry.Kits["python-fastapi"] = kit
	_, err := r.install()
	_ = wantKind(t, err, Integrity)
}

func TestAQuestIdThatCouldEscapeTheQuestsFolderIsRefused(t *testing.T) {
	for _, slug := range []string{"../x", "a/../b", "a/b/c", "/a/b", "a"} {
		r := newRig(t, makeArchive(t, goodItems()))
		r.opts.Entry.Slug = slug
		_, err := r.install()
		_ = wantKind(t, err, Integrity)
	}
}
