package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

type fakeSite struct {
	*httptest.Server
	requests atomic.Int32
	good     atomic.Value
}

func newFakeSite(t *testing.T, goodToken string) *fakeSite {
	t.Helper()
	f := &fakeSite{}
	f.good.Store(goodToken)
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.requests.Add(1)
		if r.URL.Path != "/api/v1/me" || r.Header.Get("Authorization") != "Bearer "+f.good.Load().(string) {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"player":{"email_address":"fixture@example.com"},"token":{"label":"laptop"}}`))
	}))
	t.Cleanup(f.Close)
	return f
}

type fakeAPI struct {
	valid map[string]identity
	calls int
}

func (f *fakeAPI) Me(_ context.Context, token string) (identity, error) {
	f.calls++
	who, ok := f.valid[token]
	if !ok {
		return identity{}, playerError("token refused")
	}
	return who, nil
}

func (h *harness) useFake(valid map[string]identity) *fakeAPI {
	f := &fakeAPI{valid: valid}
	h.env.API = func(*url.URL) Server { return f }
	return f
}

func (h *harness) login(server, token string) {
	h.t.Helper()
	if code := h.run("login", "--token", token, "--server", server); code != 0 {
		h.t.Fatalf("login %s: exit %d: %s", server, code, h.stderr.String())
	}
}

func storedCredentials(t *testing.T, h *harness) map[string]map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(h.vars["RQ_CONFIG_DIR"], "credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]string{}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestLoginWithAGoodTokenStoresTheEntryAndPrintsTheEmail(t *testing.T) {
	site := newFakeSite(t, "good")
	h := newHarness(t)
	if code := h.run("login", "--token", "good", "--server", site.URL); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	want := "Logged in as fixture@example.com on " + site.URL + "\n"
	if h.stdout.String() != want {
		t.Fatalf("got %q want %q", h.stdout.String(), want)
	}
	entry := storedCredentials(t, h)[site.URL]
	if entry["token"] != "good" || entry["label"] != "laptop" || entry["saved_at"] != "2026-01-02T03:04:05Z" {
		t.Fatalf("entry: %v", entry)
	}
}

func TestLoginWithABadTokenStoresNothingAndExitsOne(t *testing.T) {
	site := newFakeSite(t, "good")
	h := newHarness(t)
	if code := h.run("login", "--token", "bad", "--server", site.URL); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(h.stderr.String(), "refused") {
		t.Fatalf("message: %q", h.stderr.String())
	}
	if _, err := os.Stat(filepath.Join(h.vars["RQ_CONFIG_DIR"], "credentials.json")); !os.IsNotExist(err) {
		t.Fatalf("credentials file should not exist: %v", err)
	}
}

func TestLoginAgainstAClosedPortExitsThreeWithTheBinPlayHint(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + l.Addr().String()
	_ = l.Close()
	h := newHarness(t)
	if code := h.run("login", "--token", "good", "--server", url); code != 3 {
		t.Fatalf("exit %d", code)
	}
	want := "rq: Cannot reach " + url + ". Is bin/play running?\n"
	if h.stderr.String() != want {
		t.Fatalf("got %q want %q", h.stderr.String(), want)
	}
}

func TestCredentialsFileIsPrivate(t *testing.T) {
	site := newFakeSite(t, "good")
	h := newHarness(t)
	dir := filepath.Join(h.vars["RQ_CONFIG_DIR"], "nested")
	h.vars["RQ_CONFIG_DIR"] = dir
	if code := h.run("login", "--token", "good", "--server", site.URL); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	file, err := os.Stat(filepath.Join(dir, "credentials.json"))
	if err != nil {
		t.Fatal(err)
	}
	if file.Mode().Perm() != 0o600 {
		t.Fatalf("file mode %v", file.Mode().Perm())
	}
	folder, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if folder.Mode().Perm() != 0o700 {
		t.Fatalf("folder mode %v", folder.Mode().Perm())
	}
	left, _ := filepath.Glob(filepath.Join(dir, "*.tmp*"))
	if len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}

func TestTokenReadFromStdinWorksAndIsNotEchoed(t *testing.T) {
	site := newFakeSite(t, "secret-token-value")
	h := newHarness(t)
	h.env.Stdin = strings.NewReader("secret-token-value\n")
	if code := h.run("login", "--token", "-", "--server", site.URL, "-v"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if strings.Contains(h.stdout.String()+h.stderr.String(), "secret-token-value") {
		t.Fatalf("token leaked: %q %q", h.stdout.String(), h.stderr.String())
	}
	if storedCredentials(t, h)[site.URL]["token"] != "secret-token-value" {
		t.Fatal("token not stored")
	}
}

func TestTokenIsNotEchoedInErrorsOrJSON(t *testing.T) {
	site := newFakeSite(t, "good")
	h := newHarness(t)
	h.run("login", "--token", "bad-secret", "--server", site.URL, "-v")
	if strings.Contains(h.stdout.String()+h.stderr.String(), "bad-secret") {
		t.Fatalf("token leaked on failure: %q", h.stderr.String())
	}
	if code := h.run("login", "--token", "good", "--server", site.URL, "--json"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	out := h.json()
	if out["email"] != "fixture@example.com" || out["server"] != site.URL || out["label"] != "laptop" {
		t.Fatalf("json: %v", out)
	}
	if strings.Contains(h.stdout.String(), `"good"`) {
		t.Fatalf("token in json: %q", h.stdout.String())
	}
}

func TestLoginWithoutATokenExitsOne(t *testing.T) {
	h := newHarness(t)
	if code := h.run("login", "--server", "http://localhost:3100"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	h.env.Stdin = strings.NewReader("\n")
	if code := h.run("login", "--token", "-", "--server", "http://localhost:3100"); code != 1 {
		t.Fatalf("empty stdin: exit %d", code)
	}
}

func TestASecondLoginReplacesTheTokenForThatOriginAndKeepsTheOther(t *testing.T) {
	h := newHarness(t)
	h.useFake(map[string]identity{"first": {"a@x.io", "one"}, "second": {"a@x.io", "two"}, "other": {"b@x.io", "three"}})
	h.login("http://localhost:3100", "first")
	h.login("http://localhost:3200", "other")
	h.login("http://localhost:3100", "second")
	creds := storedCredentials(t, h)
	if len(creds) != 2 || creds["http://localhost:3100"]["token"] != "second" || creds["http://localhost:3200"]["token"] != "other" {
		t.Fatalf("creds: %v", creds)
	}
}

func TestLogoutRemovesTheEntryAndMakesNoRequest(t *testing.T) {
	h := newHarness(t)
	api := h.useFake(map[string]identity{"first": {"a@x.io", "one"}, "other": {"b@x.io", "two"}})
	h.login("http://localhost:3100", "first")
	h.login("http://localhost:3200", "other")
	before := api.calls

	if code := h.run("logout", "--server", "http://localhost:3100"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	want := "Token removed here. It still works until you revoke it on the settings page.\n"
	if h.stdout.String() != want {
		t.Fatalf("got %q", h.stdout.String())
	}
	creds := storedCredentials(t, h)
	if _, ok := creds["http://localhost:3100"]; ok || creds["http://localhost:3200"]["token"] != "other" {
		t.Fatalf("creds: %v", creds)
	}
	if api.calls != before {
		t.Fatalf("logout made %d requests", api.calls-before)
	}
}

func TestLogoutWhenNobodyIsLoggedInStillExitsZero(t *testing.T) {
	h := newHarness(t)
	if code := h.run("logout"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "Token removed here.") {
		t.Fatalf("got %q", h.stdout.String())
	}
	if _, err := os.Stat(filepath.Join(h.vars["RQ_CONFIG_DIR"], "credentials.json")); !os.IsNotExist(err) {
		t.Fatalf("logout should not create the file: %v", err)
	}
}

func TestLogoutAllRemovesEveryEntry(t *testing.T) {
	h := newHarness(t)
	h.useFake(map[string]identity{"first": {"a@x.io", "one"}, "other": {"b@x.io", "two"}})
	h.login("http://localhost:3100", "first")
	h.login("http://localhost:3200", "other")
	if code := h.run("logout", "--all"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if creds := storedCredentials(t, h); len(creds) != 0 {
		t.Fatalf("creds: %v", creds)
	}
}

func TestLoginAndLogoutFlagsAreNotGlobal(t *testing.T) {
	h := newHarness(t)
	for _, args := range [][]string{{"version", "--all"}, {"version", "--token", "x"}, {"logout", "--token", "x"}, {"login", "--all"}} {
		if code := h.run(args...); code != 1 {
			t.Fatalf("%v: exit %d", args, code)
		}
	}
}

func TestAServerErrorExitsThree(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	defer srv.Close()
	h := newHarness(t)
	if code := h.run("login", "--token", "good", "--server", srv.URL); code != 3 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if _, err := os.Stat(filepath.Join(h.vars["RQ_CONFIG_DIR"], "credentials.json")); !os.IsNotExist(err) {
		t.Fatalf("nothing should be stored: %v", err)
	}
}

func TestUserinfoInTheServerURLIsNeverPrinted(t *testing.T) {
	site := newFakeSite(t, "good")
	h := newHarness(t)
	withUser := strings.Replace(site.URL, "http://", "http://alice:hunter2@", 1)
	if code := h.run("login", "--token", "good", "--server", withUser); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if out := h.stdout.String(); strings.Contains(out, "alice") || strings.Contains(out, "hunter2") {
		t.Fatalf("userinfo printed: %q", out)
	}
	if code := h.run("login", "--token", "bad", "--server", withUser); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if out := h.stderr.String(); strings.Contains(out, "alice") || strings.Contains(out, "hunter2") {
		t.Fatalf("userinfo printed: %q", out)
	}
	h.run("login", "--token", "good", "--server", "http://alice:hunter2@127.0.0.1:1")
	if out := h.stderr.String(); strings.Contains(out, "alice") || strings.Contains(out, "hunter2") {
		t.Fatalf("userinfo printed: %q", out)
	}
}

func (f *fakeAPI) FetchCatalog(context.Context, string) (catalogReply, error) {
	return catalogReply{}, nil
}

func (f *fakeAPI) SubmitResult(context.Context, string, []byte) (submitReply, error) {
	return submitReply{}, nil
}
