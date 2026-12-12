package fakeservertest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/rqkit/fakeserver"
)

const token = "contract-token"

type output struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}

type fake struct {
	t      *testing.T
	srv    *fakeserver.Server
	stdout *output
}

func start(t *testing.T, k fakeserver.Kind) *fake {
	t.Helper()
	out := &output{}
	srv, err := fakeserver.Start(k, fakeserver.Config{
		Name:       "contract",
		Token:      token,
		AdminCIDR:  "127.0.0.0/8",
		PublicHost: "127.0.0.1",
		Stdout:     out,
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return &fake{t: t, srv: srv, stdout: out}
}

func (f *fake) admin(method, path, auth, body string) (int, map[string]any) {
	f.t.Helper()
	req, err := http.NewRequest(method, "http://"+f.srv.AdminAddr()+path, strings.NewReader(body))
	if err != nil {
		f.t.Fatal(err)
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var got map[string]any
	_ = json.Unmarshal(raw, &got)
	return resp.StatusCode, got
}

func (f *fake) call(method, path, body string) (int, map[string]any) {
	f.t.Helper()
	return f.admin(method, path, "Bearer "+token, body)
}

func Run(t *testing.T, k fakeserver.Kind) {
	t.Run("health_needs_no_token", func(t *testing.T) {
		f := start(t, k)
		status, body := f.admin("GET", "/_rq/health", "", "")
		if status != 200 || body["ok"] != true {
			t.Fatalf("health answered %d %v", status, body)
		}
	})

	t.Run("admin_needs_token", func(t *testing.T) {
		f := start(t, k)
		calls := [][2]string{
			{"GET", "/_rq/info"}, {"GET", "/_rq/now"}, {"POST", "/_rq/reset"},
			{"GET", "/_rq/requests"}, {"GET", "/_rq/script"}, {"PUT", "/_rq/script"}, {"GET", "/_rq/counters"},
			{"POST", "/_rq/control"}, {"GET", "/_rq/unknown"},
		}
		for _, c := range calls {
			for _, auth := range []string{"", "Bearer wrong", "Bearer " + token + "x", token, "Basic " + token} {
				if status, _ := f.admin(c[0], c[1], auth, `{}`); status != 401 {
					t.Errorf("%s %s with Authorization %q answered %d, want 401", c[0], c[1], auth, status)
				}
			}
		}
		if status, _ := f.call("GET", "/_rq/info", ""); status != 200 {
			t.Fatalf("info with the right token answered %d", status)
		}
	})

	t.Run("admin_binds_inside_cidr", func(t *testing.T) {
		f := start(t, k)
		host, port, err := net.SplitHostPort(f.srv.AdminAddr())
		if err != nil {
			t.Fatal(err)
		}
		_, loopback, _ := net.ParseCIDR("127.0.0.0/8")
		if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() || !loopback.Contains(ip) {
			t.Fatalf("admin bound on %s, want an address inside 127.0.0.0/8", host)
		}
		for _, ip := range outsideIPv4(t, loopback) {
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(ip, port), time.Second)
			if err == nil {
				_ = conn.Close()
				t.Errorf("admin answered on %s, outside the CIDR", ip)
			}
		}
	})

	t.Run("info_and_now", func(t *testing.T) {
		f := start(t, k)
		_, info := f.call("GET", "/_rq/info", "")
		if info["api"] != "rq.fake/1" || info["kind"] != k.Name || info["name"] != "contract" || info["version"] != k.Version {
			t.Fatalf("info %v", info)
		}
		for _, key := range []string{"build", "image_digest"} {
			if _, ok := info[key].(string); !ok {
				t.Fatalf("info has no %s: %v", key, info)
			}
		}
		_, first := f.call("GET", "/_rq/now", "")
		time.Sleep(20 * time.Millisecond)
		_, second := f.call("GET", "/_rq/now", "")
		a, okA := first["now_ms"].(float64)
		b, okB := second["now_ms"].(float64)
		if !okA || !okB || a < 0 || a > 5000 || b-a < 20 {
			t.Fatalf("now_ms went %v then %v", first, second)
		}
	})

	t.Run("reset_adds_one_to_epoch", func(t *testing.T) {
		f := start(t, k)
		for want := 1.0; want <= 3; want++ {
			status, body := f.call("POST", "/_rq/reset", "")
			if status != 200 || body["epoch"] != want {
				t.Fatalf("reset answered %d %v, want epoch %v", status, body, want)
			}
		}
	})

	t.Run("invalid_script_answers_422_with_a_path", func(t *testing.T) {
		f := start(t, k)
		status, body := f.call("PUT", "/_rq/script", `{"rq_contract_unknown_field": true}`)
		errs, _ := body["errors"].([]any)
		if status != 422 || len(errs) == 0 {
			t.Fatalf("invalid script answered %d %v", status, body)
		}
		first, _ := errs[0].(map[string]any)
		if path, _ := first["path"].(string); path == "" {
			t.Fatalf("422 error has no path: %v", body)
		}
		if _, ok := first["message"].(string); !ok {
			t.Fatalf("422 error has no message: %v", body)
		}
	})

	t.Run("script_get_and_counters_answer_json", func(t *testing.T) {
		f := start(t, k)
		for _, path := range []string{"/_rq/script", "/_rq/counters"} {
			if status, _ := f.call("GET", path, ""); status != 200 {
				t.Fatalf("GET %s answered %d", path, status)
			}
		}
	})

	t.Run("refuse_and_accept", func(t *testing.T) {
		f := start(t, k)
		public := f.srv.PublicAddr()
		if !dials(public) {
			t.Fatal("public port refused before refuse")
		}
		if status, body := f.call("POST", "/_rq/control", `{"action": "refuse"}`); status != 200 {
			t.Fatalf("refuse answered %d %v", status, body)
		}
		if dials(public) {
			t.Fatal("public port still accepts connections after refuse")
		}
		if status, _ := f.admin("GET", "/_rq/health", "", ""); status != 200 {
			t.Fatalf("health answered %d while public is refused", status)
		}
		if status, body := f.call("POST", "/_rq/control", `{"action": "accept"}`); status != 200 {
			t.Fatalf("accept answered %d %v", status, body)
		}
		if f.srv.PublicAddr() != public || !dials(public) {
			t.Fatalf("public port %s did not open again after accept", public)
		}
	})

	t.Run("unknown_control_action_answers_400", func(t *testing.T) {
		f := start(t, k)
		for _, body := range []string{`{"action": "rq_contract_unknown_action"}`, `{}`, `not json`} {
			if status, _ := f.call("POST", "/_rq/control", body); status != 400 {
				t.Errorf("control %s answered %d, want 400", body, status)
			}
		}
	})

	t.Run("stdout_line_has_method_path_status_and_duration_only", func(t *testing.T) {
		f := start(t, k)
		req, err := http.NewRequest("POST", "http://"+f.srv.PublicAddr()+"/rq-contract-probe?q=secret-query", strings.NewReader(`{"v": "secret-body"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Probe", "secret-header")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()

		line := regexp.MustCompile(`^POST /rq-contract-probe ` + strconv.Itoa(resp.StatusCode) + ` \d+ms$`)
		deadline := time.Now().Add(2 * time.Second)
		for strings.Count(f.stdout.String(), "\n") < 1 && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		lines := strings.Split(strings.TrimSuffix(f.stdout.String(), "\n"), "\n")
		if len(lines) != 1 || !line.MatchString(lines[0]) {
			t.Fatalf("stdout %q, want one line like %q", f.stdout.String(), line)
		}
	})

	t.Run("log_redacts_secret_headers", func(t *testing.T) {
		f := start(t, k)
		req, err := http.NewRequest("GET", "http://"+f.srv.PublicAddr()+"/rq-contract-probe", nil)
		if err != nil {
			t.Fatal(err)
		}
		for name, value := range map[string]string{
			"Authorization": "Bearer sk-secret", "X-Api-Key": "sk-secret", "Cookie": "a=sk-secret", "Set-Cookie": "b=sk-secret", "X-Probe": "visible",
		} {
			req.Header.Set(name, value)
		}
		f.do(req)
		entries := f.entries("")
		if len(entries) != 1 {
			t.Fatalf("log has %d entries, want 1", len(entries))
		}
		headers := entries[0]["request"].(map[string]any)["headers"].(map[string]any)
		for _, name := range []string{"authorization", "x-api-key", "cookie", "set-cookie"} {
			if got := fmt.Sprint(headers[name]); got != "[<redacted>]" {
				t.Errorf("header %s is %s, want [<redacted>]", name, got)
			}
		}
		if got := fmt.Sprint(headers["x-probe"]); got != "[visible]" {
			t.Errorf("header x-probe is %s", got)
		}
		if strings.Contains(f.logText(), "sk-secret") {
			t.Error("the log shows a secret value")
		}
	})

	t.Run("log_seq_keeps_rising_across_reset", func(t *testing.T) {
		f := start(t, k)
		f.get("/rq-contract-probe")
		f.get("/rq-contract-probe")
		f.call("POST", "/_rq/reset", "")
		if _, body := f.call("GET", "/_rq/requests", ""); len(body["requests"].([]any)) != 0 || body["dropped"] != 0.0 || body["epoch"] != 1.0 {
			t.Fatalf("log after reset %v", body)
		}
		f.get("/rq-contract-probe")
		entries := f.entries("")
		if len(entries) != 1 || entries[0]["seq"] != 3.0 {
			t.Fatalf("log after reset and one request %v", entries)
		}
	})

	t.Run("log_body_cut_keeps_full_hash", func(t *testing.T) {
		f := start(t, k)
		payload := strings.Repeat("a", 300*1024)
		req, err := http.NewRequest("POST", "http://"+f.srv.PublicAddr()+"/rq-contract-probe", strings.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "text/plain")
		f.do(req)
		entry := f.entries("")[0]["request"].(map[string]any)
		sum := sha256.Sum256([]byte(payload))
		if entry["body_truncated"] != true || entry["body_sha256"] != hex.EncodeToString(sum[:]) {
			t.Fatalf("truncated %v hash %v", entry["body_truncated"], entry["body_sha256"])
		}
		if got, _ := entry["body"].(string); len(got) != 256*1024 {
			t.Fatalf("logged body has %d bytes, want %d", len(got), 256*1024)
		}
	})

	t.Run("log_ring_drops_oldest", func(t *testing.T) {
		f := start(t, k)
		const sent = 10001
		var wg sync.WaitGroup
		jobs := make(chan struct{})
		for range 16 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range jobs {
					f.get("/rq-contract-probe")
				}
			}()
		}
		for range sent {
			jobs <- struct{}{}
		}
		close(jobs)
		wg.Wait()
		_, body := f.call("GET", "/_rq/requests?limit=10000", "")
		entries := body["requests"].([]any)
		first := entries[0].(map[string]any)["seq"]
		if len(entries) != 10000 || body["dropped"] != 1.0 || first != 2.0 {
			t.Fatalf("log has %d entries, dropped %v, first seq %v", len(entries), body["dropped"], first)
		}
	})

	t.Run("wait_done_returns_when_entry_closes", func(t *testing.T) {
		f := start(t, k)
		pr, pw := io.Pipe()
		t.Cleanup(func() { _ = pw.Close() })
		req, err := http.NewRequest("POST", "http://"+f.srv.PublicAddr()+"/rq-contract-probe", pr)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			if resp, err := http.DefaultClient.Do(req); err == nil {
				_ = resp.Body.Close()
			}
		}()
		deadline := time.Now().Add(2 * time.Second)
		for len(f.entries("")) == 0 {
			if time.Now().After(deadline) {
				t.Fatal("the request never reached the log")
			}
			time.Sleep(5 * time.Millisecond)
		}
		if open := f.entries("")[0]["response"].(map[string]any)["done"]; open != false {
			t.Fatalf("entry done is %v while the request is open", open)
		}

		began := time.Now()
		entries := f.entries("?wait_done_ms=300")
		if took := time.Since(began); took < 250*time.Millisecond || took > 2*time.Second || entries[0]["response"].(map[string]any)["done"] != false {
			t.Fatalf("wait with an open entry took %v", took)
		}

		time.AfterFunc(100*time.Millisecond, func() { _ = pw.Close() })
		began = time.Now()
		entries = f.entries("?wait_done_ms=10000")
		if took := time.Since(began); took > 3*time.Second || entries[0]["response"].(map[string]any)["done"] != true {
			t.Fatalf("wait did not return when the entry closed: took %v, entry %v", took, entries[0]["response"])
		}
	})

	t.Run("serve_fails_when_no_interface_matches_cidr", func(t *testing.T) {
		port := freePort(t)
		const cidr = "203.0.113.0/24"
		_, err := fakeserver.Start(k, fakeserver.Config{
			Name: "contract", Token: token, AdminCIDR: cidr,
			PublicHost: "127.0.0.1", AdminPort: port, Stdout: io.Discard,
		})
		if err == nil || !strings.Contains(err.Error(), cidr) {
			t.Fatalf("start with no matching interface returned %v, want an error naming %s", err, cidr)
		}
		ln, err := net.Listen("tcp", net.JoinHostPort("", strconv.Itoa(port)))
		if err != nil {
			t.Fatalf("admin port %d is still held after the failed start: %v", port, err)
		}
		_ = ln.Close()
	})
}

func (f *fake) do(req *http.Request) {
	f.t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
}

func (f *fake) get(path string) {
	req, err := http.NewRequest("GET", "http://"+f.srv.PublicAddr()+path, nil)
	if err != nil {
		f.t.Error(err)
		return
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Error(err)
		return
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
}

func (f *fake) entries(query string) []map[string]any {
	f.t.Helper()
	_, body := f.call("GET", "/_rq/requests"+query, "")
	var out []map[string]any
	for _, e := range body["requests"].([]any) {
		out = append(out, e.(map[string]any))
	}
	return out
}

func (f *fake) logText() string {
	f.t.Helper()
	req, _ := http.NewRequest("GET", "http://"+f.srv.AdminAddr()+"/_rq/requests", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return string(raw)
}

func dials(addr string) bool {
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port
}

func outsideIPv4(t *testing.T, subnet *net.IPNet) []string {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, a := range addrs {
		if ipNet, ok := a.(*net.IPNet); ok && ipNet.IP.To4() != nil && !subnet.Contains(ipNet.IP) {
			out = append(out, ipNet.IP.String())
		}
	}
	return out
}
