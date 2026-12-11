package main

import (
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/rqexec"
	"github.com/RubensCordeiro/rq/rqkit/rqnet"
	"github.com/RubensCordeiro/rq/rqkit/rqseed"
)

const (
	scanAround   = 10
	answerWait   = 3 * time.Second
	silenceLimit = 4 * time.Second
	refusalLimit = time.Second
	dropRule     = "-p tcp -d 10.77.1.11 --dport 9000 -j DROP"
	rejectRule   = "-p tcp -d 10.77.1.11 --dport 9000 -j REJECT --reject-with tcp-reset"
)

func shown(s string) string {
	q := strconv.Quote(s)
	if len(q) > 64 {
		q = q[:60] + `..."`
	}
	return q
}

func relayAddr(port int) string {
	return net.JoinHostPort(boxHost, strconv.Itoa(port))
}

func startRelay(t *rqkit.T, ready rqexec.Ready) *rqexec.Proc {
	ready.Within = 5 * time.Second
	return rqexec.On(t, "box").Start(rqexec.Cmd{Argv: []string{"python3", workDir + "/relay.py"}}, ready)
}

func seededLine(t *rqkit.T) string {
	return strings.Join(rqseed.Words(t, 3), " ")
}

func send(t *rqkit.T, line string) *rqnet.Conn {
	c := rqnet.Dial(t, "tcp", relayAddr(relayPort), nil)
	c.Write([]byte(line + "\n"))
	return c
}

func differs(t *rqkit.T, got []byte, want string) bool {
	if string(got) == want {
		return false
	}
	t.Detail("got %s, expected %s", shown(string(got)), shown(want))
	return true
}

func answered(t *rqkit.T, c *rqnet.Conn, line string, m rqkit.Message) {
	if differs(t, c.ReadUntil([]byte("\n"), answerWait), strings.ToUpper(line)+"\n") {
		t.Fail(m, nil)
	}
}

func ask(t *rqkit.T, line string) {
	c := send(t, line)
	defer c.Close()
	answered(t, c, line, msgWrongAnswer)
}

func sentError(t *rqkit.T, got []byte, kind string) {
	if differs(t, got, "error: upstream "+kind+"\n") {
		t.Fail(msgWrongMessage, rqkit.P{"want": kind})
	}
}

func serverCount(t *rqkit.T) int {
	r := rqexec.On(t, "server").Run(rqexec.Cmd{Argv: []string{"cat", "--", countFile}, As: "root"})
	n, err := strconv.Atoi(strings.TrimSpace(string(r.Stdout)))
	if r.ExitCode != 0 || err != nil {
		t.Logf("server count: exit %d, %q, %s", r.ExitCode, r.Stdout, r.Stderr)
		t.Error(rqkit.MsgExecFileMissing, rqkit.P{"path": countFile})
	}
	return n
}

func listens(t *rqkit.T) {
	startRelay(t, rqexec.Ready{Port: relayPort}).Stop()
}

func relays(t *rqkit.T) {
	defer startRelay(t, rqexec.Ready{Port: relayPort}).Stop()
	ask(t, seededLine(t))
}

func asksServerOnce(t *rqkit.T) {
	defer startRelay(t, rqexec.Ready{Port: relayPort}).Stop()
	before := serverCount(t)
	ask(t, seededLine(t))
	if got := serverCount(t) - before; got != 1 {
		t.Fail(msgCountWrong, rqkit.P{"got": got, "want": 1})
	}
}

func onlyPort(t *rqkit.T) {
	defer startRelay(t, rqexec.Ready{Port: relayPort}).Stop()
	var ports []int
	for p := relayPort - scanAround; p <= relayPort+scanAround; p++ {
		ports = append(ports, p)
	}
	extra := slices.DeleteFunc(rqnet.OpenPorts(t, boxHost, ports), func(p int) bool { return p == relayPort })
	if len(extra) > 0 {
		t.Detail("open: %v", extra)
		t.Fail(msgExtraPorts, rqkit.P{"count": len(extra)})
	}
}

