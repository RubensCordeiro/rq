package fakeserver

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	bodyCut          = 256 << 10
	defaultListLimit = 1000
	maxListLimit     = 10000
	maxWaitDoneMS    = 30000
)

var (
	maxEntries   = 10000
	maxBodyBytes = 16 << 20
)

const (
	modeJSON   = "json"
	modeNDJSON = "ndjson"
	modeForm   = "form"
	modeNone   = "none"
	modeText   = "text"
	modeBinary = "binary"
)

type entry struct {
	seq         int64
	tMS         int64
	at          time.Time
	remote      string
	method      string
	path        string
	query       string
	headers     map[string][]string
	contentType string
	raw         []byte
	bodySHA     string
	truncated   bool
	bodyRead    bool
	gone        bool
	mode        string
	auth        *string
	status      int
	firstByteMS *int64
	endMS       *int64
	bytes       int64
	done        bool
	scenario    *string
	step        *int
	extra       map[string]any
}

type requestLog struct {
	fake    string
	started time.Time

	mu      sync.Mutex
	entries []*entry
	seq     int64
	dropped int64
	stored  int
	epoch   int64
	changed chan struct{}
}

func newRequestLog(fake string, started time.Time) *requestLog {
	return &requestLog{fake: fake, started: started, changed: make(chan struct{})}
}

func (l *requestLog) nowMS() int64 { return time.Since(l.started).Milliseconds() }

func (l *requestLog) notify() {
	close(l.changed)
	l.changed = make(chan struct{})
}

func (l *requestLog) reset() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, e := range l.entries {
		e.gone = true
	}
	l.entries = nil
	l.dropped = 0
	l.stored = 0
	l.epoch++
	l.notify()
	return l.epoch
}

func (l *requestLog) dropOldestLocked() {
	e := l.entries[0]
	e.gone = true
	l.stored -= len(e.raw)
	l.entries[0] = nil
	l.entries = l.entries[1:]
	l.dropped++
}

type Log struct {
	l *requestLog
	e *entry
}

type logKey struct{}

func LogOf(r *http.Request) *Log {
	if lg, ok := r.Context().Value(logKey{}).(*Log); ok {
		return lg
	}
	return &Log{}
}

func (g *Log) edit(f func(e *entry)) {
	if g == nil || g.e == nil {
		return
	}
	g.l.mu.Lock()
	defer g.l.mu.Unlock()
	f(g.e)
}

func (g *Log) Auth(state string) { g.edit(func(e *entry) { e.auth = &state }) }

func (g *Log) Scenario(id string) { g.edit(func(e *entry) { e.scenario = &id }) }

func (g *Log) Step(n int) { g.edit(func(e *entry) { e.step = &n }) }

func (g *Log) Extra(key string, value any) {
	g.edit(func(e *entry) {
		if e.extra == nil {
			e.extra = map[string]any{}
		}
		e.extra[key] = value
	})
}

func (g *Log) BodyParse(mode string) { g.edit(func(e *entry) { e.mode = mode }) }

func (l *requestLog) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e := l.open(r)
		rec := &logRecorder{ResponseWriter: w, l: l, e: e}
		defer l.finish(e, rec)

		tee := &teeBody{ReadCloser: r.Body, hash: sha256.New()}
		r.Body = tee
		ctx := context.WithValue(r.Context(), logKey{}, &Log{l: l, e: e})
		next.ServeHTTP(rec, r.WithContext(ctx))
		_, _ = io.Copy(io.Discard, tee)
		l.setBody(e, tee)
	})
}

func (l *requestLog) open(r *http.Request) *entry {
	headers := map[string][]string{}
	for name, values := range r.Header {
		lower := strings.ToLower(name)
		switch lower {
		case "authorization", "x-api-key", "cookie", "set-cookie":
			redacted := make([]string, len(values))
			for i := range redacted {
				redacted[i] = "<redacted>"
			}
			headers[lower] = redacted
		default:
			headers[lower] = append([]string(nil), values...)
		}
	}
	if r.Host != "" {
		headers["host"] = []string{r.Host}
	}
	remote, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		remote = r.RemoteAddr
	}
	e := &entry{
		tMS:         l.nowMS(),
		at:          time.Now().UTC(),
		remote:      remote,
		method:      r.Method,
		path:        r.URL.Path,
		query:       r.URL.RawQuery,
		headers:     headers,
		contentType: r.Header.Get("Content-Type"),
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seq++
	e.seq = l.seq
	l.entries = append(l.entries, e)
	if len(l.entries) > maxEntries {
		l.dropOldestLocked()
	}
	l.notify()
	return e
}

