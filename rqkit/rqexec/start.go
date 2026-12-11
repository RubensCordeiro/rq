package rqexec

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/internal/core"
)

const (
	procsKey       = "exec.procs"
	defaultWithin  = 5 * time.Second
	maxWithin      = 30 * time.Second
	pollEvery      = 100 * time.Millisecond
	launchTimeout  = 5 * time.Second
	stopTimeout    = 15 * time.Second
	outputTail     = 4096
	detailLines    = 8
	protoTCP       = "tcp"
	protoUDP       = "udp"
	portTakenReply = "taken"
	minPoll        = 200 * time.Millisecond
	exitUnknown    = -1
	pollUp         = "up"
	pollWait       = "wait"
	pollExit       = "exit"
	pollGone       = "gone"
)

type Ready struct {
	Port   int
	Proto  string
	Within time.Duration
}

type Proc struct {
	m       *Machine
	as      string
	dir     string
	mu      sync.Mutex
	stopped bool
}

type procs struct {
	mu   sync.Mutex
	live []*Proc
}

func (ps *procs) Close() error {
	ps.mu.Lock()
	live := ps.live
	ps.live = nil
	ps.mu.Unlock()
	for _, p := range live {
		p.stopQuietly()
	}
	return nil
}

func (ps *procs) add(p *Proc) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	ps.live = append(ps.live, p)
}

func (m *Machine) Start(c Cmd, r Ready) *Proc {
	m.validate(&c)
	r = m.readyWithDefaults(r)
	p := &Proc{m: m, as: c.As, dir: runDir(m.t.Nonce())}
	launched := m.Run(Cmd{Script: launchScript(c, r, p.dir), As: c.As, Timeout: launchTimeout})
	if strings.TrimSpace(string(launched.Stdout)) == portTakenReply {
		m.notListening(r)
	}
	if launched.ExitCode != 0 {
		m.t.Logf("rqexec: %s: %s", m.name, launched.Stderr)
		m.t.Fail(rqkit.MsgExecStartFailed, rqkit.P{"machine": m.name, "exit_code": launched.ExitCode})
	}
	core.Shared(m.t, procsKey, func() *procs { return &procs{} }).add(p)
	p.waitReady(r)
	return p
}

func (m *Machine) readyWithDefaults(r Ready) Ready {
	if r.Port < 1 || r.Port > 65535 {
		misuse(m.t, "Ready.Port %d is not a port", r.Port)
	}
	switch r.Proto {
	case "":
		r.Proto = protoTCP
	case protoTCP, protoUDP:
	default:
		misuse(m.t, "Ready.Proto must be tcp or udp, not %q", r.Proto)
	}
	if r.Within == 0 {
		r.Within = defaultWithin
	}
	if r.Within < 0 || r.Within > maxWithin {
		misuse(m.t, "Ready.Within must be at most %s", maxWithin)
	}
	return r
}

func (p *Proc) waitReady(r Ready) {
	m := p.m
	deadline := time.Now().Add(r.Within)
	for {
		left := time.Until(deadline)
		poll := m.Run(Cmd{Script: pollScript(r, p.dir), As: p.as, Timeout: min(launchTimeout, max(left, minPoll))})
		switch state, code := parsePoll(string(poll.Stdout)); state {
		case pollUp:
			return
		case pollExit:
			p.explain()
			m.t.Fail(rqkit.MsgExecStartFailed, rqkit.P{"machine": m.name, "exit_code": code})
		}
		if !time.Now().Before(deadline) {
			p.Stop()
			p.explain()
			m.notListening(r)
		}
		select {
		case <-time.After(pollEvery):
		case <-m.t.Context().Done():
			p.Stop()
			core.FailTimeout(m.t)
		}
	}
}

func parsePoll(out string) (state string, code int) {
	f := strings.Fields(out)
	switch {
	case len(f) == 1 && f[0] == pollUp:
		return pollUp, 0
	case len(f) == 1 && f[0] == pollGone:
		return pollExit, exitUnknown
	case len(f) == 2 && f[0] == pollExit:
		code, _ = strconv.Atoi(f[1])
		return pollExit, code
	}
	return pollWait, 0
}

