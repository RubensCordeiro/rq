package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

const clearedReply = `{"attempt_id":41,"duplicate":false,"status":"pass","quest":{"id":"fixture/hello-counter","state":"cleared"},"xp":{"awarded":110,"total":110},"stages_passed":["S1","S2"],"debriefs":[]}`

type resultsSite struct {
	*httptest.Server
	mu      sync.Mutex
	bodies  [][]byte
	headers []http.Header
	respond func(n int, body []byte) (int, string)

	retryAfter string
}

func newResultsSite(t *testing.T) *resultsSite {
	t.Helper()
	s := &resultsSite{respond: func(int, []byte) (int, string) { return 200, clearedReply }}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer good" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"unauthorized"}`)
			return
		}
		if r.URL.Path == "/api/v1/me" {
			_, _ = io.WriteString(w, `{"player":{"email_address":"fixture@example.com"},"token":{"label":"laptop"}}`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.bodies = append(s.bodies, body)
		s.headers = append(s.headers, r.Header.Clone())
		n := len(s.bodies)
		respond := s.respond
		s.mu.Unlock()
		code, reply := respond(n, body)
		if code != 200 && s.retryAfter != "" {
			w.Header().Set("Retry-After", s.retryAfter)
		}
		w.WriteHeader(code)
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *resultsSite) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.bodies)
}

type outboxCase struct {
	h    *harness
	repo string
	eng  *stacktest.Fake
	site *resultsSite
}

func newOutboxCase(t *testing.T) outboxCase {
	t.Helper()
	h, repo, eng := testQuest(t)
	testerByStage(t, eng, bothPass())
	return outboxCase{h: h, repo: repo, eng: eng, site: newResultsSite(t)}
}

func (c outboxCase) login() { c.h.login(c.site.URL, "good") }

func (c outboxCase) test(args ...string) int {
	return c.h.run(append([]string{"test", "--all", "--server", c.site.URL}, args...)...)
}

func (c outboxCase) submit(args ...string) int {
	return c.h.run(append([]string{"submit", "--server", c.site.URL}, args...)...)
}

func (c outboxCase) outbox() []string {
	files, _ := filepath.Glob(filepath.Join(c.repo, ".rq", "outbox", "*.json"))
	return files
}

func (c outboxCase) runFiles() []string {
	files, _ := filepath.Glob(filepath.Join(c.repo, ".rq", "run", "*", "results.json"))
	return files
}

func TestAPassingRunIsSentAndTheOutboxCopyIsRemoved(t *testing.T) {
	c := newOutboxCase(t)
	c.login()

	code := c.test()

	if code != 0 || !strings.Contains(c.h.stdout.String(), "Quest cleared. 110 XP.\n") {
		t.Fatalf("exit %d:\n%s%s", code, c.h.stdout.String(), c.h.stderr.String())
	}
	if c.site.count() != 1 || len(c.outbox()) != 0 {
		t.Fatalf("requests %d outbox %v", c.site.count(), c.outbox())
	}
}

func TestTheSiteReceivesTheBytesOfResultsJSONAndTheHeaders(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	c.test()

	want, err := os.ReadFile(c.runFiles()[0])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(c.site.bodies[0], want) {
		t.Fatalf("body differs from results.json")
	}
	h := c.site.headers[0]
	if h.Get("Content-Type") != "application/json" || h.Get("Authorization") != "Bearer good" || h.Get("User-Agent") != "rq/1.2.3" {
		t.Fatalf("headers %v", h)
	}
}

func TestAFailingRunIsSentAndPrintsTheStatus(t *testing.T) {
	c := newOutboxCase(t)
	runs := bothPass()
	bad := stagePart("S1", results.Fail, failReq("S1.R1", "GET /health returned 404, expected 200", ""))
	bad.Stages[0].Requirements[0].Params = map[string]any{"method": "GET", "path": "/health", "got": 404, "want": 200}
	runs["S1"] = stageRun{&bad, 1}
	testerByStage(t, c.eng, runs)
	c.site.respond = func(int, []byte) (int, string) {
		return 200, `{"attempt_id":2,"duplicate":false,"status":"fail","quest":{"id":"fixture/hello-counter","state":"in_progress"},"xp":{"awarded":0,"total":0}}`
	}
	c.login()

	code := c.test()

	if code != 1 || !strings.Contains(c.h.stdout.String(), "Result sent: fail. 0 XP.\n") || len(c.outbox()) != 0 {
		t.Fatalf("exit %d outbox %v:\n%s", code, c.outbox(), c.h.stdout.String())
	}
}