type teeBody struct {
	io.ReadCloser
	hash hash.Hash
	kept []byte
}

func (t *teeBody) Read(p []byte) (int, error) {
	n, err := t.ReadCloser.Read(p)
	if n > 0 {
		t.hash.Write(p[:n])
		if room := bodyCut + 1 - len(t.kept); room > 0 {
			t.kept = append(t.kept, p[:min(n, room)]...)
		}
	}
	return n, err
}

func (l *requestLog) setBody(e *entry, t *teeBody) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e.bodySHA = hex.EncodeToString(t.hash.Sum(nil))
	raw := t.kept
	if len(raw) > bodyCut {
		e.truncated = true
		raw = raw[:bodyCut]
	}
	e.raw = raw
	e.bodyRead = true
	if e.gone {
		return
	}
	l.stored += len(raw)
	for l.stored > maxBodyBytes && len(l.entries) > 1 {
		l.dropOldestLocked()
	}
}

func (l *requestLog) finish(e *entry, rec *logRecorder) {
	l.mu.Lock()
	defer l.mu.Unlock()
	end := l.nowMS()
	e.endMS = &end
	e.done = true
	e.status = rec.status
	if e.status == 0 && !rec.hijacked {
		e.status = http.StatusOK
	}
	e.bytes = rec.bytes
	l.notify()
}

type logRecorder struct {
	http.ResponseWriter
	l        *requestLog
	e        *entry
	status   int
	bytes    int64
	hijacked bool
}

func (r *logRecorder) markFirstByte() {
	r.l.mu.Lock()
	defer r.l.mu.Unlock()
	if r.e.firstByteMS == nil {
		t := r.l.nowMS()
		r.e.firstByteMS = &t
	}
	r.e.status = r.status
	r.l.notify()
}

func (r *logRecorder) WriteHeader(code int) {
	if code >= 100 && code < 200 && code != http.StatusSwitchingProtocols {
		r.ResponseWriter.WriteHeader(code)
		return
	}
	if r.status == 0 {
		r.status = code
		r.markFirstByte()
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *logRecorder) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
		r.markFirstByte()
	}
	n, err := r.ResponseWriter.Write(p)
	r.bytes += int64(n)
	return n, err
}

func (r *logRecorder) Flush() {
	if r.status == 0 {
		r.status = http.StatusOK
		r.markFirstByte()
	}
	_ = http.NewResponseController(r.ResponseWriter).Flush()
}

func (r *logRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(r.ResponseWriter).Hijack()
	if err == nil {
		r.hijacked = true
	}
	return conn, rw, err
}

func (r *logRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (l *requestLog) handle(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	after, err1 := intParam(q, "after", 0, 0, 1<<62)
	limit, err2 := intParam(q, "limit", defaultListLimit, 1, maxListLimit)
	waitMS, err3 := intParam(q, "wait_done_ms", 0, 0, maxWaitDoneMS)
	if err := errors.Join(err1, err2, err3); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	deadline := time.NewTimer(time.Duration(waitMS) * time.Millisecond)
	defer deadline.Stop()
	for {
		l.mu.Lock()
		listed := l.listLocked(after, int(limit))
		open := false
		for _, e := range listed {
			open = open || !e.done
		}
		if !open || waitMS == 0 {
			snap := l.snapshotLocked(listed, after)
			l.mu.Unlock()
			writeJSON(w, http.StatusOK, snap.view(l.fake))
			return
		}
		changed := l.changed
		l.mu.Unlock()
		select {
		case <-changed:
		case <-deadline.C:
			waitMS = 0
		case <-r.Context().Done():
			return
		}
	}
}

func intParam(q url.Values, name string, fallback, lo, hi int64) (int64, error) {
	raw := q.Get(name)
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return 0, errors.New(name + " must be a whole number, 0 or more")
	}
	return min(max(n, lo), hi), nil
}

func (l *requestLog) listLocked(after int64, limit int) []*entry {
	i := sort.Search(len(l.entries), func(i int) bool { return l.entries[i].seq > after })
	rest := l.entries[i:]
	if len(rest) > limit {
		rest = rest[:limit]
	}
	return rest
}

type bodyView struct {
	Body          any    `json:"body,omitempty"`
	BodyB64       string `json:"body_b64,omitempty"`
	BodySHA256    string `json:"body_sha256"`
	BodyTruncated bool   `json:"body_truncated"`
}

type requestView struct {
	Method  string              `json:"method"`
	Path    string              `json:"path"`
	Query   string              `json:"query"`
	Headers map[string][]string `json:"headers"`
	bodyView
}