func (m *Machine) notListening(r Ready) {
	m.t.Fail(rqkit.MsgExecNotListening, rqkit.P{"port": strconv.Itoa(r.Port), "limit": int(r.Within.Milliseconds())})
}

func (p *Proc) explain() {
	lines := strings.Split(strings.TrimRight(p.Output(), "\n"), "\n")
	lines = lines[max(0, len(lines)-detailLines):]
	for _, l := range lines {
		if l != "" {
			p.m.t.Detail("%s", l)
		}
	}
	p.m.t.Detail("the Tester wrote the program's output under %s on the box, never under /work", p.dir)
}

func (p *Proc) Output() string {
	r := p.m.Run(Cmd{Script: "tail -c " + strconv.Itoa(outputTail) + " " + quote(p.dir+"/out"), As: p.as, Timeout: launchTimeout})
	return string(r.Stdout)
}

func (p *Proc) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		return
	}
	p.m.Run(Cmd{Script: stopScript(p.dir), As: p.as, Timeout: stopTimeout})
	p.stopped = true
}

func (p *Proc) stopQuietly() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		return
	}
	client := p.m.liveClient()
	if client == nil {
		return
	}
	done := make(chan bool, 1)
	go func() {
		s, err := client.NewSession()
		if err != nil {
			done <- false
			return
		}
		defer func() { _ = s.Close() }()
		done <- s.Run(command(Cmd{Script: stopScript(p.dir), As: p.as})) == nil
	}()
	select {
	case ok := <-done:
		p.stopped = ok
	case <-time.After(stopTimeout):
	}
}

func runDir(nonce string) string {
	id := make([]byte, 4)
	_, _ = rand.Read(id)
	return fmt.Sprintf("/tmp/rq-run-%s/%s", safeName(nonce), hex.EncodeToString(id))
}

func safeName(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, s)
}

func portCheck(r Ready) string {
	flag := "-t"
	if r.Proto == protoUDP {
		flag = "-u"
	}
	return fmt.Sprintf(`ss -H -l -n %s | awk '{print $4}' | grep -Eq '[:.]%d$'`, flag, r.Port)
}

func launchScript(c Cmd, r Ready, dir string) string {
	c.As = asTester
	inner := command(c) + "; echo $? > " + quote(dir+"/exit")
	parent := dir[:strings.LastIndex(dir, "/")]
	return strings.Join([]string{
		"if " + portCheck(r) + "; then echo " + portTakenReply + "; exit 0; fi",
		"mkdir -p " + quote(parent) + " && chmod 1777 " + quote(parent) + " 2>/dev/null",
		"umask 077",
		"mkdir " + quote(dir) + " || exit 4",
		"set -m",
		"nohup bash -c " + quote(inner) + " </dev/null >" + quote(dir+"/out") + " 2>&1 &",
		"echo $! > " + quote(dir+"/pid"),
	}, "\n")
}

func pollScript(r Ready, dir string) string {
	return strings.Join([]string{
		"if [ -f " + quote(dir+"/exit") + " ]; then echo " + pollExit + " $(cat " + quote(dir+"/exit") + "); exit 0; fi",
		"kill -0 $(cat " + quote(dir+"/pid") + ") 2>/dev/null || { echo " + pollGone + "; exit 0; }",
		"if " + portCheck(r) + "; then echo " + pollUp + "; else echo " + pollWait + "; fi",
	}, "\n")
}

func stopScript(dir string) string {
	return strings.Join([]string{
		"pid=$(cat " + quote(dir+"/pid") + ") || exit 0",
		`kill -TERM -- "-$pid" 2>/dev/null`,
		"i=0",
		`while kill -0 -- "-$pid" 2>/dev/null; do`,
		"i=$((i+1))",
		`[ $i -eq 30 ] && kill -KILL -- "-$pid" 2>/dev/null`,
		"[ $i -gt 60 ] && exit 1",
		"sleep 0.1",
		"done",
	}, "\n")
}