func TestAnErrorRunIsNotQueuedAndSubmitRefusesItsFile(t *testing.T) {
	c := newOutboxCase(t)
	runs := bothPass()
	delete(runs, "S2")
	testerByStage(t, c.eng, runs)
	c.login()

	code := c.test()

	if code != 2 || len(c.outbox()) != 0 || c.site.count() != 0 {
		t.Fatalf("exit %d outbox %v requests %d", code, c.outbox(), c.site.count())
	}
	if code := c.submit(c.runFiles()[0]); code != 2 || c.site.count() != 0 {
		t.Fatalf("submit exit %d requests %d:\n%s", code, c.site.count(), c.h.stderr.String())
	}
	if !strings.Contains(c.h.stderr.String(), "error") {
		t.Fatalf("stderr %q", c.h.stderr.String())
	}
}

func TestWithoutATokenTheFileStaysAndSubmitExitsOne(t *testing.T) {
	c := newOutboxCase(t)

	code := c.test()

	if code != 0 || !strings.Contains(c.h.stdout.String(), "Not logged in. Run rq login, then rq submit.") {
		t.Fatalf("exit %d:\n%s%s", code, c.h.stdout.String(), c.h.stderr.String())
	}
	if len(c.outbox()) != 1 || c.site.count() != 0 {
		t.Fatalf("outbox %v requests %d", c.outbox(), c.site.count())
	}
	if code := c.submit(); code != 1 || len(c.outbox()) != 1 {
		t.Fatalf("submit exit %d", code)
	}
}

func TestWithTheSiteDownTheFileStaysAndSubmitExitsThree(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	c.site.Close()

	code := c.test()

	if code != 0 || !strings.Contains(c.h.stdout.String(), savedLine) {
		t.Fatalf("exit %d:\n%s%s", code, c.h.stdout.String(), c.h.stderr.String())
	}
	if len(c.outbox()) != 1 {
		t.Fatalf("outbox %v", c.outbox())
	}
	if code := c.submit(); code != 3 || len(c.outbox()) != 1 {
		t.Fatalf("submit exit %d", code)
	}
}

func TestAnAnswerOfServiceTroubleCountsAsTheSiteBeingDown(t *testing.T) {
	for _, status := range []int{429, 500, 502, 503, 504} {
		c := newOutboxCase(t)
		c.site.respond = func(int, []byte) (int, string) { return status, "" }
		c.login()
		c.test()
		if code := c.submit(); code != 3 || len(c.outbox()) != 1 {
			t.Fatalf("status %d: submit exit %d outbox %v", status, code, c.outbox())
		}
	}
}

func TestARevokedTokenKeepsTheFileAndSubmitExitsOne(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	c.site.respond = func(int, []byte) (int, string) { return 401, `{"error":"unauthorized"}` }

	if code := c.test(); code != 0 || !strings.Contains(c.h.stdout.String(), "the token was revoked") {
		t.Fatalf("exit %d:\n%s", code, c.h.stdout.String())
	}
	if code := c.submit(); code != 1 || len(c.outbox()) != 1 {
		t.Fatalf("submit exit %d outbox %v", code, c.outbox())
	}
}

func TestAnUnknownVersionTellsThePlayerToUpdateAndRqTestKeepsItsExitCode(t *testing.T) {
	c := newOutboxCase(t)
	c.site.respond = func(int, []byte) (int, string) {
		return 422, `{"error":"update rq and your Quest kit"}`
	}
	c.login()

	code := c.test()

	if code != 0 || !strings.Contains(c.h.stdout.String(), "Update rq and your Quest kit.\n") || len(c.outbox()) != 0 {
		t.Fatalf("exit %d outbox %v:\n%s", code, c.outbox(), c.h.stdout.String())
	}
}

func TestADuplicateAnswerRemovesTheCopyAndPrintsTheSameLine(t *testing.T) {
	c := newOutboxCase(t)
	c.site.respond = func(int, []byte) (int, string) {
		return 200, strings.Replace(clearedReply, `"duplicate":false`, `"duplicate":true`, 1)
	}
	c.login()

	code := c.test()

	if code != 0 || !strings.Contains(c.h.stdout.String(), "Quest cleared. 110 XP.\n") || len(c.outbox()) != 0 {
		t.Fatalf("exit %d outbox %v:\n%s", code, c.outbox(), c.h.stdout.String())
	}
}

func startedAtOf(t *testing.T, body []byte) string {
	t.Helper()
	var f results.File
	if err := json.Unmarshal(body, &f); err != nil {
		t.Fatal(err)
	}
	return f.Meta.StartedAt
}

