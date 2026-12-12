package rqfake

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/internal/core"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

const maxAdminBody = 16 << 20

var adminClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func init() {
	core.RegisterStartup(startup)
}

type entry struct {
	Kind       string `json:"kind"`
	Public     string `json:"public"`
	Admin      string `json:"admin"`
	Token      string `json:"token"`
	MinVersion string `json:"min_version"`
}

type info struct {
	Kind    string `json:"kind"`
	Version string `json:"version"`
}

type fault struct {
	msg    rqkit.Message
	params rqkit.P
	detail []string
}

func (f *fault) Error() string { return f.msg.Code() }

func parseFakes(env map[string]string) (map[string]entry, error) {
	raw := env["RQ_FAKES"]
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var fakes map[string]entry
	if err := json.Unmarshal([]byte(raw), &fakes); err != nil {
		return nil, fmt.Errorf("RQ_FAKES is not a JSON object of Fakes: %w", err)
	}
	return fakes, nil
}

func token(get func(string) string, name string, e entry) string {
	if e.Token != "" {
		return e.Token
	}
	return get("RQ_ADMIN_TOKEN_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_")))
}

func startup(ctx context.Context, env map[string]string) ([]results.Fake, *core.Fault) {
	fakes, err := parseFakes(env)
	if err != nil {
		fmt.Fprintln(os.Stderr, "rqfake:", err)
		return nil, &core.Fault{}
	}
	names := make([]string, 0, len(fakes))
	for name := range fakes {
		names = append(names, name)
	}
	slices.Sort(names)
	var out []results.Fake
	for _, name := range names {
		e := fakes[name]
		got, f := fetchInfo(ctx, name, e.Admin, token(func(k string) string { return env[k] }, name, e), e.MinVersion)
		if f != nil {
			return out, &core.Fault{Msg: f.msg, Params: f.params}
		}
		out = append(out, results.Fake{Name: name, Version: got.Version})
	}
	return out, nil
}

func fetchInfo(ctx context.Context, name, admin, tok, minVersion string) (info, *fault) {
	var got info
	if f := call(ctx, name, admin, tok, http.MethodGet, "/_rq/info", nil, &got); f != nil {
		return got, f
	}
	if minVersion == "" {
		return got, nil
	}
	have, okHave := parseVersion(got.Version)
	need, okNeed := parseVersion(minVersion)
	if !okHave || !okNeed {
		return got, unreachable(name, fmt.Sprintf("version %q or min_version %q is not semver", got.Version, minVersion))
	}
	if have.less(need) {
		return got, &fault{msg: rqkit.MsgFakeTooOld, params: rqkit.P{"fake": name, "version": got.Version, "min_version": minVersion}}
	}
	return got, nil
}

func unreachable(name, why string) *fault {
	fmt.Fprintf(os.Stderr, "rqfake: %s: %s\n", name, why)
	return &fault{msg: rqkit.MsgFakeUnreachable, params: rqkit.P{"fake": name}}
}

func call(ctx context.Context, name, admin, tok, method, path string, body io.Reader, out any) *fault {
	status, raw, f := roundTrip(ctx, name, admin, tok, method, path, body)
	if f != nil {
		return f
	}
	if status < 200 || status > 299 {
		return unreachable(name, fmt.Sprintf("%s %s answered %d", method, path, status))
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return unreachable(name, fmt.Sprintf("%s %s answered something that is not JSON", method, path))
		}
	}
	return nil
}

func roundTrip(ctx context.Context, name, admin, tok, method, path string, body io.Reader) (int, []byte, *fault) {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(admin, "/")+path, body)
	if err != nil {
		return 0, nil, unreachable(name, err.Error())
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := adminClient.Do(req)
	if err != nil {
		return 0, nil, unreachable(name, err.Error())
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxAdminBody))
	if err != nil {
		return 0, nil, unreachable(name, err.Error())
	}
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode >= 500 {
		return 0, nil, unreachable(name, fmt.Sprintf("%s %s answered %d", method, path, res.StatusCode))
	}
	return res.StatusCode, raw, nil
}

type Fake struct {
	t       *rqkit.T
	name    string
	admin   string
	token   string
	Kind    string
	Version string
}

