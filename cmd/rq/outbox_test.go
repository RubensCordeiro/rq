package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	return c.h.run(append([]string{"test", "--server", c.site.URL}, args...)...)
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

	if code != 0 || !strings.Contains(c.h.stdout.String(), "Saved in the outbox (site not reachable). Run rq submit when the site is back.") {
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

	if code := c.test(); code != 0 || !strings.Contains(c.h.stdout.String(), "missing or revoked") {
		t.Fatalf("exit %d:\n%s", code, c.h.stdout.String())
	}
	if code := c.submit(); code != 1 || len(c.outbox()) != 1 {
		t.Fatalf("submit exit %d outbox %v", code, c.outbox())
	}
}

func TestA422KeepsTheFilePrintsTheReasonAndSubmitExitsTwo(t *testing.T) {
	c := newOutboxCase(t)
	c.site.respond = func(int, []byte) (int, string) {
		return 422, `{"error":"unknown challenge version, update rq and your Quest kit"}`
	}
	c.login()

	if code := c.test(); code != 0 || !strings.Contains(c.h.stdout.String(), "unknown challenge version, update rq and your Quest kit") {
		t.Fatalf("exit %d:\n%s", code, c.h.stdout.String())
	}
	if code := c.submit(); code != 2 || len(c.outbox()) != 1 {
		t.Fatalf("submit exit %d outbox %v", code, c.outbox())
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