func TestTwoFilesAreSentOldestStartedAtFirst(t *testing.T) {
	c := newOutboxCase(t)
	base := c.h.env.Now()
	c.h.env.Now = func() time.Time { return base.Add(time.Hour) }
	c.test()
	c.h.env.Now = func() time.Time { return base }
	c.test()
	if len(c.outbox()) != 2 {
		t.Fatalf("outbox %v", c.outbox())
	}
	c.login()

	if code := c.submit(); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, c.h.stdout.String(), c.h.stderr.String())
	}

	if c.site.count() != 2 || startedAtOf(t, c.site.bodies[0]) >= startedAtOf(t, c.site.bodies[1]) || len(c.outbox()) != 0 {
		t.Fatalf("order %s then %s", startedAtOf(t, c.site.bodies[0]), startedAtOf(t, c.site.bodies[1]))
	}
}

func TestSubmitWithAnEmptyOutboxSaysThereIsNothingToSend(t *testing.T) {
	c := newOutboxCase(t)
	c.login()

	code := c.submit()

	if code != 0 || c.h.stdout.String() != "Nothing to send.\n" || c.site.count() != 0 {
		t.Fatalf("exit %d:\n%s", code, c.h.stdout.String())
	}
}

func TestNoSubmitQueuesTheRunAndSendsNothing(t *testing.T) {
	c := newOutboxCase(t)
	c.login()

	code := c.test("--no-submit")

	if code != 0 || len(c.outbox()) != 1 || c.site.count() != 0 {
		t.Fatalf("exit %d outbox %v requests %d", code, c.outbox(), c.site.count())
	}
}

func TestSubmitByNonceSendsASentRunAgain(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	c.test()
	nonce := filepath.Base(filepath.Dir(c.runFiles()[0]))

	code := c.submit(nonce)

	if code != 0 || c.site.count() != 2 || !strings.Contains(c.h.stdout.String(), "Quest cleared. 110 XP.") || len(c.outbox()) != 0 {
		t.Fatalf("exit %d requests %d:\n%s%s", code, c.site.count(), c.h.stdout.String(), c.h.stderr.String())
	}
	if !bytes.Equal(c.site.bodies[0], c.site.bodies[1]) {
		t.Fatal("the second send changed the bytes")
	}
}

func TestAFileThatFailsValidationIsNotSentAndSubmitExitsTwo(t *testing.T) {
	c := newOutboxCase(t)
	c.test()
	file := c.outbox()[0]
	f, err := results.Read(file)
	if err != nil {
		t.Fatal(err)
	}
	f.Stages[0].Requirements[0].Status = results.Fail
	f.Stages[0].Requirements[0].Code = "no.such.code"
	if err := results.Write(file, f); err != nil {
		t.Fatal(err)
	}
	c.login()

	code := c.submit()

	if code != 2 || c.site.count() != 0 || len(c.outbox()) != 1 {
		t.Fatalf("exit %d requests %d:\n%s%s", code, c.site.count(), c.h.stdout.String(), c.h.stderr.String())
	}
}

func (c outboxCase) queued() string {
	c.h.t.Helper()
	c.test("--no-submit")
	files := c.outbox()
	if len(files) != 1 {
		c.h.t.Fatalf("outbox %v", files)
	}
	return files[0]
}

func answers(codes ...int) func(int, []byte) (int, string) {
	return func(n int, _ []byte) (int, string) {
		if n <= len(codes) {
			return codes[n-1], ""
		}
		return 200, clearedReply
	}
}

func TestA503Then200SendsTheFileWithinOneFlush(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	c.queued()
	c.site.respond = answers(503)

	code := c.submit()

	if code != 0 || c.site.count() != 2 || len(c.outbox()) != 0 || !strings.Contains(c.h.stdout.String(), "Quest cleared. 110 XP.") {
		t.Fatalf("exit %d requests %d outbox %v:\n%s", code, c.site.count(), c.outbox(), c.h.stdout.String())
	}
}

const savedLine = "Saved in the outbox. Run rq submit when the site is back.\n"

func TestThree503sKeepTheFileAndSubmitExitsThree(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	c.queued()
	c.site.respond = answers(503, 503, 503)

	code := c.submit()

	if code != 3 || c.site.count() != 3 || len(c.outbox()) != 1 || c.h.stdout.String() != savedLine {
		t.Fatalf("exit %d requests %d outbox %v:\n%s", code, c.site.count(), c.outbox(), c.h.stdout.String())
	}
	if !slices.Equal(c.h.waits, []time.Duration{time.Second, 3 * time.Second}) {
		t.Fatalf("waits %v", c.h.waits)
	}
}

