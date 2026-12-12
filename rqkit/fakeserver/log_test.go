package fakeserver_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/rqkit/fakeserver"
)

type logView struct {
	Epoch    int64          `json:"epoch"`
	NowMS    int64          `json:"now_ms"`
	Next     int64          `json:"next"`
	Dropped  int64          `json:"dropped"`
	Requests []logEntryView `json:"requests"`
}

type logEntryView struct {
	Seq     int64   `json:"seq"`
	TMS     int64   `json:"t_ms"`
	At      string  `json:"at"`
	Fake    string  `json:"fake"`
	Remote  string  `json:"remote"`
	Auth    *string `json:"auth"`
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
	Response struct {
		Status      int     `json:"status"`
		FirstByteMS *int64  `json:"first_byte_ms"`
		EndMS       *int64  `json:"end_ms"`
		Bytes       int64   `json:"bytes"`
		Done        bool    `json:"done"`
		Scenario    *string `json:"scenario"`
		Step        *int    `json:"step"`
	} `json:"response"`
	Extra map[string]any `json:"extra"`
}

func readLog(t *testing.T, srv *fakeserver.Server, query string) logView {
	t.Helper()
	status, body := adminCall(t, srv, "GET", "/_rq/requests"+query, "")
	if status != 200 {
		t.Fatalf("GET /_rq/requests%s answered %d %s", query, status, body)
	}
	var v logView
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("log %s: %v", body, err)
	}
	return v
}

func publicCall(t *testing.T, srv *fakeserver.Server, method, path, contentType, body string) {
	t.Helper()
	req, err := http.NewRequest(method, "http://"+srv.PublicAddr()+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
}

func TestARequestGetsAnEntryWithTheNextSeq(t *testing.T) {
	srv := startStub(t, (&stub{}).kind())
	publicCall(t, srv, "POST", "/a/b?x=1", "application/json", `{"k": 1}`)
	publicCall(t, srv, "GET", "/c", "", "")

	v := readLog(t, srv, "")
	if len(v.Requests) != 2 || v.Requests[0].Seq != 1 || v.Requests[1].Seq != 2 || v.Next != 2 {
		t.Fatalf("log %+v", v)
	}
	first := v.Requests[0]
	if first.Fake != "stub" || first.Request.Method != "POST" || first.Request.Path != "/a/b" || first.Request.Query != "x=1" {
		t.Fatalf("entry %+v", first)
	}
	if first.Response.Status != http.StatusTeapot || !first.Response.Done || first.Response.EndMS == nil || first.Auth != nil {
		t.Fatalf("response %+v", first.Response)
	}
	if first.Remote != "127.0.0.1" || !strings.HasSuffix(first.At, "Z") || len(first.At) != len("2026-12-09T10:00:00.123456Z") {
		t.Fatalf("remote %q at %q", first.Remote, first.At)
	}
}

func TestSeqKeepsRisingAfterAResetAndTheLogIsEmpty(t *testing.T) {
	srv := startStub(t, (&stub{}).kind())
	publicCall(t, srv, "GET", "/a", "", "")
	publicCall(t, srv, "GET", "/b", "", "")
	adminCall(t, srv, "POST", "/_rq/reset", "")

	if v := readLog(t, srv, ""); len(v.Requests) != 0 || v.Epoch != 1 || v.Dropped != 0 {
		t.Fatalf("log after reset %+v", v)
	}
	publicCall(t, srv, "GET", "/c", "", "")
	if v := readLog(t, srv, ""); len(v.Requests) != 1 || v.Requests[0].Seq != 3 {
		t.Fatalf("log %+v", v)
	}
}

func TestTheFourSecretHeadersAreRedactedAndOthersAreNot(t *testing.T) {
	srv := startStub(t, (&stub{}).kind())
	req, _ := http.NewRequest("GET", "http://"+srv.PublicAddr()+"/", nil)
	req.Header.Set("Authorization", "Bearer sk-1")
	req.Header.Set("X-Api-Key", "sk-2")
	req.Header.Add("Cookie", "a=1")
	req.Header.Add("Cookie", "b=2")
	req.Header.Set("X-Other", "visible")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	h := readLog(t, srv, "").Requests[0].Request.Headers
	for name, want := range map[string]string{
		"authorization": "<redacted>", "x-api-key": "<redacted>", "cookie": "<redacted>", "x-other": "visible",
	} {
		if len(h[name]) == 0 || h[name][0] != want {
			t.Errorf("header %s is %v, want %s", name, h[name], want)
		}
	}
	if len(h["cookie"]) != 2 {
		t.Errorf("cookie values %v, want two redacted entries", h["cookie"])
	}
}

func TestBodiesAreParsedByContentTypeAndBinaryIsBase64(t *testing.T) {
	srv := startStub(t, (&stub{}).kind())
	publicCall(t, srv, "POST", "/", "application/json", `{"a": [1, 2]}`)
	publicCall(t, srv, "POST", "/", "application/x-ndjson", "{\"n\":1}\n{\"n\":2}\n")
	publicCall(t, srv, "POST", "/", "text/plain", "hello")
	publicCall(t, srv, "POST", "/", "application/octet-stream", "\xff\x00\x01")

	got := readLog(t, srv, "").Requests
	if b, _ := json.Marshal(got[0].Request.Body); string(b) != `{"a":[1,2]}` {
		t.Errorf("json body %s", b)
	}
	if b, _ := json.Marshal(got[1].Request.Body); string(b) != `[{"n":1},{"n":2}]` {
		t.Errorf("ndjson body %s", b)
	}
	if got[2].Request.Body != "hello" {
		t.Errorf("text body %v", got[2].Request.Body)
	}
	if got[3].Request.Body != nil || got[3].Request.BodyB64 != "/wAB" {
		t.Errorf("binary body %v %q", got[3].Request.Body, got[3].Request.BodyB64)
	}
}

func TestAKindCanOverrideTheBodyParseModeAndFillExtra(t *testing.T) {
	k := (&stub{}).kind()
	k.Public = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lg := fakeserver.LogOf(r)
		lg.BodyParse("ndjson")
		lg.Scenario("extract")
		lg.Step(2)
		lg.Auth("ok")
		lg.Extra("route", "r1")
	})
	srv := startStub(t, k)
	publicCall(t, srv, "POST", "/", "text/plain", "{\"n\":1}\n{\"n\":2}")

	e := readLog(t, srv, "").Requests[0]
	if b, _ := json.Marshal(e.Request.Body); string(b) != `[{"n":1},{"n":2}]` {
		t.Errorf("body %s", b)
	}
	if e.Response.Scenario == nil || *e.Response.Scenario != "extract" || e.Response.Step == nil || *e.Response.Step != 2 {
		t.Errorf("response %+v", e.Response)
	}
	if e.Auth == nil || *e.Auth != "ok" || e.Extra["route"] != "r1" {
		t.Errorf("auth %v extra %v", e.Auth, e.Extra)
	}
}

