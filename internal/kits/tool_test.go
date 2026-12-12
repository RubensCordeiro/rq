package kits

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/RubensCordeiro/rq/internal/practice"
)

const tofuBody = "#!/bin/sh\necho tofu\n"

func sumOf(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func makeTarGz(t *testing.T, items []item) []byte {
	t.Helper()
	var raw bytes.Buffer
	gz := gzip.NewWriter(&raw)
	tw := tar.NewWriter(gz)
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
	_ = gz.Close()
	return raw.Bytes()
}

func goodTool(t *testing.T) []byte {
	return makeTarGz(t, []item{
		{name: "LICENSE", body: "license\n"},
		{name: "tofu", body: tofuBody, mode: 0o755},
	})
}

type toolRig struct {
	t       *testing.T
	srv     *httptest.Server
	hits    atomic.Int32
	archive []byte
	pin     map[string]string
	quest   practice.Quest
	cache   string
	log     bytes.Buffer
	serve   func(w http.ResponseWriter, r *http.Request) bool
}

func newToolRig(t *testing.T, archive []byte) *toolRig {
	t.Helper()
	r := &toolRig{t: t, archive: archive, cache: t.TempDir()}
	r.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if r.serve != nil && r.serve(w, req) {
			return
		}
		switch req.URL.Path {
		case fmt.Sprintf("/download/v1.13.11/tofu_1.13.11_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH):
			http.Redirect(w, req, "/assets/blob", http.StatusFound)
		case "/assets/blob":
			r.hits.Add(1)
			_, _ = w.Write(r.archive)
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(r.srv.Close)
	saved := sources
	sources = map[string]Source{"tofu": {
		URL:     r.srv.URL + "/download/v{version}/tofu_{version}_{os}_{arch}.tar.gz",
		Hosts:   []string{"127.0.0.1"},
		Archive: "tar.gz",
		Member:  "tofu",
	}}
	t.Cleanup(func() { sources = saved })
	r.quest = practice.Quest{Folder: "mini-quest", Dir: t.TempDir()}
	r.pin = map[string]string{
		"archive_sha256": sumOf(archive),
		"archive_size":   fmt.Sprint(len(archive)),
		"binary_sha256":  sumOf([]byte(tofuBody)),
	}
	r.writePin()
	return r
}

func (r *toolRig) writePin() {
	r.t.Helper()
	body := fmt.Sprintf("images: {}\ntools:\n  tofu:\n    version: 1.13.11\n    platforms:\n      %s_%s: {archive_sha256: %s, archive_size: %s, binary_sha256: %s}\n",
		runtime.GOOS, runtime.GOARCH, r.pin["archive_sha256"], r.pin["archive_size"], r.pin["binary_sha256"])
	if err := os.WriteFile(filepath.Join(r.quest.Dir, "versions.yml"), []byte(body), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *toolRig) fetch() (Binary, error) {
	r.t.Helper()
	return Tool(context.Background(), ToolOptions{
		Client:   r.srv.Client(),
		CacheDir: r.cache,
		Quest:    r.quest,
		Name:     "tofu",
		Log:      &r.log,
	})
}

func (r *toolRig) cached() string {
	return filepath.Join(r.cache, "tools", sumOf([]byte(tofuBody)), "tofu")
}

func (r *toolRig) wantNothingKept() {
	r.t.Helper()
	entries, _ := os.ReadDir(filepath.Join(r.cache, "tools"))
	for _, e := range entries {
		r.t.Errorf("left in the cache: %s", e.Name())
	}
}

func TestToolFetchesUnpacksCachesAndReportsAGoodArchive(t *testing.T) {
	r := newToolRig(t, goodTool(t))
	bin, err := r.fetch()
	if err != nil {
		t.Fatal(err)
	}
	if bin.Path != r.cached() {
		t.Fatalf("path %q, want %q", bin.Path, r.cached())
	}
	got, err := os.ReadFile(bin.Path)
	if err != nil || string(got) != tofuBody {
		t.Fatalf("binary: %q %v", got, err)
	}
	info, _ := os.Stat(bin.Path)
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("mode %v, want 0755", info.Mode().Perm())
	}
	want := fmt.Sprintf("tofu 1.13.11 fetched and verified (sha256 %s...)", r.pin["archive_sha256"][:8])
	if bin.Message != want {
		t.Fatalf("message %q, want %q", bin.Message, want)
	}
	entries, _ := os.ReadDir(filepath.Join(r.cache, "tools"))
	if len(entries) != 1 {
		t.Fatalf("the cache should hold only the binary folder: %v", entries)
	}
	if log := r.log.String(); !strings.Contains(log, r.srv.URL+"/download/") || !strings.Contains(log, "binary sha256") {
		t.Fatalf("verbose log should name the URL and the checks:\n%s", log)
	}
}

func TestASecondToolFetchMakesNoRequest(t *testing.T) {
	r := newToolRig(t, goodTool(t))
	if _, err := r.fetch(); err != nil {
		t.Fatal(err)
	}
	bin, err := r.fetch()
	if err != nil {
		t.Fatal(err)
	}
	if r.hits.Load() != 1 {
		t.Fatalf("downloads %d, want 1", r.hits.Load())
	}
	if bin.Message != "tofu 1.13.11 already fetched" || bin.Path != r.cached() {
		t.Fatalf("second fetch: %+v", bin)
	}
}

func TestToolWithAWrongArchiveSHA256DeletesTheDownloadAndIsAnIntegrityError(t *testing.T) {
	r := newToolRig(t, goodTool(t))
	r.pin["archive_sha256"] = strings.Repeat("0", 64)
	r.writePin()
	_, err := r.fetch()
	_ = wantKind(t, err, Integrity)
	if !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Errorf("message: %v", err)
	}
	r.wantNothingKept()
}

func TestAToolDownloadBiggerThanTheSizePlusOneKBStops(t *testing.T) {
	r := newToolRig(t, goodTool(t))
	sent := atomic.Int64{}
	r.serve = func(w http.ResponseWriter, req *http.Request) bool {
		if req.URL.Path != "/assets/blob" {
			return false
		}
		chunk := bytes.Repeat([]byte("x"), 4096)
		for i := 0; i < 256; i++ {
			n, err := w.Write(chunk)
			sent.Add(int64(n))
			if err != nil {
				break
			}
		}
		return true
	}
	_, err := r.fetch()
	_ = wantKind(t, err, Integrity)
	if !strings.Contains(err.Error(), "plus 1 KB") {
		t.Errorf("message: %v", err)
	}
	r.wantNothingKept()
}

func TestToolRedirectToAnotherHostIsRefused(t *testing.T) {
	r := newToolRig(t, goodTool(t))
	r.serve = func(w http.ResponseWriter, req *http.Request) bool {
		if strings.HasPrefix(req.URL.Path, "/download/") {
			http.Redirect(w, req, strings.Replace(r.srv.URL, "127.0.0.1", "localhost", 1)+"/assets/blob", http.StatusFound)
			return true
		}
		return false
	}
	_, err := r.fetch()
	_ = wantKind(t, err, Integrity)
	if !strings.Contains(err.Error(), "localhost is not a host this tool may come from") {
		t.Errorf("message: %v", err)
	}
	if r.hits.Load() != 0 {
		t.Fatal("rq followed the redirect")
	}
	r.wantNothingKept()
}

func TestAPlainHTTPToolURLIsRefusedBeforeAnyRequest(t *testing.T) {
	r := newToolRig(t, goodTool(t))
	src := sources["tofu"]
	src.URL = strings.Replace(src.URL, "https://", "http://", 1)
	sources["tofu"] = src
	_, err := r.fetch()
	_ = wantKind(t, err, Integrity)
	if !strings.Contains(err.Error(), "only https") {
		t.Errorf("message: %v", err)
	}
}

func TestAToolArchiveWithADotDotPathIsRefusedAndNothingIsKept(t *testing.T) {
	archive := makeTarGz(t, []item{
		{name: "../evil", body: "x"},
		{name: "tofu", body: tofuBody, mode: 0o755},
	})
	r := newToolRig(t, archive)
	_, err := r.fetch()
	_ = wantKind(t, err, Integrity)
	if !strings.Contains(err.Error(), "unsafe path") {
		t.Errorf("message: %v", err)
	}
	r.wantNothingKept()
	if _, err := os.Stat(filepath.Join(r.cache, "evil")); !os.IsNotExist(err) {
		t.Fatalf("../evil was written: %v", err)
	}
}

func TestAToolArchiveWithALinkIsRefused(t *testing.T) {
	archive := makeTarGz(t, []item{
		{name: "tofu", typeflag: tar.TypeSymlink, link: "/bin/sh"},
	})
	r := newToolRig(t, archive)
	_, err := r.fetch()
	_ = wantKind(t, err, Integrity)
	r.wantNothingKept()
}

func TestToolBinaryHashThatDiffersFromThePinKeepsNothing(t *testing.T) {
	r := newToolRig(t, goodTool(t))
	r.pin["binary_sha256"] = strings.Repeat("a", 64)
	r.writePin()
	_, err := r.fetch()
	_ = wantKind(t, err, Integrity)
	if !strings.Contains(err.Error(), "binary sha256 mismatch") {
		t.Errorf("message: %v", err)
	}
	r.wantNothingKept()
}

func TestToolChangedCacheFileIsFetchedAgainAndReplaced(t *testing.T) {
	r := newToolRig(t, goodTool(t))
	if _, err := r.fetch(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.cached(), []byte("tampered"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin, err := r.fetch()
	if err != nil {
		t.Fatal(err)
	}
	if r.hits.Load() != 2 {
		t.Fatalf("downloads %d, want 2", r.hits.Load())
	}
	if got, _ := os.ReadFile(r.cached()); string(got) != tofuBody {
		t.Fatalf("cache not repaired: %q", got)
	}
	if !strings.Contains(bin.Message, "did not match the pin, fetched again") {
		t.Fatalf("message %q", bin.Message)
	}
}

func TestToolColdCacheWithNoNetworkIsOffline(t *testing.T) {
	r := newToolRig(t, goodTool(t))
	r.srv.Close()
	_, err := r.fetch()
	_ = wantKind(t, err, Offline)
	if !strings.Contains(err.Error(), "run rq tool fetch while online") {
		t.Errorf("message: %v", err)
	}
	r.wantNothingKept()
}

func TestToolWarmCacheWorksWithNoNetwork(t *testing.T) {
	r := newToolRig(t, goodTool(t))
	if _, err := r.fetch(); err != nil {
		t.Fatal(err)
	}
	r.srv.Close()
	if _, err := r.fetch(); err != nil {
		t.Fatalf("warm cache offline: %v", err)
	}
}

func TestAToolTheQuestDoesNotPinIsAPlayerErrorThatListsThePins(t *testing.T) {
	r := newToolRig(t, goodTool(t))
	_, err := Tool(context.Background(), ToolOptions{Client: r.srv.Client(), CacheDir: r.cache, Quest: r.quest, Name: "kind"})
	e := wantKind(t, err, Player)
	if e.Msg != `this Quest does not pin a host tool called "kind". It pins: tofu.` {
		t.Fatalf("message %q", e.Msg)
	}
}

func TestToolPlatformWithNoPinIsAnIntegrityError(t *testing.T) {
	r := newToolRig(t, goodTool(t))
	saved := goos
	goos = "plan9"
	t.Cleanup(func() { goos = saved })
	_, err := r.fetch()
	e := wantKind(t, err, Integrity)
	if e.Msg != "no pinned build for plan9_"+runtime.GOARCH {
		t.Fatalf("message %q", e.Msg)
	}
	if r.hits.Load() != 0 {
		t.Fatal("rq downloaded with no pin")
	}
}

func TestTheToolURLIsBuiltFromTheVersionAndThePlatform(t *testing.T) {
	for _, p := range []struct{ os, arch string }{{"darwin", "amd64"}, {"darwin", "arm64"}, {"linux", "amd64"}, {"linux", "arm64"}} {
		t.Run(p.os+"_"+p.arch, func(t *testing.T) {
			r := newToolRig(t, goodTool(t))
			savedOS, savedArch := goos, goarch
			goos, goarch = p.os, p.arch
			t.Cleanup(func() { goos, goarch = savedOS, savedArch })
			var asked string
			r.serve = func(w http.ResponseWriter, req *http.Request) bool {
				asked = req.URL.Path
				http.NotFound(w, req)
				return true
			}
			body := fmt.Sprintf("tools:\n  tofu:\n    version: 1.13.11\n    platforms:\n      %s_%s: {archive_sha256: %s, archive_size: 9, binary_sha256: %s}\n",
				p.os, p.arch, strings.Repeat("1", 64), strings.Repeat("2", 64))
			if err := os.WriteFile(filepath.Join(r.quest.Dir, "versions.yml"), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			_, _ = r.fetch()
			if want := fmt.Sprintf("/download/v1.13.11/tofu_1.13.11_%s_%s.tar.gz", p.os, p.arch); asked != want {
				t.Fatalf("asked %q, want %q", asked, want)
			}
		})
	}
}

func TestTheRealToolTableHasOneHTTPSRowForTofuOnGitHub(t *testing.T) {
	if len(sources) != 1 {
		t.Fatalf("rows %d, want 1", len(sources))
	}
	src := sources["tofu"]
	if src.URL != "https://github.com/opentofu/opentofu/releases/download/v{version}/tofu_{version}_{os}_{arch}.tar.gz" ||
		!slices.Equal(src.Hosts, []string{"github.com", "release-assets.githubusercontent.com"}) ||
		src.Archive != "tar.gz" || src.Member != "tofu" {
		t.Fatalf("tofu row %+v", src)
	}
}

func TestToolCacheStateTellsTheThreeStates(t *testing.T) {
	r := newToolRig(t, goodTool(t))
	pins, err := Pins(r.quest)
	if err != nil || len(pins) != 1 {
		t.Fatalf("pins %v %v", pins, err)
	}
	state := func() CacheState {
		t.Helper()
		s, err := Cached(r.cache, pins[0])
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if s := state(); s != StateNotFetched {
		t.Fatalf("cold: %s", s)
	}
	if _, err := r.fetch(); err != nil {
		t.Fatal(err)
	}
	if s := state(); s != StateCached {
		t.Fatalf("warm: %s", s)
	}
	_ = os.WriteFile(r.cached(), []byte("x"), 0o755)
	if s := state(); s != StateMismatch {
		t.Fatalf("changed: %s", s)
	}
}