type scriptedSite struct {
	Server
	sends  [][]byte
	script []scriptedSend
}

type scriptedSend struct {
	reply submitReply
	err   error
}

func (s *scriptedSite) SubmitResult(_ context.Context, _ string, body []byte) (submitReply, error) {
	s.sends = append(s.sends, body)
	if n := len(s.sends); n <= len(s.script) {
		return s.script[n-1].reply, s.script[n-1].err
	}
	return submitReply{Code: 200}, nil
}

func (c outboxCase) use(s *scriptedSite) {
	c.h.env.API = func(*url.URL) Server { return s }
}

func TestARefusedConnectionIsRetriedWithJitteredWaits(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	c.queued()
	down := scriptedSend{err: errSiteUnreachable}
	site := &scriptedSite{script: []scriptedSend{down, down, down}}
	c.use(site)
	c.h.env.Jitter = func() float64 { return 0.5 }

	code := c.submit()

	if code != 3 || len(site.sends) != 3 || len(c.outbox()) != 1 {
		t.Fatalf("exit %d sends %d outbox %v", code, len(site.sends), c.outbox())
	}
	if !slices.Equal(c.h.waits, []time.Duration{1100 * time.Millisecond, 3300 * time.Millisecond}) {
		t.Fatalf("waits %v", c.h.waits)
	}
}

func TestA429WithRetryAfterWaitsThatLong(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	c.queued()
	c.site.respond = answers(429)
	c.site.retryAfter = "2"

	code := c.submit()

	if code != 0 || c.site.count() != 2 || !slices.Equal(c.h.waits, []time.Duration{2 * time.Second}) {
		t.Fatalf("exit %d requests %d waits %v:\n%s", code, c.site.count(), c.h.waits, c.h.stdout.String())
	}
}

func TestA500WaitsAsRetryAfterSaysButNeverOver30Seconds(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	c.queued()
	c.site.respond = answers(500, 500, 500)
	c.site.retryAfter = "3600"

	code := c.submit()

	if code != 3 || len(c.outbox()) != 1 || !slices.Equal(c.h.waits, []time.Duration{30 * time.Second, 30 * time.Second}) {
		t.Fatalf("exit %d outbox %v waits %v", code, c.outbox(), c.h.waits)
	}
}

func (c outboxCase) rejected(name string) string {
	return filepath.Join(c.repo, ".rq", "outbox", "rejected", name)
}