func TestABodyOver256KBIsCutFlaggedAndHashedWhole(t *testing.T) {
	srv := startStub(t, (&stub{}).kind())
	body := strings.Repeat("a", 300*1024)
	publicCall(t, srv, "POST", "/", "text/plain", body)

	e := readLog(t, srv, "").Requests[0]
	sum := sha256.Sum256([]byte(body))
	if s, _ := e.Request.Body.(string); len(s) != 256*1024 || !e.Request.BodyTruncated || e.Request.BodySHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("body length %d truncated %v hash %s", len(s), e.Request.BodyTruncated, e.Request.BodySHA256)
	}
}

func TestTheOldestEntryDropsWhenTheLogIsFullAndIsCounted(t *testing.T) {
	defer fakeserver.SetMaxEntries(3)()
	srv := startStub(t, (&stub{}).kind())
	for i := 0; i < 4; i++ {
		publicCall(t, srv, "GET", "/", "", "")
	}
	v := readLog(t, srv, "")
	if len(v.Requests) != 3 || v.Requests[0].Seq != 2 || v.Dropped != 1 {
		t.Fatalf("log %+v", v)
	}
	adminCall(t, srv, "POST", "/_rq/reset", "")
	if v = readLog(t, srv, ""); v.Dropped != 0 {
		t.Fatalf("dropped after reset %d", v.Dropped)
	}
}

func slowKind(release <-chan struct{}) fakeserver.Kind {
	k := (&stub{}).kind()
	k.Public = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-release
	})
	return k
}

