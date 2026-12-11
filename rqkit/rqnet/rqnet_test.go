package rqnet_test

import (
	"bufio"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/rqnet"
)

func runCheck(t *testing.T, channels string, timeout time.Duration, check func(t *rqkit.T)) (int, results.PartRequirement) {
	t.Helper()
	tt := rqkit.Tester{
		Manifest: []byte("id: demo\nchallenge_version: 1.0.0\nkind: challenge\nchannels: [" + channels + "]\nstages:\n  - id: S1\n"),
		Stages: []rqkit.Stage{{ID: "S1", Title: "One", Requirements: []rqkit.Requirement{
			{ID: "S1.R1", Title: "x", Timeout: timeout, Check: check},
		}}},
	}
	dir := t.TempDir()
	env := map[string]string{"RQ_STAGES": "S1", "RQ_SEED": "a", "RQ_NONCE": "n", "RQ_OUT": dir}
	code := rqkit.Run(tt, env, nil)
	p, err := results.ReadPart(dir)
	if err != nil {
		t.Fatal(err)
	}
	return code, p.Stages[0].Requirements[0]
}

func serve(t *testing.T, handle func(c net.Conn)) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				handle(c)
			}()
		}
	}()
	return l.Addr().String()
}

func TestWriteThenReadUntilNewlineReturnsTheEchoedLine(t *testing.T) {
	addr := serve(t, func(c net.Conn) {
		line, _ := bufio.NewReader(c).ReadString('\n')
		_, _ = c.Write([]byte(line))
	})
	var got []byte
	code, req := runCheck(t, "net", time.Second, func(t *rqkit.T) {
		c := rqnet.Dial(t, "tcp", addr, nil)
		c.Write([]byte("hello\n"))
		got = c.ReadUntil([]byte("\n"), time.Second)
	})
	if code != 0 || req.Status != results.Pass || string(got) != "hello\n" {
		t.Fatalf("exit %d requirement %+v got %q", code, req, got)
	}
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

func TestAClosedPortFailsWithRefused(t *testing.T) {
	addr := closedAddr(t)
	code, got := runCheck(t, "net", time.Second, func(t *rqkit.T) {
		rqnet.Dial(t, "tcp", addr, nil)
	})
	if code != 1 || got.Status != results.Fail || got.Code != "rq.net.refused" || got.Params["addr"] != addr {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	if got.Message != "connection to "+addr+" refused" {
		t.Fatalf("message %q", got.Message)
	}
}

func TestDialWithoutTheNetChannelInTheManifestEndsTheRunWithAnError(t *testing.T) {
	code, got := runCheck(t, "http", time.Second, func(t *rqkit.T) {
		rqnet.Dial(t, "tcp", "127.0.0.1:1", nil)
	})
	if code != 2 || got.Status != results.Error || got.Code != "rq.error.channel_undeclared" || got.Params["channel"] != "net" {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
}

func TestDialWithAnotherNetworkEndsTheRunWithATesterPanic(t *testing.T) {
	code, got := runCheck(t, "net", time.Second, func(t *rqkit.T) {
		rqnet.Dial(t, "udp", "127.0.0.1:1", nil)
	})
	if code != 2 || got.Code != "rq.error.tester_panic" {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
}

func TestAConnectThatIsStillWaitingAtTheDeadlineFailsWithTimeout(t *testing.T) {
	code, got := runCheck(t, "net", 300*time.Millisecond, func(t *rqkit.T) {
		rqnet.Dial(t, "tcp", "192.0.2.1:80", nil)
	})
	if got.Code == "rq.net.refused" {
		t.Skip("this machine answers a connect to a blackhole address at once")
	}
	if code != 1 || got.Code != "rq.timeout" || got.Params["limit"] != float64(300) {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
}

func holdOpen(t *testing.T) func() {
	ch := make(chan struct{})
	t.Cleanup(func() { close(ch) })
	return func() { <-ch }
}

func TestReadNOfTenBytesWhenFourArriveFailsWithShortRead(t *testing.T) {
	wait := holdOpen(t)
	addr := serve(t, func(c net.Conn) {
		_, _ = c.Write([]byte("abcd"))
		wait()
	})
	code, got := runCheck(t, "net", 2*time.Second, func(t *rqkit.T) {
		rqnet.Dial(t, "tcp", addr, nil).ReadN(10, 100*time.Millisecond)
	})
	if code != 1 || got.Code != "rq.net.short_read" || got.Params["got"] != float64(4) || got.Params["want"] != float64(10) {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	if got.Message != "read 4 bytes, expected 10" {
		t.Fatalf("message %q", got.Message)
	}
}

func TestReadNReturnsExactlyTheBytesAskedFor(t *testing.T) {
	addr := serve(t, func(c net.Conn) { _, _ = c.Write([]byte("abcdefgh")) })
	var first, second []byte
	code, req := runCheck(t, "net", time.Second, func(t *rqkit.T) {
		c := rqnet.Dial(t, "tcp", addr, nil)
		first = c.ReadN(3, time.Second)
		second = c.ReadN(5, time.Second)
	})
	if code != 0 || string(first) != "abc" || string(second) != "defgh" {
		t.Fatalf("exit %d requirement %+v first %q second %q", code, req, first, second)
	}
}

func TestReadNWhenThePeerClosesAfterFourBytesFailsWithClosedEarly(t *testing.T) {
	addr := serve(t, func(c net.Conn) { _, _ = c.Write([]byte("abcd")) })
	code, got := runCheck(t, "net", 2*time.Second, func(t *rqkit.T) {
		rqnet.Dial(t, "tcp", addr, nil).ReadN(10, time.Second)
	})
	if code != 1 || got.Code != "rq.net.closed_early" || got.Params["got"] != float64(4) || got.Params["want"] != float64(10) {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
}

func TestReadUntilWithoutTheDelimiterFailsWithNoDelimiterAndTheCountSeen(t *testing.T) {
	wait := holdOpen(t)
	addr := serve(t, func(c net.Conn) {
		_, _ = c.Write([]byte("abc"))
		wait()
	})
	code, got := runCheck(t, "net", 2*time.Second, func(t *rqkit.T) {
		rqnet.Dial(t, "tcp", addr, nil).ReadUntil([]byte("\n"), 100*time.Millisecond)
	})
	if code != 1 || got.Code != "rq.net.no_delimiter" || got.Params["got"] != float64(3) {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
}

func TestReadUntilWhenThePeerClosesFirstFailsWithNoDelimiter(t *testing.T) {
	addr := serve(t, func(c net.Conn) { _, _ = c.Write([]byte("ab")) })
	code, got := runCheck(t, "net", 2*time.Second, func(t *rqkit.T) {
		rqnet.Dial(t, "tcp", addr, nil).ReadUntil([]byte("\n"), time.Second)
	})
	if code != 1 || got.Code != "rq.net.no_delimiter" || got.Params["got"] != float64(2) {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
}

func TestCloseWriteLetsThePeerFinishItsReplyAndReadAllReturnsItWithClosedTrue(t *testing.T) {
	addr := serve(t, func(c net.Conn) {
		all, _ := io.ReadAll(c)
		_, _ = c.Write(append([]byte("got:"), all...))
	})
	var data []byte
	var closed bool
	code, req := runCheck(t, "net", 2*time.Second, func(t *rqkit.T) {
		c := rqnet.Dial(t, "tcp", addr, nil)
		c.Write([]byte("ping"))
		c.CloseWrite()
		data, closed = c.ReadAll(time.Second)
	})
	if code != 0 || string(data) != "got:ping" || !closed {
		t.Fatalf("exit %d requirement %+v data %q closed %v", code, req, data, closed)
	}
}

func TestReadAllWhenThePeerStaysOpenReturnsWhatArrivedWithClosedFalseAndDoesNotFail(t *testing.T) {
	wait := holdOpen(t)
	addr := serve(t, func(c net.Conn) {
		_, _ = c.Write([]byte("abc"))
		wait()
	})
	var data []byte
	var closed bool
	code, req := runCheck(t, "net", 2*time.Second, func(t *rqkit.T) {
		data, closed = rqnet.Dial(t, "tcp", addr, nil).ReadAll(100 * time.Millisecond)
	})
	if code != 0 || string(data) != "abc" || closed {
		t.Fatalf("exit %d requirement %+v data %q closed %v", code, req, data, closed)
	}
}

func TestWriteSlowlySendsOneByteThenWaitsForEachInterval(t *testing.T) {
	var mu sync.Mutex
	var arrivals []time.Time
	done := make(chan struct{})
	addr := serve(t, func(c net.Conn) {
		defer close(done)
		buf := make([]byte, 1)
		for {
			n, err := c.Read(buf)
			if n > 0 {
				mu.Lock()
				arrivals = append(arrivals, time.Now())
				mu.Unlock()
			}
			if err != nil {
				return
			}
		}
	})
	start := time.Now()
	code, req := runCheck(t, "net", 2*time.Second, func(t *rqkit.T) {
		c := rqnet.Dial(t, "tcp", addr, nil)
		c.WriteSlowly([]byte("abcd"), 60*time.Millisecond)
		c.Close()
	})
	<-done
	mu.Lock()
	defer mu.Unlock()
	if code != 0 || len(arrivals) != 4 {
		t.Fatalf("exit %d requirement %+v arrivals %d", code, req, len(arrivals))
	}
	for i := 1; i < len(arrivals); i++ {
		if gap := arrivals[i].Sub(arrivals[i-1]); gap < 50*time.Millisecond {
			t.Errorf("byte %d arrived %v after the one before", i, gap)
		}
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("took %v: the last byte must not wait for another interval", took)
	}
}

func TestWriteSlowlyStopsAtTheRequirementsDeadline(t *testing.T) {
	var mu sync.Mutex
	received := 0
	addr := serve(t, func(c net.Conn) {
		buf := make([]byte, 64)
		for {
			n, err := c.Read(buf)
			mu.Lock()
			received += n
			mu.Unlock()
			if err != nil {
				return
			}
		}
	})
	code, got := runCheck(t, "net", 300*time.Millisecond, func(t *rqkit.T) {
		rqnet.Dial(t, "tcp", addr, nil).WriteSlowly(make([]byte, 100), 50*time.Millisecond)
	})
	time.Sleep(200 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if code != 1 || got.Code != "rq.timeout" || received == 0 || received >= 20 {
		t.Fatalf("exit %d requirement %+v received %d", code, got, received)
	}
}

func resetImmediately(c net.Conn) {
	_ = c.(*net.TCPConn).SetLinger(0)
}

func TestAPeerThatResetsFailsAReadWithReset(t *testing.T) {
	addr := serve(t, resetImmediately)
	code, got := runCheck(t, "net", 2*time.Second, func(t *rqkit.T) {
		rqnet.Dial(t, "tcp", addr, nil).ReadN(5, time.Second)
	})
	if code != 1 || got.Code != "rq.net.reset" || got.Params["addr"] != addr {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	if got.Message != addr+" reset the connection" {
		t.Fatalf("message %q", got.Message)
	}
}

func TestAPeerThatResetsFailsAWriteWithReset(t *testing.T) {
	reset := make(chan struct{})
	addr := serve(t, func(c net.Conn) {
		resetImmediately(c)
		_ = c.Close()
		close(reset)
	})
	code, got := runCheck(t, "net", 2*time.Second, func(t *rqkit.T) {
		c := rqnet.Dial(t, "tcp", addr, nil)
		<-reset
		for range 10 {
			c.Write([]byte("x"))
		}
	})
	if code != 1 || got.Code != "rq.net.reset" || got.Params["addr"] != addr {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
}

func TestConnectionsAreClosedWhenTheRequirementEnds(t *testing.T) {
	sawEOF := make(chan error, 1)
	addr := serve(t, func(c net.Conn) {
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, err := io.ReadAll(c)
		sawEOF <- err
	})
	code, req := runCheck(t, "net", time.Second, func(t *rqkit.T) {
		rqnet.Dial(t, "tcp", addr, nil).Write([]byte("hi"))
	})
	if code != 0 {
		t.Fatalf("exit %d requirement %+v", code, req)
	}
	if err := <-sawEOF; err != nil {
		t.Fatalf("the peer did not see the connection close: %v", err)
	}
}

func TestCloseEndsBothDirections(t *testing.T) {
	sawEOF := make(chan error, 1)
	addr := serve(t, func(c net.Conn) {
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, err := io.ReadAll(c)
		sawEOF <- err
	})
	var peerErr error
	code, req := runCheck(t, "net", 5*time.Second, func(t *rqkit.T) {
		rqnet.Dial(t, "tcp", addr, nil).Close()
		peerErr = <-sawEOF
	})
	if code != 0 || peerErr != nil {
		t.Fatalf("exit %d requirement %+v peer error %v", code, req, peerErr)
	}
}

func TestAWriteThatBlocksUntilTheDeadlineFailsWithTimeoutNotReset(t *testing.T) {
	wait := holdOpen(t)
	addr := serve(t, func(c net.Conn) { wait() })
	code, got := runCheck(t, "net", 300*time.Millisecond, func(t *rqkit.T) {
		rqnet.Dial(t, "tcp", addr, nil).Write(make([]byte, 256<<20))
	})
	if code != 1 || got.Code != "rq.timeout" {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
}
