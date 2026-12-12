package rqfake

import (
	"net/http"
	"net/url"
	"sort"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/storescript"
)

type StoreFake struct {
	*Fake
}

func Store(t *rqkit.T, name string) *StoreFake {
	f := Open(t, name)
	if f.Kind != "store" {
		misuse(t, "%s is a %q Fake, not a store one", name, f.Kind)
	}
	return &StoreFake{f}
}

func (s *StoreFake) Load(sc storescript.Script) {
	if errs := storescript.Validate(sc); len(errs) > 0 {
		for _, e := range errs {
			s.t.Detail("%s", e.Error())
		}
		s.t.Error(rqkit.MsgFakeScriptInvalid, rqkit.P{"fake": s.name})
	}
	raw, err := storescript.Marshal(sc)
	if err != nil {
		misuse(s.t, "the script is not valid JSON: %v", err)
	}
	s.Script(raw)
}

func (s *StoreFake) Refuse() { s.Control("refuse", nil) }

func (s *StoreFake) Accept() { s.Control("accept", nil) }

type StoredObject struct {
	Key    string `json:"key"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

func (s *StoreFake) Objects(prefix string) []StoredObject {
	var out struct {
		Keys []StoredObject `json:"keys"`
	}
	s.do(http.MethodGet, "/_rq/objects?prefix="+url.QueryEscape(prefix), nil, &out)
	sort.Slice(out.Keys, func(i, j int) bool { return out.Keys[i].Key < out.Keys[j].Key })
	return out.Keys
}

type Sig string

const (
	SigNone    Sig = "none"
	SigOK      Sig = "ok"
	SigMissing Sig = "missing"
	SigBad     Sig = "bad"
	SigExpired Sig = "expired"
)

type StoreCall struct {
	Method   string
	Status   int
	BytesIn  int64
	BytesOut int64
	Sig      Sig
	AtMs     int64
}

func (s *StoreFake) Calls(key string) []StoreCall {
	var out []StoreCall
	for _, e := range s.RequestsWait(0, callsWaitDone) {
		if k, _ := e.Extra["key"].(string); k != key {
			continue
		}
		c := StoreCall{Method: e.Request.Method, Status: e.Response.Status, Sig: SigNone, AtMs: e.TMs}
		if n, ok := e.Extra["bytes_in"].(float64); ok {
			c.BytesIn = int64(n)
		}
		if n, ok := e.Extra["bytes_out"].(float64); ok {
			c.BytesOut = int64(n)
		}
		if v, ok := e.Extra["sig"].(string); ok && v != "" {
			c.Sig = Sig(v)
		}
		out = append(out, c)
	}
	return out
}