func Open(t *rqkit.T, name string) *Fake {
	fakes, err := parseFakes(map[string]string{"RQ_FAKES": core.Env(t, "RQ_FAKES")})
	if err != nil {
		misuse(t, "%v", err)
	}
	e, ok := fakes[name]
	if !ok {
		core.Declare(t, "fake:"+name)
		t.Error(rqkit.MsgChannelUndeclared, rqkit.P{"channel": "fake:" + name})
	}
	core.Declare(t, "fake:"+e.Kind)
	tok := token(func(k string) string { return core.Env(t, k) }, name, e)
	got, f := fetchInfo(t.Context(), name, e.Admin, tok, e.MinVersion)
	end(t, f)
	return &Fake{t: t, name: name, admin: e.Admin, token: tok, Kind: e.Kind, Version: got.Version}
}

func misuse(t *rqkit.T, format string, args ...any) {
	fmt.Fprintf(os.Stderr, "rqfake: "+format+"\n", args...)
	core.ErrorPanic(t)
}

func end(t *rqkit.T, f *fault) {
	if f == nil {
		return
	}
	for _, d := range f.detail {
		t.Detail("%s", d)
	}
	t.Error(f.msg, f.params)
}

func (f *Fake) do(method, path string, body any, out any) {
	var r io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		r = bytes.NewReader(b)
	case json.RawMessage:
		r = bytes.NewReader(b)
	default:
		raw, err := json.Marshal(body)
		if err != nil {
			misuse(f.t, "the body for %s %s is not valid JSON: %v", method, path, err)
		}
		r = bytes.NewReader(raw)
	}
	end(f.t, call(f.t.Context(), f.name, f.admin, f.token, method, path, r, out))
}

func (f *Fake) Reset() int64 {
	var out struct {
		Epoch int64 `json:"epoch"`
	}
	f.do(http.MethodPost, "/_rq/reset", nil, &out)
	return out.Epoch
}

func (f *Fake) Script(doc any) {
	var raw []byte
	switch d := doc.(type) {
	case []byte:
		raw = d
	case json.RawMessage:
		raw = d
	default:
		var err error
		if raw, err = json.Marshal(doc); err != nil {
			misuse(f.t, "the script is not valid JSON: %v", err)
		}
	}
	status, body, fl := roundTrip(f.t.Context(), f.name, f.admin, f.token, http.MethodPut, "/_rq/script", bytes.NewReader(raw))
	end(f.t, fl)
	switch {
	case status == http.StatusUnprocessableEntity:
		var out struct {
			Errors []struct {
				Path    string `json:"path"`
				Message string `json:"message"`
			} `json:"errors"`
		}
		_ = json.Unmarshal(body, &out)
		for _, e := range out.Errors {
			f.t.Detail("%s: %s", e.Path, e.Message)
		}
		f.t.Error(rqkit.MsgFakeScriptInvalid, rqkit.P{"fake": f.name})
	case status < 200 || status > 299:
		end(f.t, unreachable(f.name, fmt.Sprintf("PUT /_rq/script answered %d", status)))
	}
}

func (f *Fake) Counters() map[string]any {
	out := map[string]any{}
	f.do(http.MethodGet, "/_rq/counters", nil, &out)
	return out
}

func (f *Fake) Control(action string, args map[string]any) map[string]any {
	body := map[string]any{}
	for k, v := range args {
		body[k] = v
	}
	body["action"] = action
	status, raw, fl := roundTrip(f.t.Context(), f.name, f.admin, f.token, http.MethodPost, "/_rq/control", mustReader(f.t, body))
	end(f.t, fl)
	if status < 200 || status > 299 {
		misuse(f.t, "%s: control action %q answered %d: %s", f.name, action, status, strings.TrimSpace(string(raw)))
	}
	out := map[string]any{}
	if err := json.Unmarshal(raw, &out); err != nil {
		end(f.t, unreachable(f.name, "POST /_rq/control answered something that is not a JSON object"))
	}
	return out
}

func mustReader(t *rqkit.T, v any) io.Reader {
	raw, err := json.Marshal(v)
	if err != nil {
		misuse(t, "the body is not valid JSON: %v", err)
	}
	return bytes.NewReader(raw)
}

func (f *Fake) NowMs() int64 {
	var out struct {
		NowMs int64 `json:"now_ms"`
	}
	f.do(http.MethodGet, "/_rq/now", nil, &out)
	return out.NowMs
}

