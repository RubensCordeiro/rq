package rqkit_test

import (
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

func mustPanicNaming(t *testing.T, code string, f func()) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Errorf("%s: want a panic at start-up", code)
			return
		}
		if !strings.Contains(r.(string), code) {
			t.Errorf("panic %q does not name the code %q", r, code)
		}
	}()
	f()
}

func TestMsgStopsAtStartUpOnUnknownKind(t *testing.T) {
	mustPanicNaming(t, "bad_kind", func() { rqkit.Msg("bad_kind", "took {t:seconds}") })
}

func TestMsgStopsAtStartUpOnBrokenTemplates(t *testing.T) {
	cases := map[string]string{
		"repeated_name": "{a:int} and {a:int}",
		"open_brace":    "took {t:ms",
		"close_brace":   "took t:ms}",
		"nested_brace":  "took {{t:ms}}",
		"missing_kind":  "took {t}",
		"empty_name":    "took {:int}",
	}
	for code, tpl := range cases {
		mustPanicNaming(t, code, func() { rqkit.Msg(code, tpl) })
	}
}

func TestMsgRefusesBadChallengeCodes(t *testing.T) {
	for _, code := range []string{"Ab_c", "ab", "1abc", "a-bc", "rq.mine", "rq.", strings.Repeat("a", 49), ""} {
		mustPanicNaming(t, code, func() { rqkit.Msg(code, "x") })
	}
	rqkit.Msg("abc", "x")
	rqkit.Msg(strings.Repeat("a", 48), "x")
}

func TestMsgTipSetsEnglishTip(t *testing.T) {
	base := rqkit.Msg("slow_query", "took {took:ms} in {requests:int} requests")
	m := base.Tip("check the index")
	e := m.Entry()
	if e.Tip != "check the index" {
		t.Errorf("tip: %q", e.Tip)
	}
	if base.Entry().Tip != "" {
		t.Error("Tip must not change the message it is called on")
	}
	if e.EN != "took {took} in {requests} requests" {
		t.Errorf("en: %q", e.EN)
	}
	if e.Params["took"] != "ms" || e.Params["requests"] != "int" || len(e.Params) != 2 {
		t.Errorf("params: %v", e.Params)
	}
}

func TestMsgEntryRendersThroughResults(t *testing.T) {
	m := rqkit.Msg("slow_query", "took {took:ms}")
	c := results.Catalog{Messages: map[string]results.CatalogEntry{m.Code(): m.Entry()}}
	got, err := results.Render(c, "slow_query", map[string]any{"took": 2500}, "en")
	if err != nil || got != "took 2,500 ms" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestCheckMessagesRefusesTwoMessagesWithOneCode(t *testing.T) {
	a := rqkit.Msg("same_code", "one")
	b := rqkit.Msg("same_code", "two")
	err := rqkit.CheckMessages(a, b)
	if err == nil || !strings.Contains(err.Error(), "same_code") {
		t.Errorf("want an error naming same_code, got %v", err)
	}
	if err := rqkit.CheckMessages(a, rqkit.Msg("other_code", "x")); err != nil {
		t.Error(err)
	}
}

func TestBuiltinMessagesExistAndRender(t *testing.T) {
	cases := []struct {
		m      rqkit.Message
		code   string
		params map[string]any
	}{
		{rqkit.MsgTimeout, "rq.timeout", map[string]any{"limit": 1000}},
		{rqkit.MsgHTTPRefused, "rq.http.refused", map[string]any{"service": "app"}},
		{rqkit.MsgHTTPStatus, "rq.http.status", map[string]any{"method": "GET", "path": "/", "got": 1, "want": 2}},
		{rqkit.MsgHTTPBadJSON, "rq.http.bad_json", map[string]any{"path": "/"}},
		{rqkit.MsgNotRunEarlierStage, "rq.not_run.earlier_stage", nil},
		{rqkit.MsgNotRunBudget, "rq.not_run.budget", nil},
		{rqkit.MsgNotRunMachine, "rq.not_run.machine", nil},
		{rqkit.MsgMachineTooSlow, "rq.error.machine_too_slow", map[string]any{"req": "S1.R1"}},
		{rqkit.MsgTesterTimeout, "rq.error.tester_timeout", map[string]any{"req": "S1.R1"}},
		{rqkit.MsgTesterPanic, "rq.error.tester_panic", map[string]any{"req": "S1.R1"}},
		{rqkit.MsgChannelUndeclared, "rq.error.channel_undeclared", map[string]any{"channel": "sql"}},
		{rqkit.MsgExecUnreachable, "rq.exec.unreachable", map[string]any{"machine": "box"}},
		{rqkit.MsgExecHostkey, "rq.error.exec_hostkey", map[string]any{"machine": "box"}},
		{rqkit.MsgExecAuth, "rq.error.exec_auth", map[string]any{"machine": "box"}},
		{rqkit.MsgExecFileMissing, "rq.exec.file_missing", map[string]any{"path": "/work/out.txt"}},
		{rqkit.MsgExecAsRefused, "rq.error.exec_as_refused", map[string]any{"machine": "box", "as": "root"}},

		{rqkit.MsgNetRefused, "rq.net.refused", map[string]any{"addr": "127.0.0.1:8080"}},
		{rqkit.MsgNetReset, "rq.net.reset", map[string]any{"addr": "127.0.0.1:8080"}},
		{rqkit.MsgNetShortRead, "rq.net.short_read", map[string]any{"got": 4, "want": 10}},
		{rqkit.MsgNetClosedEarly, "rq.net.closed_early", map[string]any{"got": 4, "want": 10}},
		{rqkit.MsgNetNoDelimiter, "rq.net.no_delimiter", map[string]any{"got": 7}},
		{rqkit.MsgNetTLSUntrusted, "rq.net.tls_untrusted", map[string]any{}},
		{rqkit.MsgNetTLSName, "rq.net.tls_name", map[string]any{"want": "app.test"}},
		{rqkit.MsgNetTLSExpired, "rq.net.tls_expired", map[string]any{}},
		{rqkit.MsgNetTLSVersion, "rq.net.tls_version", map[string]any{"got": "1.2", "want": "1.3 or newer"}},

		{rqkit.MsgExecStartFailed, "rq.exec.start_failed", map[string]any{"machine": "box", "exit_code": 1}},
		{rqkit.MsgExecNotListening, "rq.exec.not_listening", map[string]any{"port": "8080", "limit": 5000}},

		{rqkit.MsgFakeUnreachable, "rq.error.fake_unreachable", map[string]any{"fake": "mailer"}},
		{rqkit.MsgFakeTooOld, "rq.error.fake_too_old", map[string]any{"fake": "mailer", "version": "1.0.0", "min_version": "1.2.0"}},
		{rqkit.MsgFakeScriptInvalid, "rq.error.fake_script_invalid", map[string]any{"fake": "mailer"}},
		{rqkit.MsgFakeLogDropped, "rq.error.fake_log_dropped", map[string]any{"fake": "mailer", "dropped": 3}},
	}
	for _, c := range cases {
		if c.m.Code() != c.code {
			t.Errorf("code %q, want %q", c.m.Code(), c.code)
		}
		if _, err := results.Render(results.Catalog{}, c.code, c.params, "en"); err != nil {
			t.Errorf("%s: %v", c.code, err)
		}
	}
}
