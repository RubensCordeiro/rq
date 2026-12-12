package rqfake

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/httpscript"
)

const callsWaitDone = time.Second

type HTTPFake struct {
	*Fake
}

func HTTP(t *rqkit.T, name string) *HTTPFake {
	f := Open(t, name)
	if f.Kind != "http" {
		misuse(t, "%s is a %q Fake, not an http one", name, f.Kind)
	}
	return &HTTPFake{f}
}

func (h *HTTPFake) Load(s httpscript.Script) {
	h.invalid(httpscript.Validate(s))
	raw, err := httpscript.Marshal(s)
	if err != nil {
		misuse(h.t, "the script is not valid JSON: %v", err)
	}
	h.Script(raw)
}

func (h *HTTPFake) PutRaw(doc []byte) {
	s, err := httpscript.Decode(doc)
	if err != nil {
		h.t.Detail("%s", err.Error())
		h.t.Error(rqkit.MsgFakeScriptInvalid, rqkit.P{"fake": h.name})
	}
	h.invalid(httpscript.Validate(s))
	h.Script(doc)
}

func (h *HTTPFake) invalid(errs []httpscript.Error) {
	if len(errs) == 0 {
		return
	}
	for _, e := range errs {
		h.t.Detail("%s", e.Error())
	}
	h.t.Error(rqkit.MsgFakeScriptInvalid, rqkit.P{"fake": h.name})
}

func (h *HTTPFake) SetProfile(name string) {
	h.Control("set_profile", map[string]any{"profile": name})
}

func (h *HTTPFake) Refuse() { h.Control("refuse", nil) }

func (h *HTTPFake) Accept() { h.Control("accept", nil) }

type Call struct {
	Method  string
	Path    string
	Query   string
	Status  int
	Step    int
	Profile string
	Verify  string
	AtMs    int64

	t       *rqkit.T
	headers map[string][]string
	body    any
}

func (c Call) Header(name string) string {
	if v := c.headers[strings.ToLower(name)]; len(v) > 0 {
		return v[0]
	}
	return ""
}

func (c Call) JSON(v any) {
	if c.body == nil {
		misuse(c.t, "the %s %s call has no JSON body to read", c.Method, c.Path)
	}
	raw, err := json.Marshal(c.body)
	if err == nil {
		err = json.Unmarshal(raw, v)
	}
	if err != nil {
		misuse(c.t, "the body of the %s %s call does not fit the type given to JSON: %v", c.Method, c.Path, err)
	}
}

func (h *HTTPFake) Calls(routeID string) []Call {
	var out []Call
	for _, e := range h.RequestsWait(0, callsWaitDone) {
		if e.Response.Scenario == nil || *e.Response.Scenario != routeID {
			continue
		}
		c := Call{
			Method: e.Request.Method, Path: e.Request.Path, Query: e.Request.Query,
			Status: e.Response.Status, AtMs: e.TMs,
			t: h.t, headers: e.Request.Headers, body: e.Request.Body,
		}
		if e.Response.Step != nil {
			c.Step = *e.Response.Step
		}
		c.Profile, _ = e.Extra["profile"].(string)
		c.Verify, _ = e.Extra["verify"].(string)
		out = append(out, c)
	}
	return out
}

func (h *HTTPFake) Gaps(routeID string) []int64 {
	calls := h.Calls(routeID)
	var gaps []int64
	for i := 1; i < len(calls); i++ {
		gaps = append(gaps, calls[i].AtMs-calls[i-1].AtMs)
	}
	return gaps
}

func (h *HTTPFake) Count(routeID string) int {
	routes, _ := h.Counters()["routes"].(map[string]any)
	route, _ := routes[routeID].(map[string]any)
	calls, _ := route["calls"].(float64)
	return int(calls)
}