func readString(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestA422MovesTheFileWritesTheReasonAndStillSendsTheNextOne(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	base := c.h.env.Now()
	first := c.queued()
	c.h.env.Now = func() time.Time { return base.Add(time.Hour) }
	c.test("--no-submit")
	want := readString(t, first)
	nonce := strings.TrimSuffix(filepath.Base(first), ".json")
	c.site.respond = func(n int, _ []byte) (int, string) {
		if n == 1 {
			return 422, `{"error":"This Challenge was retired"}`
		}
		return 200, clearedReply
	}

	code := c.submit()

	out := c.h.stdout.String()
	if code != 2 || c.site.count() != 2 || len(c.outbox()) != 0 || len(c.h.waits) != 0 {
		t.Fatalf("exit %d requests %d outbox %v waits %v:\n%s", code, c.site.count(), c.outbox(), c.h.waits, out)
	}
	if !strings.Contains(out, "This Challenge was retired") || !strings.Contains(out, "Quest cleared. 110 XP.") {
		t.Fatalf("stdout:\n%s", out)
	}
	if got := readString(t, c.rejected(nonce+".json")); got != want {
		t.Fatal("the rejected copy changed")
	}
	if got := readString(t, c.rejected(nonce+".reason.txt")); got != "This Challenge was retired" {
		t.Fatalf("reason %q", got)
	}
}

func TestALongReasonFromAnyOther4xxIsCutTo2KB(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	nonce := strings.TrimSuffix(filepath.Base(c.queued()), ".json")
	c.site.respond = func(int, []byte) (int, string) {
		return 413, `{"error":"` + strings.Repeat("x", 5000) + `"}`
	}

	code := c.submit()

	if code != 2 || c.site.count() != 1 || len(c.outbox()) != 0 {
		t.Fatalf("exit %d requests %d outbox %v", code, c.site.count(), c.outbox())
	}
	if got := readString(t, c.rejected(nonce+".reason.txt")); got != strings.Repeat("x", 2048) {
		t.Fatalf("reason is %d bytes", len(got))
	}
}

func (c outboxCase) refused() string {
	c.h.t.Helper()
	nonce := strings.TrimSuffix(filepath.Base(c.queued()), ".json")
	c.site.respond = func(int, []byte) (int, string) { return 422, `{"error":"no"}` }
	if code := c.submit(); code != 2 {
		c.h.t.Fatalf("exit %d:\n%s", code, c.h.stdout.String())
	}
	c.site.respond = func(int, []byte) (int, string) { return 200, clearedReply }
	return nonce
}

func TestAFlushDoesNotTouchTheRejectedFolder(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	nonce := c.refused()

	code := c.submit()

	if code != 0 || c.site.count() != 1 || c.h.stdout.String() != "Nothing to send.\n" {
		t.Fatalf("exit %d requests %d:\n%s", code, c.site.count(), c.h.stdout.String())
	}
	c.test()
	if c.site.count() != 2 {
		t.Fatalf("requests %d", c.site.count())
	}
	readString(t, c.rejected(nonce+".json"))
	readString(t, c.rejected(nonce+".reason.txt"))
}

func TestSubmitWithANonceSendsARejectedFileAgainAndRemovesItOnSuccess(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	nonce := c.refused()
	if err := os.RemoveAll(filepath.Join(c.repo, ".rq", "run")); err != nil {
		t.Fatal(err)
	}

	code := c.submit(nonce)

	if code != 0 || c.site.count() != 2 || !bytes.Equal(c.site.bodies[0], c.site.bodies[1]) {
		t.Fatalf("exit %d requests %d:\n%s%s", code, c.site.count(), c.h.stdout.String(), c.h.stderr.String())
	}
	left, _ := os.ReadDir(c.rejected(""))
	if len(left) != 0 || len(c.outbox()) != 0 {
		t.Fatalf("rejected %v outbox %v", left, c.outbox())
	}
}

func TestA401StopsKeepsTheFilesAndSubmitExitsOne(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	c.test("--no-submit")
	c.test("--no-submit")
	c.site.respond = func(int, []byte) (int, string) { return 401, `{"error":"unauthorized"}` }

	code := c.submit()

	if code != 1 || c.site.count() != 1 || len(c.outbox()) != 2 || len(c.h.waits) != 0 {
		t.Fatalf("exit %d requests %d outbox %v waits %v", code, c.site.count(), c.outbox(), c.h.waits)
	}
	if got := c.h.stdout.String(); got != "Not logged in or the token was revoked. Run rq login.\n" {
		t.Fatalf("stdout %q", got)
	}
}

func TestThe51stRunIsNotQueuedAndRqTestWarns(t *testing.T) {
	c := newOutboxCase(t)
	run := readString(t, c.queued())
	for i := range 49 {
		path := filepath.Join(c.repo, ".rq", "outbox", fmt.Sprintf("%032x.json", i))
		if err := os.WriteFile(path, []byte(run), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	code := c.test("--no-submit")

	if code != 0 || !strings.Contains(c.h.stdout.String(), "The outbox is full (50 files). Run rq submit.") {
		t.Fatalf("exit %d:\n%s%s", code, c.h.stdout.String(), c.h.stderr.String())
	}
	if len(c.outbox()) != 50 || len(c.runFiles()) != 2 {
		t.Fatalf("outbox %d runs %d", len(c.outbox()), len(c.runFiles()))
	}
}

func TestALateSendHasTheSameBytes(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	c.queued()
	original := readString(t, c.runFiles()[0])
	base := c.h.env.Now()
	c.h.env.Now = func() time.Time { return base.Add(48 * time.Hour) }
	c.site.respond = answers(503, 503)

	if code := c.submit(); code != 0 || c.site.count() != 3 {
		t.Fatalf("exit %d requests %d", code, c.site.count())
	}

	for _, body := range c.site.bodies {
		if string(body) != original {
			t.Fatal("the bytes changed")
		}
	}
}

func TestSubmittingAnUnqueuedRunWhileTheOutboxIsFullSaysSo(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	run := readString(t, c.queued())
	for i := range 49 {
		path := filepath.Join(c.repo, ".rq", "outbox", fmt.Sprintf("%032x.json", i))
		if err := os.WriteFile(path, []byte(run), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c.test("--no-submit")
	var unqueued string
	for _, p := range c.runFiles() {
		nonce := filepath.Base(filepath.Dir(p))
		if _, err := os.Stat(filepath.Join(c.repo, ".rq", "outbox", nonce+".json")); err != nil {
			unqueued = nonce
		}
	}

	code := c.submit(unqueued)

	if code != 1 || c.site.count() != 0 || !strings.Contains(c.h.stderr.String(), "The outbox is full (50 files). Run rq submit.") {
		t.Fatalf("exit %d requests %d:\n%s", code, c.site.count(), c.h.stderr.String())
	}
}
