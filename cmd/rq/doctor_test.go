package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
	"github.com/RubensCordeiro/rq/rqkit/catalog"
)

type doctorAPI struct {
	fakeAPI
	reply      catalogReply
	catalogErr error
	meErr      error
	catalogURL string
	catalogs   int
}

func (d *doctorAPI) Me(ctx context.Context, token string) (identity, error) {
	d.calls++
	if d.meErr != nil {
		return identity{}, d.meErr
	}
	return identity{Email: "a@b.c"}, nil
}

func (d *doctorAPI) FetchCatalog(_ context.Context, u string) (catalogReply, error) {
	d.catalogs++
	d.catalogURL = u
	return d.reply, d.catalogErr
}

func goodEngine() *stacktest.Fake {
	return &stacktest.Fake{
		Info:     stack.EngineInfo{Docker: "27.0.1", Compose: "2.29.0"},
		HostInfo: stack.HostInfo{Kind: stack.OrbStack, MemTotal: 8 << 30, CgroupVersion: "2"},
	}
}

func goodCatalog() catalogReply {
	return catalogReply{Status: 200, Elapsed: 12, Catalog: catalog.Catalog{Sequence: 7, GeneratedAt: "2026-12-09T14:03:11Z"}}
}

func doctorHarness(t *testing.T, api *doctorAPI, eng stack.Engine) *harness {
	t.Helper()
	h := newHarness(t)
	h.env.API = func(*url.URL) Server { return api }
	h.env.Engine = eng
	return h
}

func checkIDs(t *testing.T, h *harness) ([]string, map[string]map[string]any) {
	t.Helper()
	out := h.json()
	var ids []string
	byID := map[string]map[string]any{}
	for _, c := range out["checks"].([]any) {
		m := c.(map[string]any)
		id := m["id"].(string)
		ids = append(ids, id)
		byID[id] = m
	}
	return ids, byID
}

func TestDoctorWithEverythingFineExitsZero(t *testing.T) {
	api := &doctorAPI{reply: goodCatalog()}
	h := doctorHarness(t, api, goodEngine())
	h.run("login", "--token", "t", "--server", "http://localhost:3100")
	api.calls = 0
	if code := h.run("doctor", "--server", "http://localhost:3100"); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, h.stdout.String(), h.stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(h.stdout.String()), "\n")
	if len(lines) != 14 {
		t.Fatalf("want 14 lines:\n%s", h.stdout.String())
	}
	for _, l := range lines {
		if !strings.HasPrefix(l, "ok ") && !strings.HasPrefix(l, "info ") {
			t.Fatalf("line not ok: %q", l)
		}
	}
	if !strings.Contains(lines[2], "sequence 7") || !strings.Contains(lines[2], "2026-12-09T14:03:11Z") {
		t.Fatalf("catalog line: %q", lines[2])
	}
	if api.catalogURL != "http://localhost:3100/kits/catalog.json" {
		t.Fatalf("catalog url %q", api.catalogURL)
	}
	if api.catalogs != 1 || api.calls != 1 {
		t.Fatalf("requests: catalog %d, me %d", api.catalogs, api.calls)
	}
}

func TestDoctorUsesCatalogURLFromConfig(t *testing.T) {
	api := &doctorAPI{reply: goodCatalog()}
	h := doctorHarness(t, api, goodEngine())
	h.writeConfig(`{"catalog_url": "https://cdn.example.com/c.json"}`)
	h.run("doctor")
	if api.catalogURL != "https://cdn.example.com/c.json" {
		t.Fatalf("catalog url %q", api.catalogURL)
	}
}

func TestDoctorNamesWhereTheServerCameFrom(t *testing.T) {
	cases := []struct {
		name  string
		setup func(h *harness) []string
		want  string
	}{
		{"flag", func(h *harness) []string { return []string{"--server", "http://localhost:1"} }, "flag"},
		{"env", func(h *harness) []string { h.vars["RQ_SERVER"] = "http://localhost:2"; return nil }, "environment"},
		{"config", func(h *harness) []string { h.writeConfig(`{"server":"http://localhost:3"}`); return nil }, "config file"},
		{"default", func(h *harness) []string { return nil }, "default"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := doctorHarness(t, &doctorAPI{reply: goodCatalog()}, goodEngine())
			args := append([]string{"doctor", "--json"}, c.setup(h)...)
			h.run(args...)
			_, by := checkIDs(t, h)
			if d := by["server"]["detail"].(string); !strings.Contains(d, c.want) {
				t.Fatalf("detail %q lacks %q", d, c.want)
			}
		})
	}
}

