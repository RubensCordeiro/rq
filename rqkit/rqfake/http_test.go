package rqfake_test

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/fakeserver"
	"github.com/RubensCordeiro/rq/rqkit/httpscript"
	"github.com/RubensCordeiro/rq/rqkit/rqfake"
)

type httpStub struct {
	mu      sync.Mutex
	script  []byte
	actions []map[string]any
	calls   map[string]int
	public  int
}

func (s *httpStub) kind() fakeserver.Kind {
	s.calls = map[string]int{}
	return fakeserver.Kind{
		Name:    "http",
		Version: "1.0.0",
		Public: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			s.public++
			id := r.Header.Get("X-Route")
			s.calls[id]++
			s.mu.Unlock()
			l := fakeserver.LogOf(r)
			if id != "" {
				l.Scenario(id)
				l.Extra("route", id)
			}
			l.Step(1)
			l.Extra("profile", "healthy")
			l.Extra("verify", r.Header.Get("X-Verify"))
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(http.StatusAccepted)
		}),
		Script: func(doc []byte) (int, []fakeserver.ScriptError) {
			s.mu.Lock()
			s.script = doc
			s.mu.Unlock()
			return 1, nil
		},
		Counter: func() any {
			s.mu.Lock()
			defer s.mu.Unlock()
			routes := map[string]any{}
			for id, n := range s.calls {
				routes[id] = map[string]any{"calls": n}
			}
			return map[string]any{"routes": routes, "profile": "healthy"}
		},
		Control: func(action string, args map[string]any) (any, error) {
			s.mu.Lock()
			s.actions = append(s.actions, args)
			s.mu.Unlock()
			return nil, nil
		},
	}
}

