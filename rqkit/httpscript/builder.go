package httpscript

import (
	"encoding/json"
	"maps"
)

const (
	BehaviorNormal   = "normal"
	BehaviorHang     = "hang"
	BehaviorReset    = "reset"
	BehaviorSlowBody = "slow_body"
)

// Get starts a route for GET path. Chain ID, When and Respond on it.
func Get(path string) Route { return Route{Method: "GET", Path: path} }

// Post starts a route for POST path, for example Post("/rates").ID("rate").Respond(Status(200)).
func Post(path string) Route   { return Route{Method: "POST", Path: path} }
func Put(path string) Route    { return Route{Method: "PUT", Path: path} }
func Patch(path string) Route  { return Route{Method: "PATCH", Path: path} }
func Delete(path string) Route { return Route{Method: "DELETE", Path: path} }
func Any(path string) Route    { return Route{Method: "*", Path: path} }

func (r Route) ID(id string) Route          { r.RouteID = id; return r }
func (r Route) ETag(v string) Route         { r.ETagValue = v; return r }
func (r Route) BodyParse(mode string) Route { r.ParseMode = mode; return r }

func (r Route) VerifyHMAC(header, secretEnv, prefix, over string) Route {
	r.Verify = &Verify{HMACSHA256: &HMAC{Header: header, SecretEnv: secretEnv, Prefix: prefix, Over: over}}
	return r
}

func (r Route) When(guards ...Guard) Route {
	w := &When{}
	if r.Guard != nil {
		w = r.Guard.clone()
	}
	for _, g := range guards {
		g(w)
	}
	r.Guard = w
	return r
}

func (r Route) Respond(entries ...Entry) Route {
	r.Replies = append(append([]Entry(nil), r.Replies...), entries...)
	return r
}

type Guard func(*When)

func Query(name, value string) Guard {
	return func(w *When) {
		if w.Query == nil {
			w.Query = map[string]string{}
		}
		w.Query[name] = value
	}
}

func Header(name, value string) Guard {
	return func(w *When) {
		if w.Headers == nil {
			w.Headers = map[string]string{}
		}
		w.Headers[name] = value
	}
}

func JSON(key string, value any) Guard {
	return func(w *When) {
		if w.JSON == nil {
			w.JSON = map[string]any{}
		}
		w.JSON[key] = value
	}
}

func (w *When) clone() *When {
	return &When{Query: maps.Clone(w.Query), Headers: maps.Clone(w.Headers), JSON: maps.Clone(w.JSON)}
}

// Status starts a respond entry with this HTTP status code.
func Status(code int) Entry { return Entry{Status: code} }

func (e Entry) Ptr() *Entry { return &e }

func (e Entry) Times(n int) Entry { e.Repeat = &n; return e }

func (e Entry) Header(name, value string) Entry {
	h := maps.Clone(e.Headers)
	if h == nil {
		h = map[string]string{}
	}
	h[name] = value
	e.Headers = h
	return e
}

func (e Entry) JSON(raw string) Entry { e.JSONBody = json.RawMessage(raw); return e }
func (e Entry) Text(s string) Entry   { e.TextBody = &s; return e }
func (e Entry) BodyB64(s string) Entry {
	e.Base64 = &s
	return e
}
func (e Entry) Delay(ms int) Entry { e.DelayMS = ms; return e }
func (e Entry) Hang() Entry        { e.Behavior = BehaviorHang; return e }
func (e Entry) Reset() Entry       { e.Behavior = BehaviorReset; return e }
func (e Entry) SlowBody(bytesPerS int) Entry {
	e.Behavior = BehaviorSlowBody
	e.BytesPerS = bytesPerS
	return e
}