type Request struct {
	Method        string
	Path          string
	Query         string
	Headers       map[string][]string
	Body          any
	BodyB64       string
	BodySHA256    string
	BodyTruncated bool
}

type Response struct {
	Status      int
	FirstByteMs *int64
	EndMs       *int64
	Bytes       int64
	Done        bool
	Scenario    *string
	Step        *int
}

type Entry struct {
	Seq      int64
	TMs      int64
	At       string
	Remote   string
	Request  Request
	Auth     string
	Response Response
	Extra    map[string]any
}

type wireEntry struct {
	Seq     int64  `json:"seq"`
	TMs     int64  `json:"t_ms"`
	At      string `json:"at"`
	Remote  string `json:"remote"`
	Request struct {
		Method        string              `json:"method"`
		Path          string              `json:"path"`
		Query         string              `json:"query"`
		Headers       map[string][]string `json:"headers"`
		Body          any                 `json:"body"`
		BodyB64       string              `json:"body_b64"`
		BodySHA256    string              `json:"body_sha256"`
		BodyTruncated bool                `json:"body_truncated"`
	} `json:"request"`
	Auth     *string `json:"auth"`
	Response struct {
		Status      int     `json:"status"`
		FirstByteMs *int64  `json:"first_byte_ms"`
		EndMs       *int64  `json:"end_ms"`
		Bytes       int64   `json:"bytes"`
		Done        bool    `json:"done"`
		Scenario    *string `json:"scenario"`
		Step        *int    `json:"step"`
	} `json:"response"`
	Extra map[string]any `json:"extra"`
}

func (w wireEntry) entry() Entry {
	e := Entry{
		Seq: w.Seq, TMs: w.TMs, At: w.At, Remote: w.Remote, Extra: w.Extra,
		Request: Request{
			Method: w.Request.Method, Path: w.Request.Path, Query: w.Request.Query, Headers: w.Request.Headers,
			Body: w.Request.Body, BodyB64: w.Request.BodyB64, BodySHA256: w.Request.BodySHA256, BodyTruncated: w.Request.BodyTruncated,
		},
		Response: Response{
			Status: w.Response.Status, FirstByteMs: w.Response.FirstByteMs, EndMs: w.Response.EndMs, Bytes: w.Response.Bytes,
			Done: w.Response.Done, Scenario: w.Response.Scenario, Step: w.Response.Step,
		},
	}
	if w.Auth != nil {
		e.Auth = *w.Auth
	}
	if e.Extra == nil {
		e.Extra = map[string]any{}
	}
	return e
}

func (f *Fake) Requests(after int64) []Entry {
	return f.RequestsWait(after, 0)
}

func (f *Fake) RequestsWait(after int64, waitDone time.Duration) []Entry {
	var all []Entry
	for {
		q := url.Values{"after": {strconv.FormatInt(after, 10)}}
		if waitDone > 0 {
			q.Set("wait_done_ms", strconv.FormatInt(waitDone.Milliseconds(), 10))
		}
		var page struct {
			Next     int64       `json:"next"`
			Dropped  int64       `json:"dropped"`
			Requests []wireEntry `json:"requests"`
		}
		f.do(http.MethodGet, "/_rq/requests?"+q.Encode(), nil, &page)
		if page.Dropped > 0 {
			f.t.Error(rqkit.MsgFakeLogDropped, rqkit.P{"fake": f.name, "dropped": int(page.Dropped)})
		}
		if len(page.Requests) == 0 {
			return all
		}
		for _, w := range page.Requests {
			all = append(all, w.entry())
		}
		after = page.Next
	}
}

type version struct {
	major, minor, patch int
	pre                 string
}

func parseVersion(s string) (version, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	core, pre, _ := strings.Cut(s, "-")
	core, _, _ = strings.Cut(core, "+")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return version{}, false
	}
	var n [3]int
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 {
			return version{}, false
		}
		n[i] = v
	}
	return version{n[0], n[1], n[2], pre}, true
}

func (a version) less(b version) bool {
	for _, p := range [][2]int{{a.major, b.major}, {a.minor, b.minor}, {a.patch, b.patch}} {
		if p[0] != p[1] {
			return p[0] < p[1]
		}
	}
	return a.pre != "" && b.pre == ""
}
