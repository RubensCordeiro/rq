package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const sampleProgress = `{
  "player": {"email_address": "fixture@example.com"},
  "xp": {"total": 240},
  "streak": {"enabled": true, "count": 3, "longest": 5, "rest_weeks": 1, "week": {"start": "2026-12-07", "active_days": 1, "goal": 2}},
  "realms": [
    {"id": "workshop", "title": "Workshop", "state": "In progress", "quests_cleared": 1, "quests_required": 5, "xp_earned": 120, "xp_available": 900,
     "quests": [{"id": "workshop/shell-and-scripts", "title": "Shell and Scripts", "state": "In progress", "next_stage": "S3"}]}
  ]
}`

type statusSite struct {
	*httptest.Server
	mu     sync.Mutex
	auth   []string
	status int
	doc    string
}

func newStatusSite(t *testing.T, doc string) *statusSite {
	t.Helper()
	s := &statusSite{doc: doc, status: http.StatusOK}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.auth = append(s.auth, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(s.status)
		_, _ = w.Write([]byte(s.doc))
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *statusSite) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.auth...)
}

func (h *harness) storeToken(server, token string) {
	h.t.Helper()
	u, err := parseServer(server)
	if err != nil {
		h.t.Fatal(err)
	}
	creds := map[string]credential{originOf(u): {Token: token}}
	if err := writeCredentials(h.vars["RQ_CONFIG_DIR"], creds); err != nil {
		h.t.Fatal(err)
	}
}

func TestStatusSendsTheBearerTokenAndPrintsXPStreakWeekAndTheRealmLines(t *testing.T) {
	site := newStatusSite(t, sampleProgress)
	h := newHarness(t)
	h.storeToken(site.URL, "secret-token")

	code := h.run("status", "--server", site.URL, "-v")

	want := "XP: 240\n" +
		"Streak: 3 weeks (longest 5, rest weeks banked 1)\n" +
		"This week: 1 of 2 Active days\n" +
		"Realms in play:\n" +
		"  Workshop: In progress, 1 of 5 Quests cleared, 120 / 900 XP\n" +
		"    workshop/shell-and-scripts (In progress): next Stage S3\n"
	if code != 0 || h.stdout.String() != want {
		t.Fatalf("exit %d stderr %q stdout:\n%s", code, h.stderr.String(), h.stdout.String())
	}
	if got := site.requests(); len(got) != 1 || got[0] != "GET /api/v1/progress Bearer secret-token" {
		t.Fatalf("requests %v", got)
	}
	if strings.Contains(h.stdout.String()+h.stderr.String(), "secret-token") {
		t.Fatal("token leaked")
	}
}

func TestAQuestWithANextStagePrintsItAndOneWithoutDoesNot(t *testing.T) {
	doc := strings.Replace(sampleProgress, `"next_stage": "S3"}`, `"next_stage": null}`, 1)
	site := newStatusSite(t, doc)
	h := newHarness(t)
	h.storeToken(site.URL, "t")

	code := h.run("status", "--server", site.URL)

	if code != 0 || !strings.Contains(h.stdout.String(), "    workshop/shell-and-scripts (In progress)\n") || strings.Contains(h.stdout.String(), "next Stage") {
		t.Fatalf("exit %d:\n%s", code, h.stdout.String())
	}
}

func TestWithTheStreakOffTheStreakLinesAreLeftOut(t *testing.T) {
	doc := `{"xp":{"total":10},"streak":{"enabled":false},"realms":[]}`
	site := newStatusSite(t, doc)
	h := newHarness(t)
	h.storeToken(site.URL, "t")

	code := h.run("status", "--server", site.URL)

	if code != 0 || strings.Contains(h.stdout.String(), "Streak") || strings.Contains(h.stdout.String(), "This week") || !strings.HasPrefix(h.stdout.String(), "XP: 10\n") {
		t.Fatalf("exit %d:\n%s", code, h.stdout.String())
	}
}