func TestDoctorWithoutDockerExitsTwoEvenWhenTheCatalogIsDown(t *testing.T) {
	api := &doctorAPI{catalogErr: &ExitError{Code: exitOffline, Msg: "Cannot reach x."}}
	eng := &stacktest.Fake{VersionErr: &stack.Problem{Kind: stack.DockerMissing}}
	h := doctorHarness(t, api, eng)
	if code := h.run("doctor", "--json"); code != 2 {
		t.Fatalf("exit %d", code)
	}
	_, by := checkIDs(t, h)
	if by["docker"]["status"] != "fail" || by["engine"]["status"] != "warn" || by["compose"]["status"] != "warn" {
		t.Fatalf("docker lines: %v %v %v", by["docker"], by["engine"], by["compose"])
	}
	if by["catalog"]["status"] != "fail" {
		t.Fatalf("catalog: %v", by["catalog"])
	}
	if h.json()["exit"].(float64) != 2 {
		t.Fatal("json exit")
	}
}

func TestDoctorEngineProblemsFailOnlyTheRightLines(t *testing.T) {
	cases := []struct {
		kind stack.ProblemKind
		want map[string]string
	}{
		{stack.EngineUnreachable, map[string]string{"docker": "ok", "engine": "fail", "compose": "warn"}},
		{stack.ComposeMissing, map[string]string{"docker": "ok", "engine": "ok", "compose": "fail"}},
		{stack.ComposeTooOld, map[string]string{"docker": "ok", "engine": "ok", "compose": "fail"}},
	}
	for _, c := range cases {
		t.Run(string(c.kind), func(t *testing.T) {
			eng := &stacktest.Fake{VersionErr: &stack.Problem{Kind: c.kind, Detail: "why"}}
			h := doctorHarness(t, &doctorAPI{reply: goodCatalog()}, eng)
			if code := h.run("doctor", "--json"); code != 2 {
				t.Fatalf("exit %d", code)
			}
			_, by := checkIDs(t, h)
			for id, st := range c.want {
				if by[id]["status"] != st {
					t.Fatalf("%s: got %v want %s", id, by[id], st)
				}
			}
		})
	}
}

func TestDoctorWithTheCatalogDownAndDockerFineExitsThreeWithTheBinPlayHint(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := "http://" + l.Addr().String()
	_ = l.Close()
	h := newHarness(t)
	h.env.Engine = goodEngine()
	if code := h.run("doctor", "--server", addr); code != 3 {
		t.Fatalf("exit %d\n%s", code, h.stdout.String())
	}
	var catalogLine string
	for _, l := range strings.Split(h.stdout.String(), "\n") {
		if strings.Contains(l, "catalog") {
			catalogLine = l
		}
	}
	if !strings.HasPrefix(catalogLine, "fail") || !strings.Contains(catalogLine, "Is bin/play running?") || !strings.Contains(catalogLine, addr) {
		t.Fatalf("catalog line %q", catalogLine)
	}
}