type responseView struct {
	Status      int     `json:"status"`
	FirstByteMS *int64  `json:"first_byte_ms"`
	EndMS       *int64  `json:"end_ms"`
	Bytes       int64   `json:"bytes"`
	Done        bool    `json:"done"`
	Scenario    *string `json:"scenario"`
	Step        *int    `json:"step"`
}

type entryView struct {
	Seq      int64          `json:"seq"`
	TMS      int64          `json:"t_ms"`
	At       string         `json:"at"`
	Fake     string         `json:"fake"`
	Remote   string         `json:"remote"`
	Request  requestView    `json:"request"`
	Auth     *string        `json:"auth"`
	Response responseView   `json:"response"`
	Extra    map[string]any `json:"extra"`
}

type snapshot struct {
	entries []entry
	after   int64
	epoch   int64
	nowMS   int64
	dropped int64
}

func (l *requestLog) snapshotLocked(listed []*entry, after int64) snapshot {
	snap := snapshot{after: after, epoch: l.epoch, nowMS: l.nowMS(), dropped: l.dropped, entries: make([]entry, len(listed))}
	for i, e := range listed {
		c := *e
		c.extra = make(map[string]any, len(e.extra))
		for k, v := range e.extra {
			c.extra[k] = v
		}
		snap.entries[i] = c
	}
	return snap
}

func (s snapshot) view(fake string) map[string]any {
	views := make([]entryView, 0, len(s.entries))
	next := s.after
	for i := range s.entries {
		e := &s.entries[i]
		views = append(views, entryView{
			Seq: e.seq, TMS: e.tMS, At: e.at.Format("2006-01-02T15:04:05.000000Z"),
			Fake: fake, Remote: e.remote,
			Request: requestView{
				Method: e.method, Path: e.path, Query: e.query, Headers: e.headers,
				bodyView: e.bodyView(),
			},
			Auth: e.auth,
			Response: responseView{
				Status: e.status, FirstByteMS: e.firstByteMS, EndMS: e.endMS, Bytes: e.bytes,
				Done: e.done, Scenario: e.scenario, Step: e.step,
			},
			Extra: e.extra,
		})
		next = e.seq
	}
	return map[string]any{
		"epoch": s.epoch, "now_ms": s.nowMS, "next": next, "dropped": s.dropped, "requests": views,
	}
}

func (e *entry) bodyView() bodyView {
	v := bodyView{BodySHA256: e.bodySHA, BodyTruncated: e.truncated}
	if !e.bodyRead || e.mode == modeNone {
		return v
	}
	body, ok := parseBody(e.raw, e.contentType, e.mode, e.truncated)
	if ok {
		v.Body = body
	} else {
		v.BodyB64 = base64.StdEncoding.EncodeToString(e.raw)
	}
	return v
}

func parseBody(raw []byte, contentType, mode string, truncated bool) (any, bool) {
	if mode == "" {
		mediaType, _, _ := mime.ParseMediaType(contentType)
		switch {
		case mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"):
			mode = modeJSON
		case mediaType == "application/x-ndjson" || mediaType == "application/ndjson" || mediaType == "application/jsonl":
			mode = modeNDJSON
		case mediaType == "application/x-www-form-urlencoded":
			mode = modeText
		case strings.HasPrefix(mediaType, "text/"):
			mode = modeText
		case len(raw) == 0:
			mode = modeText
		default:
			mode = modeBinary
		}
	}
	switch mode {
	case modeJSON:
		var v any
		if json.Unmarshal(raw, &v) == nil && v != nil {
			return v, true
		}
		return asText(raw, truncated)
	case modeNDJSON:
		var lines []any
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			var v any
			if json.Unmarshal([]byte(line), &v) != nil {
				v = line
			}
			lines = append(lines, v)
		}
		if lines == nil {
			lines = []any{}
		}
		return lines, true
	case modeForm:
		values, err := url.ParseQuery(string(raw))
		if err != nil {
			return asText(raw, truncated)
		}
		return values, true
	case modeBinary:
		return nil, false
	default:
		return asText(raw, truncated)
	}
}

func asText(raw []byte, truncated bool) (any, bool) {
	if truncated {
		for cut := 1; cut < utf8.UTFMax && cut <= len(raw) && !utf8.Valid(raw); cut++ {
			if utf8.Valid(raw[:len(raw)-cut]) {
				raw = raw[:len(raw)-cut]
			}
		}
	}
	if utf8.Valid(raw) {
		return string(raw), true
	}
	return nil, false
}
