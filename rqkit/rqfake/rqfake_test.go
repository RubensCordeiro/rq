package rqfake_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/fakeserver"
	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/rqfake"
)

type stub struct {
	mu     sync.Mutex
	script []byte
}

func (s *stub) kind(version string) fakeserver.Kind {
	return fakeserver.Kind{
		Name:    "http",
		Version: version,
		Public:  http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) }),
		Script: func(doc []byte) (int, []fakeserver.ScriptError) {
			var parsed struct {
				Routes []string `json:"routes"`
			}
			dec := json.NewDecoder(bytes.NewReader(doc))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&parsed); err != nil {
				return 0, []fakeserver.ScriptError{{Path: "$.routes", Message: err.Error()}, {Path: "$.other", Message: "bad"}}
			}
			s.mu.Lock()
			s.script = doc
			s.mu.Unlock()
			return len(parsed.Routes), nil
		},
		Counter: func() any {
			return map[string]any{"hits": 7, "routes": map[string]any{"a": map[string]any{"calls": 1}}}
		},
		Control: func(action string, args map[string]any) (any, error) {
			if action != "ping" {
				return nil, fmt.Errorf("unknown action %q", action)
			}
			return map[string]any{"pong": args["n"]}, nil
		},
	}
}

func startFake(t *testing.T, name, version string) *fakeserver.Server {
	t.Helper()
	srv, err := fakeserver.Start((&stub{}).kind(version), fakeserver.Config{
		Name: name, Token: "tok", AdminCIDR: "127.0.0.0/8", PublicHost: "127.0.0.1", Stdout: io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv
}

func entry(srv *fakeserver.Server, token, minVersion string) map[string]string {
	return map[string]string{
		"kind": "http", "public": "http://" + srv.PublicAddr(), "admin": "http://" + srv.AdminAddr(),
		"token": token, "min_version": minVersion,
	}
}

func fakesEnv(t *testing.T, fakes map[string]map[string]string) map[string]string {
	t.Helper()
	raw, err := json.Marshal(fakes)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{"RQ_FAKES": string(raw)}
}

func closedAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

func runPart(t *testing.T, channels string, env map[string]string, check func(t *rqkit.T)) (int, results.Part) {
	t.Helper()
	tt := rqkit.Tester{
		Manifest: []byte("id: demo\nchallenge_version: 1.0.0\nkind: challenge\nchannels: [" + channels + "]\nstages:\n  - id: S1\n"),
		Stages: []rqkit.Stage{{ID: "S1", Title: "One", Requirements: []rqkit.Requirement{
			{ID: "S1.R1", Title: "x", Timeout: 5 * time.Second, Check: check},
		}}},
	}
	dir := t.TempDir()
	full := map[string]string{"RQ_STAGES": "S1", "RQ_SEED": "a", "RQ_NONCE": "n", "RQ_OUT": dir}
	for k, v := range env {
		full[k] = v
	}
	code := rqkit.Run(tt, full, nil)
	p, err := results.ReadPart(dir)
	if err != nil {
		t.Fatal(err)
	}
	return code, p
}

func first(p results.Part) results.PartRequirement { return p.Stages[0].Requirements[0] }

func wantError(t *testing.T, code int, got results.PartRequirement, msgCode string) {
	t.Helper()
	if code != 2 || got.Status != results.Error || got.Code != msgCode {
		t.Fatalf("exit %d requirement %+v, want error %s", code, got, msgCode)
	}
}

func TestOpen(t *testing.T) {
	srv := startFake(t, "mailer", "1.0.0")

	t.Run("a Fake missing from RQ_FAKES ends run as error", func(t *testing.T) {
		code, p := runPart(t, "fake:http", fakesEnv(t, map[string]map[string]string{}), func(t *rqkit.T) { rqfake.Open(t, "mailer") })
		wantError(t, code, first(p), "rq.error.channel_undeclared")
	})

	t.Run("a Fake whose Channel is not in the manifest ends run as error", func(t *testing.T) {
		env := fakesEnv(t, map[string]map[string]string{"mailer": entry(srv, "tok", "1.0.0")})
		code, p := runPart(t, "http", env, func(t *rqkit.T) { rqfake.Open(t, "mailer") })
		wantError(t, code, first(p), "rq.error.channel_undeclared")
		if first(p).Params["channel"] != "fake:http" {
			t.Fatalf("params %v", first(p).Params)
		}
	})

	t.Run("fake too old ends run as error", func(t *testing.T) {
		env := fakesEnv(t, map[string]map[string]string{"mailer": entry(srv, "tok", "1.10.0")})
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) { rqfake.Open(t, "mailer") })
		wantError(t, code, first(p), "rq.error.fake_too_old")
		want := map[string]any{"fake": "mailer", "version": "1.0.0", "min_version": "1.10.0"}
		for k, v := range want {
			if first(p).Params[k] != v {
				t.Fatalf("params %v", first(p).Params)
			}
		}
	})

	t.Run("a Fake at or above min_version opens", func(t *testing.T) {
		env := fakesEnv(t, map[string]map[string]string{"mailer": entry(srv, "tok", "1.0.0")})
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) { rqfake.Open(t, "mailer") })
		if code != 0 || first(p).Status != results.Pass {
			t.Fatalf("exit %d requirement %+v", code, first(p))
		}
	})

	t.Run("unreachable is error not fail", func(t *testing.T) {
		bad := map[string]string{"kind": "http", "public": "http://x", "admin": "http://" + closedAddr(t), "token": "tok", "min_version": "1.0.0"}
		env := fakesEnv(t, map[string]map[string]string{"mailer": bad})
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) { rqfake.Open(t, "mailer") })
		wantError(t, code, first(p), "rq.error.fake_unreachable")
		if first(p).Params["fake"] != "mailer" {
			t.Fatalf("params %v", first(p).Params)
		}
	})

	t.Run("a 401 from admin is error not fail", func(t *testing.T) {
		env := fakesEnv(t, map[string]map[string]string{"mailer": entry(srv, "wrong", "1.0.0")})
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) { rqfake.Open(t, "mailer") })
		wantError(t, code, first(p), "rq.error.fake_unreachable")
	})
}