func TestDoctorWithNoTokenWarnsAndStillExitsZero(t *testing.T) {
	api := &doctorAPI{reply: goodCatalog()}
	h := doctorHarness(t, api, goodEngine())
	if code := h.run("doctor", "--json"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	_, by := checkIDs(t, h)
	if by["login"]["status"] != "warn" || by["login"]["detail"] != "Not logged in. Run rq login." {
		t.Fatalf("login: %v", by["login"])
	}
	if api.calls != 0 {
		t.Fatal("asked /me without a token")
	}
}

func TestDoctorWithARefusedTokenWarns(t *testing.T) {
	api := &doctorAPI{reply: goodCatalog()}
	h := doctorHarness(t, api, goodEngine())
	h.run("login", "--token", "t")
	api.meErr = &ExitError{Code: exitPlayer, Msg: "refused", Err: errTokenRefused}
	if code := h.run("doctor", "--json"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	_, by := checkIDs(t, h)
	if by["login"]["status"] != "warn" || !strings.Contains(by["login"]["detail"].(string), "refused") {
		t.Fatalf("login: %v", by["login"])
	}
}

func TestDoctorWithTheSiteDownForMeOnlyWarnsAboutLogin(t *testing.T) {
	api := &doctorAPI{reply: goodCatalog()}
	h := doctorHarness(t, api, goodEngine())
	h.run("login", "--token", "t")
	api.meErr = &ExitError{Code: exitOffline, Msg: "Cannot reach x."}
	if code := h.run("doctor", "--json"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	_, by := checkIDs(t, h)
	if by["login"]["status"] != "warn" {
		t.Fatalf("login: %v", by["login"])
	}
}

func TestDoctorJSONListsTheChecksInOrder(t *testing.T) {
	h := doctorHarness(t, &doctorAPI{reply: goodCatalog()}, goodEngine())
	h.run("doctor", "--json", "--server", "http://localhost:3100")
	ids, _ := checkIDs(t, h)
	want := []string{"version", "server", "catalog", "login", "docker", "engine", "compose",
		"resources", "disk", "cgroup", "engine_kind", "bind_mount", "uv", "quest_disk"}
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("ids %v", ids)
	}
	out := h.json()
	if out["ok"] != true || out["exit"].(float64) != 0 || out["server"] != "http://localhost:3100" {
		t.Fatalf("json: %v", out)
	}
}

func TestDoctorWorksOutsideAPracticeRepoAndWritesNothing(t *testing.T) {
	h := doctorHarness(t, &doctorAPI{reply: goodCatalog()}, goodEngine())
	if code := h.run("doctor"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	assertEmptyDir(t, h.env.Cwd)
	assertEmptyDir(t, h.vars["RQ_CONFIG_DIR"])
}

func TestDoctorWithTheRealAdapterTalksToAFakeSiteAndAFakeDocker(t *testing.T) {
	var catalogHits, meHits atomic.Int32
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/kits/catalog.json":
			catalogHits.Add(1)
			_, _ = w.Write([]byte(`{"schema":1,"sequence":1,"generated_at":"2026-12-09T14:03:11Z","entries":[]}`))
		case "/api/v1/me":
			meHits.Add(1)
			http.Error(w, "no", http.StatusUnauthorized)
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	stacktest.FakeDocker(t, map[string]stacktest.Reply{
		"info":            {Stdout: "27.0.1\n"},
		"compose_version": {Stdout: "2.29.0\n"},
	})
	h := newHarness(t)
	h.vars["RQ_CONFIG_DIR"] = t.TempDir()
	creds := map[string]credential{originOf(mustURL(t, site.URL)): {Token: "x"}}
	if err := writeCredentials(h.vars["RQ_CONFIG_DIR"], creds); err != nil {
		t.Fatal(err)
	}
	code := h.run("doctor", "--server", site.URL)
	out := h.stdout.String()
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, h.stderr.String())
	}
	if catalogHits.Load() != 1 || meHits.Load() != 1 {
		t.Fatalf("catalog %d me %d", catalogHits.Load(), meHits.Load())
	}
	if !strings.Contains(out, "sequence 1") || !strings.Contains(out, "27.0.1") || !strings.Contains(out, "2.29.0") {
		t.Fatalf("output:\n%s", out)
	}
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func assertEmptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("%s is not empty: %v", dir, entries)
	}
}

func TestDoctorWithABadCatalogURLInConfigExitsOneAndMakesNoRequest(t *testing.T) {
	for _, bad := range []string{"not a url", "http://example.com/c.json"} {
		api := &doctorAPI{reply: goodCatalog()}
		h := doctorHarness(t, api, goodEngine())
		h.writeConfig(`{"catalog_url": "` + bad + `"}`)
		if code := h.run("doctor"); code != 1 {
			t.Fatalf("%q: exit %d", bad, code)
		}
		if !strings.Contains(h.stderr.String(), "catalog_url") || api.catalogs != 0 {
			t.Fatalf("%q: %q, requests %d", bad, h.stderr.String(), api.catalogs)
		}
	}
}
