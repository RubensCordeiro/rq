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
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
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

func TestLoginWithAnEmptyStdinTokenExitsOne(t *testing.T) {
	h := newHarness(t)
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

func (f *fakeAPI) Progress(context.Context, string) (progressReply, error) {
	return progressReply{}, nil
}

func (f *fakeAPI) StartDevice(context.Context, string) (deviceCode, error) {
	return deviceCode{}, nil
}

func (f *fakeAPI) PollDevice(context.Context, string) (deviceAnswer, error) {
	return deviceAnswer{}, nil
}

type deviceSite struct {
	Server
	labels []string
	polls  []string
	script []deviceAnswer
}

func (d *deviceSite) StartDevice(_ context.Context, label string) (deviceCode, error) {
	d.labels = append(d.labels, label)
	return deviceCode{DeviceCode: "dev-secret", UserCode: "TEST-CODE", VerificationURI: "http://localhost:3100/device", ExpiresIn: 600, Interval: 1}, nil
}

func (d *deviceSite) PollDevice(_ context.Context, code string) (deviceAnswer, error) {
	d.polls = append(d.polls, code)
	if n := len(d.polls); n <= len(d.script) {
		return d.script[n-1], nil
	}
	return deviceAnswer{Error: "authorization_pending"}, nil
}

func (h *harness) useDevice(script ...deviceAnswer) *deviceSite {
	d := &deviceSite{Server: h.useFake(map[string]identity{"minted-token": {"fixture@example.com", "laptop"}}), script: script}
	h.env.API = func(*url.URL) Server { return d }
	return d
}

var mintedToken = deviceAnswer{Token: "minted-token"}

func TestLoginWithoutATokenPrintsTheOpenLineAndStartsNoBrowser(t *testing.T) {
	h := newHarness(t)
	h.useDevice(mintedToken)
	if code := h.run("login", "--server", "http://localhost:3100"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	want := "Open http://localhost:3100/device?code=TEST-CODE and approve.\nLogged in as fixture@example.com on http://localhost:3100\n"
	if h.stdout.String() != want {
		t.Fatalf("got %q want %q", h.stdout.String(), want)
	}
}

func TestPendingAnswersKeepPollingUntilATokenArrives(t *testing.T) {
	h := newHarness(t)
	pending := deviceAnswer{Error: "authorization_pending"}
	d := h.useDevice(pending, pending, mintedToken)
	if code := h.run("login", "--server", "http://localhost:3100"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if len(d.polls) != 3 || d.polls[0] != "dev-secret" {
		t.Fatalf("polls: %v", d.polls)
	}
	want := []time.Duration{time.Second, time.Second, time.Second}
	if !slices.Equal(h.waits, want) {
		t.Fatalf("waits %v want %v", h.waits, want)
	}
	if storedCredentials(t, h)["http://localhost:3100"]["token"] != "minted-token" {
		t.Fatal("token not stored")
	}
}

func TestSlowDownAddsFiveSecondsToEveryLaterWait(t *testing.T) {
	h := newHarness(t)
	pending := deviceAnswer{Error: "authorization_pending"}
	h.useDevice(deviceAnswer{Error: "slow_down"}, pending, mintedToken)
	if code := h.run("login", "--server", "http://localhost:3100"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	want := []time.Duration{time.Second, 6 * time.Second, 6 * time.Second}
	if !slices.Equal(h.waits, want) {
		t.Fatalf("waits %v want %v", h.waits, want)
	}
}

func TestADeviceLoginThatEndsInAnErrorExitsOneAndStoresNothing(t *testing.T) {
	cases := map[string]string{
		"expired_token": "rq: The code expired. Run rq login again.\n",
		"access_denied": "rq: The login was denied.\n",
		"invalid_grant": "rq: invalid_grant\n",
	}
	for answer, want := range cases {
		h := newHarness(t)
		h.useDevice(deviceAnswer{Error: answer})
		if code := h.run("login", "--server", "http://localhost:3100"); code != 1 {
			t.Fatalf("%s: exit %d", answer, code)
		}
		if h.stderr.String() != want {
			t.Fatalf("%s: got %q want %q", answer, h.stderr.String(), want)
		}
		if _, err := os.Stat(filepath.Join(h.vars["RQ_CONFIG_DIR"], "credentials.json")); !os.IsNotExist(err) {
			t.Fatalf("%s: nothing should be stored: %v", answer, err)
		}
	}
}

func TestCtrlCWhileWaitingExits130AndStoresNothing(t *testing.T) {
	h := newHarness(t)
	h.useDevice()
	ctx, cancel := context.WithCancel(context.Background())
	h.env.Sleep = func(ctx context.Context, _ time.Duration) error {
		cancel()
		return ctx.Err()
	}
	if code := run(ctx, []string{"login", "--server", "http://localhost:3100"}, h.env); code != 130 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if _, err := os.Stat(filepath.Join(h.vars["RQ_CONFIG_DIR"], "credentials.json")); !os.IsNotExist(err) {
		t.Fatalf("nothing should be stored: %v", err)
	}
}

func TestADeviceLoginWithJSONPrintsOneObjectAndNoToken(t *testing.T) {
	h := newHarness(t)
	h.useDevice(mintedToken)
	if code := h.run("login", "--server", "http://localhost:3100", "--json", "-v"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	out := h.json()
	if out["ok"] != true || out["email"] != "fixture@example.com" {
		t.Fatalf("json: %v", out)
	}
	for _, text := range []string{h.stdout.String(), h.stderr.String()} {
		if strings.Contains(text, "minted-token") || strings.Contains(text, "dev-secret") {
			t.Fatalf("secret leaked: %q", text)
		}
	}
}

func TestADeviceLoginAsksWithTheHostName(t *testing.T) {
	h := newHarness(t)
	d := h.useDevice(mintedToken)
	h.run("login", "--server", "http://localhost:3100")
	host, _ := os.Hostname()
	if host == "" {
		host = "rq"
	}
	if len(d.labels) != 1 || d.labels[0] != host {
		t.Fatalf("labels: %v want %q", d.labels, host)
	}
}

func TestADeviceLoginAgainstAClosedPortExitsThreeWithTheBinPlayHint(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + l.Addr().String()
	_ = l.Close()
	h := newHarness(t)
	if code := h.run("login", "--server", url); code != 3 {
		t.Fatalf("exit %d", code)
	}
	want := "rq: Cannot reach " + url + ". Is bin/play running?\n"
	if h.stderr.String() != want {
		t.Fatalf("got %q want %q", h.stderr.String(), want)
	}
}

func TestADeviceLoginOverHTTPSendsTheContractAndStoresTheToken(t *testing.T) {
	var polls atomic.Int32
	var label, polled string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch r.URL.Path {
		case "/api/v1/device/code":
			label = body["label"]
			_, _ = w.Write([]byte(`{"device_code":"dev-secret","user_code":"TEST-CODE","verification_uri":"http://localhost:3100/device","expires_in":600,"interval":1}`))
		case "/api/v1/device/token":
			polled = body["device_code"]
			if polls.Add(1) == 1 {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"authorization_pending"}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"good","token_type":"Bearer","label":"laptop"}`))
		case "/api/v1/me":
			if r.Header.Get("Authorization") != "Bearer good" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"player":{"email_address":"fixture@example.com"},"token":{"label":"laptop"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	h := newHarness(t)
	if code := h.run("login", "--server", srv.URL); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if label == "" || polled != "dev-secret" || polls.Load() != 2 {
		t.Fatalf("label %q polled %q polls %d", label, polled, polls.Load())
	}
	if !strings.Contains(h.stdout.String(), "Open http://localhost:3100/device?code=TEST-CODE and approve.\nLogged in as fixture@example.com on "+srv.URL) {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	file, err := os.Stat(filepath.Join(h.vars["RQ_CONFIG_DIR"], "credentials.json"))
	if err != nil || file.Mode().Perm() != 0o600 {
		t.Fatalf("file: %v %v", file, err)
	}
	if storedCredentials(t, h)[srv.URL]["token"] != "good" {
		t.Fatal("token not stored")
	}
}

func TestADeviceLoginToAPlainHTTPRemoteHostIsRefusedBeforeAnyRequest(t *testing.T) {
	h := newHarness(t)
	d := h.useDevice(mintedToken)
	if code := h.run("login", "--server", "http://example.com"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if len(d.labels) != 0 {
		t.Fatal("a request was made")
	}
}

func TestAnEmptyTokenFlagKeepsTheOldErrorAndStartsNoDeviceLogin(t *testing.T) {
	h := newHarness(t)
	d := h.useDevice(mintedToken)
	if code := h.run("login", "--token", "", "--server", "http://localhost:3100"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(h.stderr.String(), "no token given") || len(d.labels) != 0 {
		t.Fatalf("stderr %q labels %v", h.stderr.String(), d.labels)
	}
}

func TestAVerboseDeviceLoginPrintsNeitherTheTokenNorTheDeviceCode(t *testing.T) {
	h := newHarness(t)
	h.useDevice(deviceAnswer{Error: "authorization_pending"}, mintedToken)
	if code := h.run("login", "--server", "http://localhost:3100", "-v"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	for _, text := range []string{h.stdout.String(), h.stderr.String()} {
		if strings.Contains(text, "minted-token") || strings.Contains(text, "dev-secret") {
			t.Fatalf("secret leaked: %q", text)
		}
	}
}
