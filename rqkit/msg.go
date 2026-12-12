package rqkit

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/RubensCordeiro/rq/rqkit/results"
)

var challengeCode = regexp.MustCompile(`^[a-z][a-z0-9_]{2,47}$`)

type Message struct {
	code  string
	entry results.CatalogEntry
}

func Msg(code, template string) Message {
	if strings.HasPrefix(code, "rq.") {
		panic(fmt.Sprintf("rqkit.Msg: code %q is reserved: codes that start with rq. belong to rqkit", code))
	}
	if !challengeCode.MatchString(code) {
		panic(fmt.Sprintf("rqkit.Msg: code %q must match %s", code, challengeCode))
	}
	return newMessage(code, template)
}

func newMessage(code, template string) Message {
	e, err := results.EntryFromTemplate(template)
	if err != nil {
		panic(fmt.Sprintf("rqkit.Msg: code %q: %v", code, err))
	}
	return Message{code: code, entry: e}
}

func (m Message) Tip(text string) Message {
	m.entry.Tip = text
	return m
}

func (m Message) Code() string { return m.code }

func (m Message) Entry() results.CatalogEntry {
	p := make(map[string]string, len(m.entry.Params))
	for k, v := range m.entry.Params {
		p[k] = v
	}
	e := m.entry
	e.Params = p
	return e
}

func CheckMessages(msgs ...Message) error {
	seen := map[string]bool{}
	for _, m := range msgs {
		if seen[m.code] {
			return fmt.Errorf("two messages use the code %q", m.code)
		}
		seen[m.code] = true
	}
	return nil
}

func builtinMsg(code string) Message {
	e, ok := results.BuiltinEntry(code)
	if !ok {
		panic(fmt.Sprintf("rqkit: built-in code %q is not in results.Builtin", code))
	}
	return Message{code: code, entry: e}
}

var (
	MsgTimeout            = builtinMsg("rq.timeout")
	MsgHTTPRefused        = builtinMsg("rq.http.refused")
	MsgHTTPStatus         = builtinMsg("rq.http.status")
	MsgHTTPBadJSON        = builtinMsg("rq.http.bad_json")
	MsgNotRunEarlierStage = builtinMsg("rq.not_run.earlier_stage")
	MsgNotRunBudget       = builtinMsg("rq.not_run.budget")
	MsgNotRunMachine      = builtinMsg("rq.not_run.machine")
	MsgNotRunIntegrity    = builtinMsg("rq.not_run.integrity")
	MsgTesterTimeout      = builtinMsg("rq.error.tester_timeout")
	MsgMachineTooSlow     = builtinMsg("rq.error.machine_too_slow")
	MsgTesterPanic        = builtinMsg("rq.error.tester_panic")
	MsgChannelUndeclared  = builtinMsg("rq.error.channel_undeclared")
	MsgExecUnreachable    = builtinMsg("rq.exec.unreachable")
	MsgExecFileMissing    = builtinMsg("rq.exec.file_missing")
	MsgExecHostkey        = builtinMsg("rq.error.exec_hostkey")
	MsgExecAuth           = builtinMsg("rq.error.exec_auth")

	MsgFilesMissing        = builtinMsg("rq.files.missing")
	MsgFilesSectionMissing = builtinMsg("rq.files.section_missing")
	MsgFilesOutsideRepo    = builtinMsg("rq.files.outside_repo")
	MsgFilesNotAFile       = builtinMsg("rq.files.not_a_file")
	MsgFilesTooLarge       = builtinMsg("rq.files.too_large")
	MsgExecAsRefused       = builtinMsg("rq.error.exec_as_refused")

	MsgFactsChanged      = builtinMsg("rq.error.facts_changed")
	MsgProbePlayerFailed = builtinMsg("rq.probe.player_failed")
	MsgProbeSkipped      = builtinMsg("rq.probe.skipped")
	MsgProbeFailed       = builtinMsg("rq.error.probe_failed")

	MsgNetRefused     = builtinMsg("rq.net.refused")
	MsgNetReset       = builtinMsg("rq.net.reset")
	MsgNetShortRead   = builtinMsg("rq.net.short_read")
	MsgNetClosedEarly = builtinMsg("rq.net.closed_early")
	MsgNetNoDelimiter = builtinMsg("rq.net.no_delimiter")

	MsgNetTLSUntrusted = builtinMsg("rq.net.tls_untrusted")
	MsgNetTLSName      = builtinMsg("rq.net.tls_name")
	MsgNetTLSExpired   = builtinMsg("rq.net.tls_expired")
	MsgNetTLSVersion   = builtinMsg("rq.net.tls_version")

	MsgExecStartFailed  = builtinMsg("rq.exec.start_failed")
	MsgExecNotListening = builtinMsg("rq.exec.not_listening")

	MsgFakeUnreachable   = builtinMsg("rq.error.fake_unreachable")
	MsgFakeTooOld        = builtinMsg("rq.error.fake_too_old")
	MsgFakeScriptInvalid = builtinMsg("rq.error.fake_script_invalid")
	MsgFakeLogDropped    = builtinMsg("rq.error.fake_log_dropped")
)