func TestAdminCalls(t *testing.T) {
	srv := startFake(t, "mailer", "1.0.0")
	env := fakesEnv(t, map[string]map[string]string{"mailer": entry(srv, "tok", "1.0.0")})

	t.Run("reset returns the epoch", func(t *testing.T) {
		var first, second int64
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) {
			f := rqfake.Open(t, "mailer")
			first = f.Reset()
			second = f.Reset()
		})
		if code != 0 {
			t.Fatalf("exit %d %+v", code, p.Stages)
		}
		if second != first+1 || first < 1 {
			t.Fatalf("epochs %d then %d", first, second)
		}
	})

	t.Run("a valid script, counters, control and now work", func(t *testing.T) {
		var counters map[string]any
		var control map[string]any
		var now int64
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) {
			f := rqfake.Open(t, "mailer")
			f.Script(map[string]any{"routes": []string{"a"}})
			counters = f.Counters()
			control = f.Control("ping", map[string]any{"n": 5})
			now = f.NowMs()
		})
		if code != 0 {
			t.Fatalf("exit %d %+v", code, p.Stages)
		}
		if counters["hits"] != float64(7) || counters["routes"].(map[string]any)["a"].(map[string]any)["calls"] != float64(1) || control["pong"] != float64(5) || now < 0 {
			t.Fatalf("counters %v control %v now %d", counters, control, now)
		}
	})

	t.Run("an invalid script ends run as error with paths in detail", func(t *testing.T) {
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) {
			rqfake.Open(t, "mailer").Script(map[string]any{"nope": 1})
		})
		wantError(t, code, first(p), "rq.error.fake_script_invalid")
		d := first(p).Detail
		if len(d) != 2 || d[0][:9] != "$.routes:" || d[1] != "$.other: bad" {
			t.Fatalf("detail %q", d)
		}
	})
}

func publicGets(t *testing.T, srv *fakeserver.Server, n int) {
	t.Helper()
	for i := range n {
		res, err := http.Get(fmt.Sprintf("http://%s/p%d", srv.PublicAddr(), i))
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
	}
}

