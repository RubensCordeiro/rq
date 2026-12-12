package fakeserver_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit/fakeserver"
)

type stub struct {
	mu     sync.Mutex
	script []byte
	resets int
}

func (s *stub) kind() fakeserver.Kind {
	return fakeserver.Kind{
		Name:    "stub",
		Version: "0.1.0",
		Public: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTeapot)
		}),
		Script: func(doc []byte) (int, []fakeserver.ScriptError) {
			var parsed struct {
				Scenarios []string `json:"scenarios"`
			}
			dec := json.NewDecoder(bytes.NewReader(doc))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&parsed); err != nil {
				return 0, []fakeserver.ScriptError{{Path: "$", Message: err.Error()}}
			}
			s.mu.Lock()
			s.script = doc
			s.mu.Unlock()
			return len(parsed.Scenarios), nil
		},
		CurrentScript: func() []byte {
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.script
		},
		Reset: func() {
			s.mu.Lock()
			s.resets++
			s.script = []byte(`{"scenarios": []}`)
			s.mu.Unlock()
		},
		Control: func(action string, args map[string]any) (any, error) {
			return nil, fmt.Errorf("unknown action %q", action)
		},
		Counter: func() any {
			s.mu.Lock()
			defer s.mu.Unlock()
			return map[string]int64{"resets": int64(s.resets)}
		},
	}
}

func TestScriptPutGetCountersAndResetGoThroughTheKind(t *testing.T) {
	s := &stub{script: []byte(`{"scenarios": []}`)}
	srv := startStub(t, s.kind())

	status, body := adminCall(t, srv, "PUT", "/_rq/script", `{"scenarios": ["a", "b"]}`)
	if status != 200 || body != `{"ok":true,"scenarios":2}` {
		t.Fatalf("put script answered %d %s", status, body)
	}
	if status, body = adminCall(t, srv, "GET", "/_rq/script", ""); status != 200 || body != `{"scenarios": ["a", "b"]}` {
		t.Fatalf("get script answered %d %s", status, body)
	}
	if status, body = adminCall(t, srv, "POST", "/_rq/reset", ""); status != 200 || body != `{"epoch":1}` {
		t.Fatalf("reset answered %d %s", status, body)
	}
	if _, body = adminCall(t, srv, "GET", "/_rq/script", ""); body != `{"scenarios": []}` {
		t.Fatalf("script after reset %s", body)
	}
	if status, body = adminCall(t, srv, "GET", "/_rq/counters", ""); status != 200 || body != `{"resets":1}` {
		t.Fatalf("counters answered %d %s", status, body)
	}
}

func startStub(t *testing.T, k fakeserver.Kind) *fakeserver.Server {
	t.Helper()
	srv, err := fakeserver.Start(k, fakeserver.Config{
		Name: "stub", Token: "tok", AdminCIDR: "127.0.0.0/8", PublicHost: "127.0.0.1", Stdout: io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv
}

func adminCall(t *testing.T, srv *fakeserver.Server, method, path, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, "http://"+srv.AdminAddr()+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, strings.TrimSpace(string(raw))
}

func TestServeFailsWhenARequiredVariableIsMissingAndNamesIt(t *testing.T) {
	for _, name := range []string{"RQ_FAKE_NAME", "RQ_ADMIN_TOKEN", "RQ_ADMIN_CIDR"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("RQ_FAKE_NAME", "carrier-a")
			t.Setenv("RQ_ADMIN_TOKEN", "tok")
			t.Setenv("RQ_ADMIN_CIDR", "127.0.0.0/8")
			t.Setenv(name, "")
			err := fakeserver.Serve((&stub{}).kind())
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("Serve without %s returned %v", name, err)
			}
		})
	}
}

func TestConfigFromEnvReadsTheVariablesAndDefaultsThePorts(t *testing.T) {
	env := map[string]string{
		"RQ_FAKE_NAME": "carrier-a", "RQ_ADMIN_TOKEN": "tok",
		"RQ_ADMIN_CIDR": "172.30.0.0/24", "RQ_IMAGE_DIGEST": "sha256:abc",
	}
	c, err := fakeserver.ConfigFromEnv(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	want := fakeserver.Config{
		Name: "carrier-a", Token: "tok", AdminCIDR: "172.30.0.0/24", ImageDigest: "sha256:abc",
		PublicHost: "", PublicPort: 8080, AdminPort: 9000,
	}
	if c != want {
		t.Fatalf("config %+v, want %+v", c, want)
	}

	env["RQ_PUBLIC_PORT"], env["RQ_ADMIN_PORT"] = "18080", "19000"
	if c, err = fakeserver.ConfigFromEnv(func(k string) string { return env[k] }); err != nil || c.PublicPort != 18080 || c.AdminPort != 19000 {
		t.Fatalf("config %+v err %v, want ports 18080 and 19000", c, err)
	}

	env["RQ_ADMIN_PORT"] = "nine"
	if _, err = fakeserver.ConfigFromEnv(func(k string) string { return env[k] }); err == nil || !strings.Contains(err.Error(), "RQ_ADMIN_PORT") {
		t.Fatalf("bad admin port returned %v", err)
	}
}

func TestAKindAdminHandlerIsGuardedAndNeverWinsOverTheBuiltIns(t *testing.T) {
	s := &stub{script: []byte(`{"scenarios": []}`)}
	k := s.kind()
	k.Admin = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "kind admin "+r.URL.Path)
	})
	srv := startStub(t, k)

	if status, body := adminCall(t, srv, "GET", "/_rq/objects", ""); status != 200 || body != "kind admin /_rq/objects" {
		t.Fatalf("kind admin answered %d %s", status, body)
	}
	if status, body := adminCall(t, srv, "GET", "/_rq/script", ""); status != 200 || body != `{"scenarios": []}` {
		t.Fatalf("built-in script answered %d %s", status, body)
	}

	resp, err := http.Get("http://" + srv.AdminAddr() + "/_rq/objects")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token answered %d", resp.StatusCode)
	}

	resp, err = http.Get("http://" + srv.PublicAddr() + "/_rq/objects")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTeapot {
		t.Fatalf("public port answered %d, want the kind's public handler", resp.StatusCode)
	}
}

func TestAScriptOver1MBIsRefusedWith422AndKeepsTheOldOne(t *testing.T) {
	s := &stub{script: []byte(`{"scenarios": []}`)}
	srv := startStub(t, s.kind())

	big := `{"scenarios": ["` + strings.Repeat("a", 1<<20) + `"]}`
	status, body := adminCall(t, srv, "PUT", "/_rq/script", big)
	if status != http.StatusUnprocessableEntity || !strings.Contains(body, `"path":"$"`) {
		t.Fatalf("big script answered %d %s", status, body)
	}
	if _, body = adminCall(t, srv, "GET", "/_rq/script", ""); body != `{"scenarios": []}` {
		t.Fatalf("script after refusal %s", body)
	}
}

func TestInfoShowsTheBuildTheKindGives(t *testing.T) {
	s := &stub{}
	k := s.kind()
	k.Build = "abc123"
	srv := startStub(t, k)

	_, body := adminCall(t, srv, "GET", "/_rq/info", "")
	if !strings.Contains(body, `"build":"abc123"`) {
		t.Fatalf("info answered %s", body)
	}
}
