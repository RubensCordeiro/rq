package rqhttp_test

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/rqhttp"
)

func runCheck(t *testing.T, appURL string, channels string, timeout time.Duration, check func(t *rqkit.T)) (int, results.PartRequirement) {
	t.Helper()
	tt := rqkit.Tester{
		Manifest: []byte("id: demo\nchallenge_version: 1.0.0\nkind: challenge\nchannels: [" + channels + "]\nstages:\n  - id: S1\n"),
		Stages: []rqkit.Stage{{ID: "S1", Title: "One", Requirements: []rqkit.Requirement{
			{ID: "S1.R1", Title: "x", Timeout: timeout, Check: check},
		}}},
	}
	dir := t.TempDir()
	env := map[string]string{"RQ_STAGES": "S1", "RQ_SEED": "a", "RQ_NONCE": "n", "RQ_OUT": dir}
	if appURL != "" {
		env["RQ_APP_URL"] = appURL
	}
	code := rqkit.Run(tt, env, nil)
	p, err := results.ReadPart(dir)
	if err != nil {
		t.Fatal(err)
	}
	return code, p.Stages[0].Requirements[0]
}

func TestExpectOnAWrongStatusFailsWithTheGotVersusExpectedText(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	code, got := runCheck(t, srv.URL, "http", time.Second, func(t *rqkit.T) {
		rqhttp.App(t).Get("/health").Expect(200)
	})
	if code != 1 || got.Status != results.Fail || got.Code != "rq.http.status" {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	if got.Message != "GET /health returned 404, expected 200" {
		t.Fatalf("message %q", got.Message)
	}
}

func TestExpectOnTheRightStatusPassesAndResponseHasItsParts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Demo", "yes")
		w.WriteHeader(201)
		_, _ = w.Write([]byte("hello"))
	}))
	defer srv.Close()
	var r *rqhttp.Response
	code, got := runCheck(t, srv.URL, "http", time.Second, func(t *rqkit.T) {
		r = rqhttp.App(t).Get("/x").Expect(201)
	})
	if code != 0 || got.Status != results.Pass {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	if r.Status != 201 || r.Header.Get("X-Demo") != "yes" || string(r.Body) != "hello" || r.Duration <= 0 {
		t.Fatalf("response %+v", r)
	}
}

func TestAClosedPortFailsWithRefused(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + l.Addr().String()
	_ = l.Close()
	code, got := runCheck(t, url, "http", time.Second, func(t *rqkit.T) {
		rqhttp.App(t).Get("/health")
	})
	if code != 1 || got.Code != "rq.http.refused" || got.Params["service"] != "app" {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	if got.Message != "connection to app refused" {
		t.Fatalf("message %q", got.Message)
	}
}

func TestAConnectionResetFailsWithRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _, _ := w.(http.Hijacker).Hijack()
		_ = c.Close()
	}))
	defer srv.Close()
	_, got := runCheck(t, srv.URL, "http", time.Second, func(t *rqkit.T) {
		rqhttp.App(t).Get("/health")
	})
	if got.Code != "rq.http.refused" {
		t.Fatalf("requirement %+v", got)
	}
}

func TestAServerThatSleepsPastTheDeadlineFailsWithTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	code, got := runCheck(t, srv.URL, "http", 100*time.Millisecond, func(t *rqkit.T) {
		rqhttp.App(t).Get("/slow")
	})
	if code != 1 || got.Status != results.Fail || got.Code != "rq.timeout" {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	if got.Params["limit"] != float64(100) {
		t.Fatalf("params %v", got.Params)
	}
}

func TestInvalidJSONFailsWithBadJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not json"))
	}))
	defer srv.Close()
	code, got := runCheck(t, srv.URL, "http", time.Second, func(t *rqkit.T) {
		var v struct{ N int }
		rqhttp.App(t).Get("/count").JSON(&v)
	})
	if code != 1 || got.Code != "rq.http.bad_json" || got.Params["path"] != "/count" {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	if got.Message != "/count did not return valid JSON" {
		t.Fatalf("message %q", got.Message)
	}
}

func TestJSONFillsTheValueWhenTheBodyIsValid(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"n": 7}`))
	}))
	defer srv.Close()
	var v struct{ N int }
	code, got := runCheck(t, srv.URL, "http", time.Second, func(t *rqkit.T) {
		rqhttp.App(t).Get("/count").JSON(&v)
	})
	if code != 0 {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	if v.N != 7 {
		t.Fatalf("N %d", v.N)
	}
}

func TestPostSendsTheBodyAsJSONWithAContentType(t *testing.T) {
	var gotType, gotBody, gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotType = r.Header.Get("Content-Type")
		gotMethod = r.Method
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(201)
	}))
	defer srv.Close()
	code, got := runCheck(t, srv.URL, "http", time.Second, func(t *rqkit.T) {
		rqhttp.App(t).Post("/orders", map[string]any{"item": "tea", "qty": 2}).Expect(201)
	})
	if code != 0 {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	var back map[string]any
	if err := json.Unmarshal([]byte(gotBody), &back); err != nil || back["item"] != "tea" || back["qty"] != float64(2) {
		t.Fatalf("body %q", gotBody)
	}
	if !strings.HasPrefix(gotType, "application/json") || gotMethod != "POST" {
		t.Fatalf("type %q method %q", gotType, gotMethod)
	}
}

func TestDoSendsTheMethodHeaderAndPath(t *testing.T) {
	var gotMethod, gotPath, gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotHeader = r.Method, r.URL.Path, r.Header.Get("X-Token")
	}))
	defer srv.Close()
	code, got := runCheck(t, srv.URL, "http", time.Second, func(t *rqkit.T) {
		rqhttp.App(t).Do(rqhttp.Req{Method: "DELETE", Path: "/orders/1", Header: http.Header{"X-Token": {"abc"}}}).Expect(200)
	})
	if code != 0 || gotMethod != "DELETE" || gotPath != "/orders/1" || gotHeader != "abc" {
		t.Fatalf("exit %d %+v %s %s %s", code, got, gotMethod, gotPath, gotHeader)
	}
}

func TestARedirectIsThePlayersAnswerAndNotFollowed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	defer srv.Close()
	_, got := runCheck(t, srv.URL, "http", time.Second, func(t *rqkit.T) {
		rqhttp.App(t).Get("/old").Expect(200)
	})
	if got.Code != "rq.http.status" || got.Params["got"] != float64(302) {
		t.Fatalf("requirement %+v", got)
	}
}

func TestATesterWithoutTheHTTPChannelEndsTheRunAsError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	code, got := runCheck(t, srv.URL, "", time.Second, func(t *rqkit.T) {
		rqhttp.App(t).Get("/health")
	})
	if code != 2 || got.Status != results.Error || got.Code != "rq.error.channel_undeclared" || got.Params["channel"] != "http" {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
}

func TestAMissingAppURLEndsTheRunAsError(t *testing.T) {
	code, got := runCheck(t, "", "http", time.Second, func(t *rqkit.T) {
		rqhttp.App(t).Get("/health")
	})
	if code != 2 || got.Status != results.Error || got.Code != "rq.error.tester_panic" {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
}