func TestAnOpenEntryShowsDoneFalseAndTurnsTrueWhenTheResponseEnds(t *testing.T) {
	release := make(chan struct{})
	srv := startStub(t, slowKind(release))
	go slowGet(srv)

	deadline := time.Now().Add(2 * time.Second)
	var e logEntryView
	for time.Now().Before(deadline) {
		if v := readLog(t, srv, ""); len(v.Requests) == 1 && v.Requests[0].Response.FirstByteMS != nil {
			e = v.Requests[0]
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if e.Seq != 1 || e.Response.Done || e.Response.EndMS != nil || e.Response.Status != 200 {
		t.Fatalf("open entry %+v", e.Response)
	}
	close(release)
	for time.Now().Before(deadline) && !readLog(t, srv, "").Requests[0].Response.Done {
		time.Sleep(5 * time.Millisecond)
	}
	if e = readLog(t, srv, "").Requests[0]; !e.Response.Done || e.Response.EndMS == nil {
		t.Fatalf("closed entry %+v", e.Response)
	}
}

func TestWaitDoneReturnsEarlyWhenTheEntryClosesAndAtTheLimitWhenItDoesNot(t *testing.T) {
	release := make(chan struct{})
	srv := startStub(t, slowKind(release))
	go slowGet(srv)
	waitForEntries(t, srv, 1)

	start := time.Now()
	v := readLog(t, srv, "?wait_done_ms=300")
	if took := time.Since(start); took < 250*time.Millisecond || took > 1500*time.Millisecond || v.Requests[0].Response.Done {
		t.Fatalf("wait took %v, done %v", took, v.Requests[0].Response.Done)
	}

	time.AfterFunc(100*time.Millisecond, func() { close(release) })
	start = time.Now()
	v = readLog(t, srv, "?wait_done_ms=10000")
	if took := time.Since(start); took > 2*time.Second || !v.Requests[0].Response.Done {
		t.Fatalf("wait took %v, done %v", took, v.Requests[0].Response.Done)
	}
}

func waitForEntries(t *testing.T, srv *fakeserver.Server, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for len(readLog(t, srv, "").Requests) < n {
		if time.Now().After(deadline) {
			t.Fatalf("log never reached %d entries", n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestLimitAndAfterPageThroughTheLogAndNextIsTheValueToPass(t *testing.T) {
	srv := startStub(t, (&stub{}).kind())
	for i := 0; i < 5; i++ {
		publicCall(t, srv, "GET", "/", "", "")
	}
	var seen []int64
	after := int64(0)
	for range 5 {
		v := readLog(t, srv, "?limit=2&after="+strconv.FormatInt(after, 10))
		for _, e := range v.Requests {
			seen = append(seen, e.Seq)
		}
		after = v.Next
	}
	if fmt.Sprint(seen) != "[1 2 3 4 5]" || after != 5 {
		t.Fatalf("pages gave %v, next %d", seen, after)
	}
	if status, _ := adminCall(t, srv, "GET", "/_rq/requests?limit=abc", ""); status != 400 {
		t.Fatalf("bad limit answered %d", status)
	}
}

func slowGet(srv *fakeserver.Server) {
	resp, err := http.Get("http://" + srv.PublicAddr() + "/")
	if err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
}

func TestOldestEntriesDropWhenStoredBodiesPassTheByteBudget(t *testing.T) {
	defer fakeserver.SetMaxBodyBytes(1000)()
	srv := startStub(t, (&stub{}).kind())
	body := strings.Repeat("b", 400)
	for i := 0; i < 4; i++ {
		publicCall(t, srv, "POST", "/", "text/plain", body)
	}
	v := readLog(t, srv, "")
	if len(v.Requests) != 2 || v.Requests[0].Seq != 3 || v.Dropped != 2 {
		t.Fatalf("log has %d entries, first seq %d, dropped %d", len(v.Requests), v.Requests[0].Seq, v.Dropped)
	}
}

func TestACutTextBodyStaysTextAndAHandlerThatIgnoresTheBodyStillGetsTheFullHash(t *testing.T) {
	srv := startStub(t, (&stub{}).kind())
	body := strings.Repeat("é", 200*1024)
	publicCall(t, srv, "POST", "/", "text/plain", body)

	e := readLog(t, srv, "").Requests[0]
	sum := sha256.Sum256([]byte(body))
	s, _ := e.Request.Body.(string)
	if s == "" || e.Request.BodyB64 != "" || !e.Request.BodyTruncated || e.Request.BodySHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("text %d bytes, b64 %d, truncated %v", len(s), len(e.Request.BodyB64), e.Request.BodyTruncated)
	}
}