func startHTTP(t *testing.T) (*httpStub, *fakeserver.Server, map[string]string) {
	t.Helper()
	stub := &httpStub{}
	srv, err := fakeserver.Start(stub.kind(), fakeserver.Config{
		Name: "carrier", Token: "tok", AdminCIDR: "127.0.0.0/8", PublicHost: "127.0.0.1", Stdout: io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	env := fakesEnv(t, map[string]map[string]string{"carrier": entry(srv, "tok", "1.0.0")})
	return stub, srv, env
}

func appCall(t *testing.T, srv *fakeserver.Server, route, method, path, body string) {
	t.Helper()
	req, err := http.NewRequest(method, "http://"+srv.PublicAddr()+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Route", route)
	req.Header.Set("Content-Type", "application/json")
	res, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
}

func okScript() httpscript.Script {
	return httpscript.Script{Profiles: map[string]httpscript.Profile{"healthy": {Routes: []httpscript.Route{
		httpscript.Post("/rates").ID("rate").Respond(httpscript.Status(200)),
	}}}}
}

func TestHTTP(t *testing.T) {
	t.Run("load_sends_valid_script", func(t *testing.T) {
		stub, _, env := startHTTP(t)
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) { rqfake.HTTP(t, "carrier").Load(okScript()) })
		if code != 0 {
			t.Fatalf("exit %d %+v", code, p.Stages)
		}
		want, _ := httpscript.Marshal(okScript())
		if !bytes.Equal(stub.script, want) {
			t.Fatalf("stub saw %s, want %s", stub.script, want)
		}
	})

	t.Run("load_invalid_script_is_error", func(t *testing.T) {
		stub, _, env := startHTTP(t)
		bad := httpscript.Script{Profiles: map[string]httpscript.Profile{"healthy": {Routes: []httpscript.Route{
			httpscript.Post("rates").ID("rate").Respond(httpscript.Status(200)),
		}}}}
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) { rqfake.HTTP(t, "carrier").Load(bad) })
		wantError(t, code, first(p), "rq.error.fake_script_invalid")
		if len(first(p).Detail) == 0 || !strings.Contains(first(p).Detail[0], "profiles.healthy.routes[0].path") {
			t.Fatalf("detail %q", first(p).Detail)
		}
		if stub.script != nil {
			t.Fatal("an invalid script was sent")
		}
	})

	t.Run("put_raw_refuses_json_that_does_not_validate", func(t *testing.T) {
		stub, _, env := startHTTP(t)
		for _, raw := range []string{`{"profiles": {}, "nope": 1}`, `{"profiles": `, `{"profiles":{"a":{"routes":[{"path":"x","respond":[{"status":200}]}]}}}`} {
			code, p := runPart(t, "fake:http", env, func(t *rqkit.T) { rqfake.HTTP(t, "carrier").PutRaw([]byte(raw)) })
			wantError(t, code, first(p), "rq.error.fake_script_invalid")
			if len(first(p).Detail) == 0 {
				t.Fatalf("no detail for %s", raw)
			}
		}
		if stub.script != nil {
			t.Fatal("an invalid script was sent")
		}
	})

	t.Run("put_raw_sends_valid_json_as_is", func(t *testing.T) {
		stub, _, env := startHTTP(t)
		raw := `{ "profiles": {"a": {"routes": [{"id":"r","path":"/x","respond":[{"status":200}]}]}} }`
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) { rqfake.HTTP(t, "carrier").PutRaw([]byte(raw)) })
		if code != 0 || string(stub.script) != raw {
			t.Fatalf("exit %d %+v script %s", code, p.Stages, stub.script)
		}
	})

	t.Run("calls_in_order", func(t *testing.T) {
		_, srv, env := startHTTP(t)
		appCall(t, srv, "rate", "POST", "/rates?zone=b", `{"n":1}`)
		appCall(t, srv, "other", "GET", "/health", "")
		appCall(t, srv, "rate", "PUT", "/rates", `{"n":2}`)
		var got []rqfake.Call
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) { got = rqfake.HTTP(t, "carrier").Calls("rate") })
		if code != 0 {
			t.Fatalf("exit %d %+v", code, p.Stages)
		}
		if len(got) != 2 {
			t.Fatalf("%d calls", len(got))
		}
		a, b := got[0], got[1]
		if a.Method != "POST" || a.Path != "/rates" || a.Query != "zone=b" || a.Status != 202 || a.Step != 1 || a.Profile != "healthy" || a.Verify != "" {
			t.Fatalf("first call %+v", a)
		}
		if b.Method != "PUT" || a.AtMs > b.AtMs {
			t.Fatalf("second call %+v", b)
		}
		if a.Header("x-route") != "rate" || a.Header("X-Route") != "rate" || a.Header("nope") != "" {
			t.Fatalf("header %q", a.Header("X-Route"))
		}
	})

	t.Run("calls_expose_json_body", func(t *testing.T) {
		_, srv, env := startHTTP(t)
		appCall(t, srv, "rate", "POST", "/rates", `{"zone":"B","kg":2.5}`)
		var v struct {
			Zone string  `json:"zone"`
			KG   float64 `json:"kg"`
		}
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) { rqfake.HTTP(t, "carrier").Calls("rate")[0].JSON(&v) })
		if code != 0 || v.Zone != "B" || v.KG != 2.5 {
			t.Fatalf("exit %d %+v v %+v", code, p.Stages, v)
		}
	})

	t.Run("json_on_a_body_that_is_not_json_is_an_author_bug", func(t *testing.T) {
		_, srv, env := startHTTP(t)
		appCall(t, srv, "rate", "POST", "/rates", `not json`)
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) {
			var v map[string]any
			rqfake.HTTP(t, "carrier").Calls("rate")[0].JSON(&v)
		})
		wantError(t, code, first(p), "rq.error.tester_panic")
	})

	t.Run("gaps_in_ms", func(t *testing.T) {
		_, srv, env := startHTTP(t)
		appCall(t, srv, "rate", "GET", "/rates", "")
		time.Sleep(60 * time.Millisecond)
		appCall(t, srv, "rate", "GET", "/rates", "")
		time.Sleep(120 * time.Millisecond)
		appCall(t, srv, "rate", "GET", "/rates", "")
		var gaps []int64
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) { gaps = rqfake.HTTP(t, "carrier").Gaps("rate") })
		if code != 0 {
			t.Fatalf("exit %d %+v", code, p.Stages)
		}
		if len(gaps) != 2 || gaps[0] < 60 || gaps[0] > 400 || gaps[1] < 120 || gaps[1] > 500 {
			t.Fatalf("gaps %v", gaps)
		}
	})

	t.Run("count_reads_the_counter_of_the_route", func(t *testing.T) {
		_, srv, env := startHTTP(t)
		appCall(t, srv, "rate", "GET", "/rates", "")
		appCall(t, srv, "rate", "GET", "/rates", "")
		var rate, none int
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) {
			f := rqfake.HTTP(t, "carrier")
			rate, none = f.Count("rate"), f.Count("missing")
		})
		if code != 0 || rate != 2 || none != 0 {
			t.Fatalf("exit %d %+v rate %d none %d", code, p.Stages, rate, none)
		}
	})

	t.Run("refuse_then_accept_send_the_two_control_actions", func(t *testing.T) {
		stub, srv, env := startHTTP(t)
		var refused, accepted bool
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) {
			f := rqfake.HTTP(t, "carrier")
			f.SetProfile("slow")
			f.Refuse()
			_, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Get("http://" + srv.PublicAddr() + "/")
			refused = err != nil
			f.Accept()
			res, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Get("http://" + srv.PublicAddr() + "/")
			if err == nil {
				_ = res.Body.Close()
			}
			accepted = err == nil
		})
		if code != 0 || !refused || !accepted {
			t.Fatalf("exit %d %+v refused %v accepted %v", code, p.Stages, refused, accepted)
		}
		if len(stub.actions) != 1 || stub.actions[0]["action"] != "set_profile" || stub.actions[0]["profile"] != "slow" {
			t.Fatalf("actions %v", stub.actions)
		}
	})

	t.Run("reset_calls_the_admin_reset", func(t *testing.T) {
		_, srv, env := startHTTP(t)
		appCall(t, srv, "rate", "GET", "/rates", "")
		var left int
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) {
			f := rqfake.HTTP(t, "carrier")
			f.Reset()
			left = len(f.Calls("rate"))
		})
		if code != 0 || left != 0 {
			t.Fatalf("exit %d %+v left %d", code, p.Stages, left)
		}
	})

	t.Run("a_store_fake_opened_as_http_is_an_author_bug", func(t *testing.T) {
		_, srv, _ := startHTTP(t)
		e := entry(srv, "tok", "1.0.0")
		e["kind"] = "store"
		env := fakesEnv(t, map[string]map[string]string{"carrier": e})
		code, p := runPart(t, "fake:store", env, func(t *rqkit.T) { rqfake.HTTP(t, "carrier") })
		wantError(t, code, first(p), "rq.error.tester_panic")
	})

	t.Run("never_touches_public_port", func(t *testing.T) {
		stub, srv, env := startHTTP(t)
		appCall(t, srv, "rate", "GET", "/rates", "")
		before := stub.public
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) {
			f := rqfake.HTTP(t, "carrier")
			f.Load(okScript())
			f.PutRaw([]byte(`{"profiles":{}}`))
			f.SetProfile("healthy")
			f.Calls("rate")
			f.Gaps("rate")
			f.Count("rate")
			f.Reset()
			f.Refuse()
			f.Accept()
		})
		if code != 0 {
			t.Fatalf("exit %d %+v", code, p.Stages)
		}
		if stub.public != before {
			t.Fatalf("the Tester made %d calls on the public port", stub.public-before)
		}
	})
}