func TestRequests(t *testing.T) {
	srv := startFake(t, "mailer", "1.0.0")
	env := fakesEnv(t, map[string]map[string]string{"mailer": entry(srv, "tok", "1.0.0")})

	t.Run("follows next", func(t *testing.T) {
		publicGets(t, srv, 250)
		var got []rqfake.Entry
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) {
			got = rqfake.Open(t, "mailer").Requests(0)
		})
		if code != 0 {
			t.Fatalf("exit %d %+v", code, p.Stages)
		}
		if len(got) != 250 {
			t.Fatalf("%d entries", len(got))
		}
		for i, e := range got {
			if e.Seq != int64(i+1) {
				t.Fatalf("entry %d has seq %d", i, e.Seq)
			}
		}
		e := got[0]
		if e.Request.Method != "GET" || e.Request.Path != "/p0" || e.Response.Status != http.StatusTeapot || !e.Response.Done || e.TMs < 0 || e.Extra == nil {
			t.Fatalf("entry %+v", e)
		}
	})

	t.Run("after skips older entries and wait covers open ones", func(t *testing.T) {
		var got []rqfake.Entry
		code, _ := runPart(t, "fake:http", env, func(t *rqkit.T) {
			got = rqfake.Open(t, "mailer").RequestsWait(248, time.Second)
		})
		if code != 0 || len(got) != 2 || got[0].Seq != 249 {
			t.Fatalf("exit %d entries %d", code, len(got))
		}
	})

	t.Run("a log with dropped above zero ends run as error", func(t *testing.T) {
		small := startFake(t, "mailer", "1.0.0")
		publicGets(t, small, 10002)
		env := fakesEnv(t, map[string]map[string]string{"mailer": entry(small, "tok", "1.0.0")})
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) { rqfake.Open(t, "mailer").Requests(0) })
		wantError(t, code, first(p), "rq.error.fake_log_dropped")
		if first(p).Params["dropped"] != float64(2) {
			t.Fatalf("params %v", first(p).Params)
		}
	})

	t.Run("a Fake that goes down ends run as error", func(t *testing.T) {
		down := startFake(t, "mailer", "1.0.0")
		env := fakesEnv(t, map[string]map[string]string{"mailer": entry(down, "tok", "1.0.0")})
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) {
			f := rqfake.Open(t, "mailer")
			_ = down.Close()
			f.Counters()
		})
		wantError(t, code, first(p), "rq.error.fake_unreachable")
	})
}

func TestStartup(t *testing.T) {
	a := startFake(t, "alpha", "1.2.3")
	b := startFake(t, "beta", "0.4.0")

	t.Run("part lists fakes", func(t *testing.T) {
		env := fakesEnv(t, map[string]map[string]string{"alpha": entry(a, "tok", "1.0.0"), "beta": entry(b, "tok", "")})
		code, p := runPart(t, "http", env, func(t *rqkit.T) {})
		if code != 0 {
			t.Fatalf("exit %d", code)
		}
		want := []results.Fake{{Name: "alpha", Version: "1.2.3"}, {Name: "beta", Version: "0.4.0"}}
		if fmt.Sprint(p.Meta.Fakes) != fmt.Sprint(want) {
			t.Fatalf("fakes %v", p.Meta.Fakes)
		}
	})

	t.Run("part has no fakes without RQ_FAKES", func(t *testing.T) {
		code, p := runPart(t, "http", nil, func(t *rqkit.T) {})
		if code != 0 || len(p.Meta.Fakes) != 0 {
			t.Fatalf("exit %d fakes %v", code, p.Meta.Fakes)
		}
	})

	t.Run("an old Fake ends the run before any Stage runs", func(t *testing.T) {
		env := fakesEnv(t, map[string]map[string]string{"alpha": entry(a, "tok", "2.0.0")})
		ran := false
		code, p := runPart(t, "http", env, func(t *rqkit.T) { ran = true })
		wantError(t, code, first(p), "rq.error.fake_too_old")
		if ran || p.Status != results.Error {
			t.Fatalf("ran %v status %v", ran, p.Status)
		}
	})

	t.Run("a Fake that is down ends the run before any Stage runs", func(t *testing.T) {
		bad := map[string]string{"kind": "http", "public": "http://x", "admin": "http://" + closedAddr(t), "token": "tok"}
		env := fakesEnv(t, map[string]map[string]string{"alpha": bad})
		code, p := runPart(t, "http", env, func(t *rqkit.T) {})
		wantError(t, code, first(p), "rq.error.fake_unreachable")
	})
}