func TestWithNoRealmInPlayItPrintsTheEmptyLine(t *testing.T) {
	doc := `{"xp":{"total":0},"streak":{"enabled":false},"realms":[]}`
	site := newStatusSite(t, doc)
	h := newHarness(t)
	h.storeToken(site.URL, "t")

	code := h.run("status", "--server", site.URL)

	if want := "XP: 0\nNo Realm in progress yet.\n"; code != 0 || h.stdout.String() != want {
		t.Fatalf("exit %d:\n%s", code, h.stdout.String())
	}
}

func TestJSONModeCarriesTheSitesDocumentUnchangedUnderProgress(t *testing.T) {
	site := newStatusSite(t, sampleProgress)
	h := newHarness(t)
	h.storeToken(site.URL, "t")

	code := h.run("status", "--server", site.URL, "--json")

	out := h.json()
	progress, _ := out["progress"].(map[string]any)
	xp, _ := progress["xp"].(map[string]any)
	realms, _ := progress["realms"].([]any)
	if code != 0 || out["ok"] != true || out["exit"] != float64(0) || xp["total"] != float64(240) || len(realms) != 1 {
		t.Fatalf("exit %d json %v", code, out)
	}
	quest := realms[0].(map[string]any)["quests"].([]any)[0].(map[string]any)
	if quest["next_stage"] != "S3" || progress["player"] == nil {
		t.Fatalf("document changed: %v", progress)
	}
}

func TestStatusWithNoStoredTokenExitsOneWithoutARequest(t *testing.T) {
	site := newStatusSite(t, sampleProgress)
	h := newHarness(t)

	code := h.run("status", "--server", site.URL)

	if code != 1 || h.stderr.String() != "rq: Not logged in. Run rq login.\n" || len(site.requests()) != 0 {
		t.Fatalf("exit %d stderr %q requests %v", code, h.stderr.String(), site.requests())
	}
}

func TestA401ExitsOneWithTheRevokedMessage(t *testing.T) {
	site := newStatusSite(t, `{"error":"unauthorized"}`)
	site.status = http.StatusUnauthorized
	h := newHarness(t)
	h.storeToken(site.URL, "t")

	code := h.run("status", "--server", site.URL)

	if code != 1 || h.stderr.String() != "rq: Not logged in or the token was revoked. Run rq login.\n" {
		t.Fatalf("exit %d stderr %q", code, h.stderr.String())
	}
}

func TestA5xxOr429ExitsThreeWithTheReason(t *testing.T) {
	for _, status := range []int{500, 503, 429} {
		site := newStatusSite(t, `{}`)
		site.status = status
		h := newHarness(t)
		h.storeToken(site.URL, "t")

		code := h.run("status", "--server", site.URL)

		if code != 3 || !strings.Contains(h.stderr.String(), "answered with an error") || len(site.requests()) != 1 {
			t.Fatalf("status %d: exit %d stderr %q requests %v", status, code, h.stderr.String(), site.requests())
		}
	}
}

func TestAClosedPortExitsThreeWithTheBinPlayHint(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + l.Addr().String()
	_ = l.Close()
	h := newHarness(t)
	h.storeToken(url, "t")

	code := h.run("status", "--server", url)

	if want := "rq: Cannot reach " + url + ". Is bin/play running?\n"; code != 3 || h.stderr.String() != want {
		t.Fatalf("exit %d stderr %q", code, h.stderr.String())
	}
}

func TestStatusLeavesTheOutboxFilesInPlace(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	c.queued()
	before := c.outbox()
	site := newStatusSite(t, sampleProgress)
	c.h.storeToken(site.URL, "t")

	code := c.h.run("status", "--server", site.URL)

	after := c.outbox()
	if code != 0 || len(before) != 1 || len(after) != 1 || before[0] != after[0] {
		t.Fatalf("exit %d before %v after %v", code, before, after)
	}
	for _, r := range site.requests() {
		if !strings.HasPrefix(r, "GET /api/v1/progress") {
			t.Fatalf("unexpected request %q", r)
		}
	}
}
