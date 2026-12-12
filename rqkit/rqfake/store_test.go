package rqfake_test

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/fakeserver"
	"github.com/RubensCordeiro/rq/rqkit/fakeservertest"
	"github.com/RubensCordeiro/rq/rqkit/rqfake"
	"github.com/RubensCordeiro/rq/rqkit/storescript"
)

func startStore(t *testing.T, objects ...fakeservertest.Object) (*fakeservertest.Stub, *fakeserver.Server, map[string]string) {
	t.Helper()
	stub := &fakeservertest.Stub{Name: "store", Objects: objects}
	srv, err := fakeserver.Start(stub.Kind(), fakeserver.Config{
		Name: "bucket", Token: "tok", AdminCIDR: "127.0.0.0/8", PublicHost: "127.0.0.1", Stdout: io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	e := entry(srv, "tok", "1.0.0")
	e["kind"] = "store"
	return stub, srv, fakesEnv(t, map[string]map[string]string{"bucket": e})
}

func storeCall(t *testing.T, srv *fakeserver.Server, method, key string, extra map[string]string) {
	t.Helper()
	req, err := http.NewRequest(method, "http://"+srv.PublicAddr()+"/o/"+key, strings.NewReader("data"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Extra-Key", key)
	for k, v := range extra {
		req.Header.Set("X-Extra-"+k, v)
	}
	res, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
}

func seedScript() storescript.Script {
	return storescript.Script{Seed: []storescript.Entry{
		storescript.Object("exports/a.csv").ContentType("text/csv").Text("id\n1\n"),
	}}
}

func TestStore(t *testing.T) {
	t.Run("load_sends_the_script", func(t *testing.T) {
		stub, _, env := startStore(t)
		code, p := runPart(t, "fake:store", env, func(t *rqkit.T) { rqfake.Store(t, "bucket").Load(seedScript()) })
		if code != 0 {
			t.Fatalf("exit %d %+v", code, p.Stages)
		}
		want, _ := storescript.Marshal(seedScript())
		if !bytes.Equal(stub.Script(), want) {
			t.Fatalf("stub saw %s, want %s", stub.Script(), want)
		}
	})

	t.Run("load_invalid_script_is_error", func(t *testing.T) {
		stub, _, env := startStore(t)
		bad := storescript.Script{Seed: []storescript.Entry{storescript.Object("../x").Text("x")}}
		code, p := runPart(t, "fake:store", env, func(t *rqkit.T) { rqfake.Store(t, "bucket").Load(bad) })
		wantError(t, code, first(p), "rq.error.fake_script_invalid")
		if len(first(p).Detail) == 0 || !strings.Contains(first(p).Detail[0], "seed[0].key") {
			t.Fatalf("detail %q", first(p).Detail)
		}
		if stub.Script() != nil {
			t.Fatal("an invalid script was sent")
		}
	})

	t.Run("objects_returns_sorted_keys", func(t *testing.T) {
		_, _, env := startStore(t,
			fakeservertest.Object{Key: "exports/b.csv", Size: 5, SHA256: "bb"},
			fakeservertest.Object{Key: "img/x.png", Size: 9, SHA256: "xx"},
			fakeservertest.Object{Key: "exports/a.csv", Size: 3, SHA256: "aa"},
		)
		var all, some []rqfake.StoredObject
		code, p := runPart(t, "fake:store", env, func(t *rqkit.T) {
			f := rqfake.Store(t, "bucket")
			all, some = f.Objects(""), f.Objects("exports/")
		})
		if code != 0 {
			t.Fatalf("exit %d %+v", code, p.Stages)
		}
		if len(all) != 3 || all[0].Key != "exports/a.csv" || all[1].Key != "exports/b.csv" || all[2].Key != "img/x.png" {
			t.Fatalf("all %+v", all)
		}
		if all[0].Size != 3 || all[0].SHA256 != "aa" {
			t.Fatalf("first %+v", all[0])
		}
		if len(some) != 2 || some[1].Key != "exports/b.csv" {
			t.Fatalf("some %+v", some)
		}
	})

	t.Run("calls_for_one_key", func(t *testing.T) {
		_, srv, env := startStore(t)
		storeCall(t, srv, "PUT", "a.csv", map[string]string{"Bytes-In": "4", "Bytes-Out": "0", "Sig": "ok"})
		storeCall(t, srv, "GET", "b.csv", map[string]string{"Bytes-Out": "7", "Sig": "none"})
		storeCall(t, srv, "DELETE", "a.csv", map[string]string{"Sig": "expired"})
		var got []rqfake.StoreCall
		code, p := runPart(t, "fake:store", env, func(t *rqkit.T) { got = rqfake.Store(t, "bucket").Calls("a.csv") })
		if code != 0 {
			t.Fatalf("exit %d %+v", code, p.Stages)
		}
		if len(got) != 2 {
			t.Fatalf("%d calls", len(got))
		}
		a, b := got[0], got[1]
		if a.Method != "PUT" || a.Status != 202 || a.BytesIn != 4 || a.BytesOut != 0 || a.Sig != rqfake.SigOK {
			t.Fatalf("first %+v", a)
		}
		if b.Method != "DELETE" || b.Sig != rqfake.SigExpired || a.AtMs > b.AtMs {
			t.Fatalf("second %+v", b)
		}
	})

	t.Run("a_call_with_no_sig_reads_as_none", func(t *testing.T) {
		_, srv, env := startStore(t)
		storeCall(t, srv, "GET", "a.csv", nil)
		var got []rqfake.StoreCall
		code, p := runPart(t, "fake:store", env, func(t *rqkit.T) { got = rqfake.Store(t, "bucket").Calls("a.csv") })
		if code != 0 || len(got) != 1 || got[0].Sig != rqfake.SigNone {
			t.Fatalf("exit %d %+v got %+v", code, p.Stages, got)
		}
	})

	t.Run("refuse_accept_and_reset_work_as_on_http", func(t *testing.T) {
		_, srv, env := startStore(t)
		storeCall(t, srv, "GET", "a.csv", nil)
		var left int
		code, p := runPart(t, "fake:store", env, func(t *rqkit.T) {
			f := rqfake.Store(t, "bucket")
			f.Refuse()
			f.Accept()
			f.Reset()
			left = len(f.Calls("a.csv"))
		})
		if code != 0 || left != 0 {
			t.Fatalf("exit %d %+v left %d", code, p.Stages, left)
		}
	})

	t.Run("counters_come_from_the_generic_client", func(t *testing.T) {
		_, _, env := startStore(t)
		var c map[string]any
		code, p := runPart(t, "fake:store", env, func(t *rqkit.T) { c = rqfake.Store(t, "bucket").Counters() })
		if code != 0 || c["profile"] == nil {
			t.Fatalf("exit %d %+v counters %v", code, p.Stages, c)
		}
	})

	t.Run("wrong_kind_is_author_bug", func(t *testing.T) {
		_, _, env := startHTTP(t)
		code, p := runPart(t, "fake:http", env, func(t *rqkit.T) { rqfake.Store(t, "carrier") })
		wantError(t, code, first(p), "rq.error.tester_panic")
	})

	t.Run("never_touches_public_port", func(t *testing.T) {
		stub, srv, env := startStore(t)
		storeCall(t, srv, "GET", "a.csv", nil)
		before := stub.PublicHits()
		code, p := runPart(t, "fake:store", env, func(t *rqkit.T) {
			f := rqfake.Store(t, "bucket")
			f.Load(seedScript())
			f.Objects("")
			f.Calls("a.csv")
			f.Reset()
		})
		if code != 0 || stub.PublicHits() != before {
			t.Fatalf("exit %d %+v hits %d", code, p.Stages, stub.PublicHits()-before)
		}
	})
}
