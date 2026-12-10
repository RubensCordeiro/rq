package rqexec_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/internal/sshtest"
	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/rqexec"
)

func newLab(t *testing.T) *sshtest.Lab {
	t.Helper()
	lab, err := sshtest.NewLab(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return lab
}

func startServer(t *testing.T, lab *sshtest.Lab, h sshtest.Handler) *sshtest.Server {
	t.Helper()
	s, err := sshtest.Start(lab.Key.PublicKey(), h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func reply(code int, out string) sshtest.Handler {
	return func(_ string, _ io.Reader, stdout, _ io.Writer, _ <-chan struct{}) int {
		_, _ = io.WriteString(stdout, out)
		return code
	}
}

func runChecks(t *testing.T, env map[string]string, channels string, timeout time.Duration, checks ...func(t *rqkit.T)) (int, []results.PartRequirement) {
	t.Helper()
	var reqs []rqkit.Requirement
	for i, c := range checks {
		reqs = append(reqs, rqkit.Requirement{ID: "S1.R" + string(rune('1'+i)), Title: "x", Timeout: timeout, Check: c})
	}
	tt := rqkit.Tester{
		Manifest: []byte("id: demo\nchallenge_version: 1.0.0\nkind: challenge\nchannels: [" + channels + "]\nstages:\n  - id: S1\n"),
		Stages:   []rqkit.Stage{{ID: "S1", Title: "One", Requirements: reqs}},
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
	return code, p.Stages[0].Requirements
}

func runCheck(t *testing.T, lab *sshtest.Lab, timeout time.Duration, check func(t *rqkit.T)) (int, results.PartRequirement) {
	t.Helper()
	code, reqs := runChecks(t, map[string]string{"RQ_EXEC": lab.Env()}, "exec", timeout, check)
	return code, reqs[0]
}

func TestACommandThatExitsThreeReturnsExitCodeThreeAndNoFailure(t *testing.T) {
	lab := newLab(t)
	cmds := make(chan string, 1)
	s := startServer(t, lab, func(cmd string, _ io.Reader, stdout, stderr io.Writer, _ <-chan struct{}) int {
		cmds <- cmd
		_, _ = io.WriteString(stdout, "out")
		_, _ = io.WriteString(stderr, "err")
		return 3
	})
	if err := lab.Add("box", s); err != nil {
		t.Fatal(err)
	}
	var r rqexec.Result
	code, got := runCheck(t, lab, 5*time.Second, func(t *rqkit.T) {
		r = rqexec.On(t, "box").Run(rqexec.Cmd{Argv: []string{"sh", "-c", "exit 3"}})
	})
	if code != 0 || got.Status != results.Pass {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	if r.ExitCode != 3 || string(r.Stdout) != "out" || string(r.Stderr) != "err" || r.Duration <= 0 || r.TimedOut || r.Truncated {
		t.Fatalf("result %+v", r)
	}
	if c := <-cmds; c != `sudo -n -u player -H bash -lc ''\''sh'\'' '\''-c'\'' '\''exit 3'\'''` {
		t.Fatalf("command sent %q", c)
	}
}

func TestADifferentHostKeyEndsTheRunAsErrorWithExecHostkey(t *testing.T) {
	lab := newLab(t)
	s := startServer(t, lab, reply(0, ""))
	other, err := sshtest.NewSigner()
	if err != nil {
		t.Fatal(err)
	}
	lab.Machines["box"] = s.Machine()
	if err := lab.Trust(s.Host, s.Port, other.PublicKey()); err != nil {
		t.Fatal(err)
	}
	code, got := runCheck(t, lab, 5*time.Second, func(t *rqkit.T) {
		rqexec.On(t, "box").Run(rqexec.Cmd{Argv: []string{"true"}})
	})
	if code != 2 || got.Status != results.Error || got.Code != "rq.error.exec_hostkey" || got.Params["machine"] != "box" {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	if s.Accepted() != 1 {
		t.Fatalf("%d connections, a host key mismatch must not be retried", s.Accepted())
	}
}

func TestAMachineMissingFromKnownHostsEndsTheRunAsError(t *testing.T) {
	lab := newLab(t)
	s := startServer(t, lab, reply(0, ""))
	lab.Machines["box"] = s.Machine()
	if err := lab.Trust("other", 2222, s.HostKey); err != nil {
		t.Fatal(err)
	}
	code, got := runCheck(t, lab, 5*time.Second, func(t *rqkit.T) {
		rqexec.On(t, "box").Run(rqexec.Cmd{Argv: []string{"true"}})
	})
	if code != 2 || got.Status != results.Error || got.Code != "rq.error.exec_hostkey" || got.Params["machine"] != "box" {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
}

func TestAWrongKeyEndsTheRunAsErrorWithExecAuth(t *testing.T) {
	lab := newLab(t)
	other, err := sshtest.NewSigner()
	if err != nil {
		t.Fatal(err)
	}
	s, err := sshtest.Start(other.PublicKey(), reply(0, ""))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if err := lab.Add("box", s); err != nil {
		t.Fatal(err)
	}
	code, got := runCheck(t, lab, 5*time.Second, func(t *rqkit.T) {
		rqexec.On(t, "box").Run(rqexec.Cmd{Argv: []string{"true"}})
	})
	if code != 2 || got.Status != results.Error || got.Code != "rq.error.exec_auth" || got.Params["machine"] != "box" {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	if s.Accepted() != 1 {
		t.Fatalf("%d connections, a refused key must not be retried", s.Accepted())
	}
}

func TestThreeRefusedDialsInFiveSecondsFailTheRequirementWithExecUnreachable(t *testing.T) {
	lab := newLab(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	var dials atomic.Int32
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			dials.Add(1)
			_ = c.Close()
		}
	}()
	addr := l.Addr().(*net.TCPAddr)
	lab.Machines["box"] = sshtest.Machine{Host: addr.IP.String(), Port: addr.Port, User: "tester", As: []string{"player"}}
	start := time.Now()
	code, got := runCheck(t, lab, 10*time.Second, func(t *rqkit.T) {
		rqexec.On(t, "box").Run(rqexec.Cmd{Argv: []string{"true"}})
	})
	if code != 1 || got.Status != results.Fail || got.Code != "rq.exec.unreachable" || got.Params["machine"] != "box" {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	if n := dials.Load(); n != 3 {
		t.Fatalf("%d dials, want 3", n)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %s, the three tries must fit in 5 s", d)
	}
}

func TestOutputOverOneMegabyteIsCutAndMarkedTruncated(t *testing.T) {
	lab := newLab(t)
	big := bytes.Repeat([]byte("x"), 1<<20+500)
	s := startServer(t, lab, func(_ string, _ io.Reader, stdout, stderr io.Writer, _ <-chan struct{}) int {
		_, _ = stdout.Write(big)
		_, _ = stderr.Write(big)
		return 0
	})
	if err := lab.Add("box", s); err != nil {
		t.Fatal(err)
	}
	var r rqexec.Result
	code, got := runCheck(t, lab, 10*time.Second, func(t *rqkit.T) {
		r = rqexec.On(t, "box").Run(rqexec.Cmd{Script: "big"})
	})
	if code != 0 || got.Status != results.Pass {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	if len(r.Stdout) != 1<<20 || len(r.Stderr) != 1<<20 || !r.Truncated {
		t.Fatalf("stdout %d bytes, stderr %d bytes, truncated %v", len(r.Stdout), len(r.Stderr), r.Truncated)
	}
}

func hang(stopped chan<- struct{}) sshtest.Handler {
	return func(_ string, _ io.Reader, stdout, _ io.Writer, stop <-chan struct{}) int {
		_, _ = io.WriteString(stdout, "started")
		select {
		case <-stop:
			close(stopped)
		case <-time.After(20 * time.Second):
		}
		return 0
	}
}

func TestACommandThatOutlivesItsTimeoutReportsTimedOut(t *testing.T) {
	lab := newLab(t)
	stopped := make(chan struct{})
	s := startServer(t, lab, hang(stopped))
	if err := lab.Add("box", s); err != nil {
		t.Fatal(err)
	}
	var r rqexec.Result
	code, got := runCheck(t, lab, 5*time.Second, func(t *rqkit.T) {
		r = rqexec.On(t, "box").Run(rqexec.Cmd{Script: "sleep 60", Timeout: 300 * time.Millisecond})
	})
	if code != 0 || got.Status != results.Pass {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	if !r.TimedOut || r.Duration > 2*time.Second || string(r.Stdout) != "started" {
		t.Fatalf("result %+v", r)
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("the command was not stopped")
	}
}

func TestADeadlineDuringRunFailsTheRequirementWithTimeout(t *testing.T) {
	lab := newLab(t)
	stopped := make(chan struct{})
	s := startServer(t, lab, hang(stopped))
	if err := lab.Add("box", s); err != nil {
		t.Fatal(err)
	}
	code, got := runCheck(t, lab, 500*time.Millisecond, func(t *rqkit.T) {
		rqexec.On(t, "box").Run(rqexec.Cmd{Script: "sleep 60"})
	})
	if code != 1 || got.Status != results.Fail || got.Code != "rq.timeout" || got.Params["limit"] != float64(500) {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("the command was not stopped")
	}
}

func TestASecondRunOnTheSameMachineReusesTheConnection(t *testing.T) {
	lab := newLab(t)
	s := startServer(t, lab, reply(0, "hi"))
	if err := lab.Add("box", s); err != nil {
		t.Fatal(err)
	}
	twice := func(t *rqkit.T) {
		rqexec.On(t, "box").Run(rqexec.Cmd{Script: "a"})
		rqexec.On(t, "box").Run(rqexec.Cmd{Script: "b"})
	}
	code, reqs := runChecks(t, map[string]string{"RQ_EXEC": lab.Env()}, "exec", 5*time.Second, twice, twice)
	if code != 0 || reqs[0].Status != results.Pass || reqs[1].Status != results.Pass {
		t.Fatalf("exit %d requirements %+v", code, reqs)
	}
	if n := s.Accepted(); n != 1 {
		t.Fatalf("%d connections for four runs, want 1", n)
	}
	deadline := time.Now().Add(2 * time.Second)
	for s.Open() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("the connection is still open after the Tester ended")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAMissingRQExecEndsTheRunAsError(t *testing.T) {
	code, reqs := runChecks(t, nil, "exec", time.Second, func(t *rqkit.T) {
		rqexec.On(t, "box")
	})
	if code != 2 || reqs[0].Status != results.Error {
		t.Fatalf("exit %d requirement %+v", code, reqs[0])
	}
}

func TestAMachineNotInRQExecEndsTheRunAsErrorWithTesterPanic(t *testing.T) {
	lab := newLab(t)
	code, got := runCheck(t, lab, time.Second, func(t *rqkit.T) {
		rqexec.On(t, "box")
	})
	if code != 2 || got.Status != results.Error || got.Code != "rq.error.tester_panic" {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
}

func TestATesterWithoutTheExecChannelEndsTheRunAsError(t *testing.T) {
	lab := newLab(t)
	s := startServer(t, lab, reply(0, ""))
	if err := lab.Add("box", s); err != nil {
		t.Fatal(err)
	}
	code, reqs := runChecks(t, map[string]string{"RQ_EXEC": lab.Env()}, "http", time.Second, func(t *rqkit.T) {
		rqexec.On(t, "box")
	})
	if code != 2 || reqs[0].Code != "rq.error.channel_undeclared" || reqs[0].Params["channel"] != "exec" {
		t.Fatalf("exit %d requirement %+v", code, reqs[0])
	}
	if s.Accepted() != 0 {
		t.Fatal("an undeclared channel must not dial")
	}
}

func TestThePackageNeverSkipsTheHostKeyCheck(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	banned := "Insecure" + "IgnoreHostKey"
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), banned) {
			t.Errorf("%s uses %s", f, banned)
		}
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestARunAfterTheMachineClosedThePooledConnectionDialsAgain(t *testing.T) {
	lab := newLab(t)
	s := startServer(t, lab, reply(0, "hi"))
	if err := lab.Add("box", s); err != nil {
		t.Fatal(err)
	}
	var second rqexec.Result
	code, got := runCheck(t, lab, 10*time.Second, func(rt *rqkit.T) {
		box := rqexec.On(rt, "box")
		box.Run(rqexec.Cmd{Script: "a"})
		s.CutConnections()
		waitFor(t, "the server kept the connection", func() bool { return s.Open() == 0 })
		second = box.Run(rqexec.Cmd{Script: "b"})
	})
	if code != 0 || got.Status != results.Pass || string(second.Stdout) != "hi" {
		t.Fatalf("exit %d requirement %+v result %+v", code, got, second)
	}
	if n := s.Accepted(); n != 2 {
		t.Fatalf("%d connections, want 2", n)
	}
}

type blackhole struct {
	l      net.Listener
	target string
	frozen atomic.Bool
	dials  atomic.Int32
}

func startBlackhole(t *testing.T, target string) *blackhole {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := &blackhole{l: l, target: target}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			b.dials.Add(1)
			up, err := net.Dial("tcp", target)
			if err != nil {
				_ = c.Close()
				continue
			}
			t.Cleanup(func() { _ = c.Close(); _ = up.Close() })
			go b.pipe(c, up)
			go b.pipe(up, c)
		}
	}()
	return b
}

func (b *blackhole) pipe(from, to net.Conn) {
	buf := make([]byte, 32<<10)
	for {
		n, err := from.Read(buf)
		if err != nil {
			return
		}
		if !b.frozen.Load() {
			if _, err := to.Write(buf[:n]); err != nil {
				return
			}
		}
	}
}

func TestAHungConnectionFailsWithExecUnreachableAndIsNotReused(t *testing.T) {
	lab := newLab(t)
	s := startServer(t, lab, reply(0, "hi"))
	b := startBlackhole(t, net.JoinHostPort(s.Host, strconv.Itoa(s.Port)))
	addr := b.l.Addr().(*net.TCPAddr)
	lab.Machines["box"] = sshtest.Machine{Host: addr.IP.String(), Port: addr.Port, User: "tester", As: []string{"player"}}
	if err := lab.Trust(addr.IP.String(), addr.Port, s.HostKey); err != nil {
		t.Fatal(err)
	}
	var hungFor time.Duration
	first := func(rt *rqkit.T) {
		rqexec.On(rt, "box").Run(rqexec.Cmd{Script: "a"})
	}
	hung := func(rt *rqkit.T) {
		b.frozen.Store(true)
		start := time.Now()
		defer func() { hungFor = time.Since(start) }()
		rqexec.On(rt, "box").Run(rqexec.Cmd{Script: "b"})
	}
	after := func(rt *rqkit.T) {
		b.frozen.Store(false)
		rqexec.On(rt, "box").Run(rqexec.Cmd{Script: "c"})
	}
	code, reqs := runChecks(t, map[string]string{"RQ_EXEC": lab.Env()}, "exec", 10*time.Second, first, hung, after)
	if code != 1 || reqs[0].Status != results.Pass || reqs[2].Status != results.Pass {
		t.Fatalf("exit %d requirements %+v", code, reqs)
	}
	if reqs[1].Code != "rq.exec.unreachable" || hungFor > 5*time.Second {
		t.Fatalf("hung run took %s: %+v", hungFor, reqs[1])
	}
	if n := b.dials.Load(); n != 2 {
		t.Fatalf("%d dials, the hung connection must be dropped and replaced once", n)
	}
}

func TestAMachineWithSeveralHostKeyTypesIsCheckedAgainstTheTypeInKnownHosts(t *testing.T) {
	lab := newLab(t)
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecdsaKey, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	s, err := sshtest.Start(lab.Key.PublicKey(), reply(0, "hi"), ecdsaKey)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if err := lab.Add("box", s); err != nil {
		t.Fatal(err)
	}
	code, got := runCheck(t, lab, 5*time.Second, func(t *rqkit.T) {
		rqexec.On(t, "box").Run(rqexec.Cmd{Script: "a"})
	})
	if code != 0 || got.Status != results.Pass {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
}