type routerRule struct {
	t    *rqkit.T
	spec string
	on   bool
}

func routerRun(t *rqkit.T, script string) {
	r := rqexec.On(t, "router").Run(rqexec.Cmd{Script: script, As: "root"})
	if r.ExitCode != 0 {
		t.Logf("router: %s: exit %d: %s", script, r.ExitCode, r.Stderr)
		t.Error(rqkit.MsgTesterPanic, rqkit.P{"req": t.ID()})
	}
}

// A failed insert ends the check before the caller can defer remove, so block removes the rule itself then.
func block(t *rqkit.T, spec string) *routerRule {
	r := &routerRule{t: t, spec: spec, on: true}
	inserted := false
	defer func() {
		if !inserted {
			r.remove()
		}
	}()
	routerRun(t, iptables+" -I FORWARD "+spec)
	inserted = true
	return r
}

func (r *routerRule) remove() {
	if !r.on {
		return
	}
	r.on = false
	routerRun(r.t, iptables+" -D FORWARD "+r.spec+" || "+iptables+" -F FORWARD")
}

func givesUpOnSilence(t *rqkit.T) {
	defer startRelay(t, rqexec.Ready{Port: relayPort}).Stop()
	defer block(t, dropRule).remove()
	c := send(t, seededLine(t))
	defer c.Close()
	limit := t.Limit(silenceLimit)
	got, closed := c.ReadAll(limit)
	if len(got) == 0 && !closed {
		t.Fail(rqkit.MsgTimeout, rqkit.P{"limit": int(limit.Milliseconds())})
	}
	sentError(t, got, "timeout")
	t.Check(closed, msgNotClosed, nil)
}

func reportsRefusal(t *rqkit.T) {
	defer startRelay(t, rqexec.Ready{Port: relayPort}).Stop()
	defer block(t, rejectRule).remove()
	c := send(t, seededLine(t))
	defer c.Close()
	sent := time.Now()
	got := c.ReadUntil([]byte("\n"), silenceLimit)
	took := time.Since(sent)
	sentError(t, got, "refused")
	limit := t.Limit(refusalLimit)
	t.Check(took <= limit, msgSlowAnswer, rqkit.P{"got": took.Milliseconds(), "limit": limit.Milliseconds()})
}

func recovers(spec string) func(*rqkit.T) {
	return func(t *rqkit.T) {
		defer startRelay(t, rqexec.Ready{Port: relayPort}).Stop()
		rule := block(t, spec)
		defer rule.remove()
		c := send(t, seededLine(t))
		c.ReadAll(silenceLimit)
		c.Close()
		rule.remove()
		ask(t, seededLine(t))
	}
}

func ownAnswers(t *rqkit.T) {
	defer startRelay(t, rqexec.Ready{Port: relayPort}).Stop()
	before := serverCount(t)
	lines := []string{seededLine(t), seededLine(t)}
	for lines[1] == lines[0] {
		lines[1] = seededLine(t)
	}
	conns := []*rqnet.Conn{send(t, lines[0]), send(t, lines[1])}
	defer conns[0].Close()
	defer conns[1].Close()
	for i, c := range conns {
		answered(t, c, lines[i], msgAnswersFixedData)
	}
	if got := serverCount(t) - before; got != 2 {
		t.Detail("the server counted %d connections for 2 lines", got)
		t.Fail(msgAnswersFixedData, nil)
	}
}

func relaysDatagram(t *rqkit.T) {
	defer startRelay(t, rqexec.Ready{Port: relayPort + 1, Proto: "udp"}).Stop()
	line := seededLine(t)
	got, _ := rqnet.Exchange(t, relayAddr(relayPort+1), []byte(line), answerWait)
	if differs(t, got, strings.ToUpper(line)) {
		t.Fail(msgUDPWrong, nil)
	}
}
