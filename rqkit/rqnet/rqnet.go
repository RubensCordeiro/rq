package rqnet

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"syscall"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/internal/core"
)

const channel = "net"

type TLS struct {
	ServerName string
	MinVersion string
	MaxVersion string
	TrustFile  string
}

type Conn struct {
	t    *rqkit.T
	addr string
	c    net.Conn
	r    *bufio.Reader
}

func Dial(t *rqkit.T, network, addr string, tls *TLS) *Conn {
	leave := core.Enter(t, channel, core.Player)
	defer leave()
	if network != "tcp" {
		misuse(t, "Dial supports only the network %q, got %q", "tcp", network)
	}
	if tls != nil {
		misuse(t, "Dial does not support TLS yet")
	}
	var d net.Dialer
	c, err := d.DialContext(t.Context(), network, addr)
	if err != nil {
		if t.Context().Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			core.FailTimeout(t)
		}
		t.Fail(rqkit.MsgNetRefused, rqkit.P{"addr": addr})
	}
	context.AfterFunc(t.Context(), func() { _ = c.Close() })
	return &Conn{t: t, addr: addr, c: c, r: bufio.NewReader(c)}
}

func (c *Conn) Write(b []byte) {
	leave := core.Enter(c.t, channel, core.Player)
	defer leave()
	c.write(b)
}

func (c *Conn) write(b []byte) {
	if d, ok := c.t.Context().Deadline(); ok {
		_ = c.c.SetWriteDeadline(d)
	}
	if _, err := c.c.Write(b); err != nil {
		if c.failOnTimeoutOrReset(err) {
			core.FailTimeout(c.t)
		}
		c.t.Fail(rqkit.MsgNetReset, rqkit.P{"addr": c.addr})
	}
}

func (c *Conn) WriteSlowly(b []byte, every time.Duration) {
	leave := core.Enter(c.t, channel, core.Player)
	defer leave()
	for i := range b {
		if i > 0 {
			select {
			case <-time.After(every):
			case <-c.t.Context().Done():
				core.FailTimeout(c.t)
			}
		}
		c.write(b[i : i+1])
	}
}

func (c *Conn) ReadN(n int, timeout time.Duration) []byte {
	leave := core.Enter(c.t, channel, core.Player)
	defer leave()
	c.readDeadline(timeout)
	buf := make([]byte, n)
	got, err := io.ReadFull(c.r, buf)
	if err != nil {
		if c.failOnTimeoutOrReset(err) {
			c.t.Fail(rqkit.MsgNetShortRead, rqkit.P{"got": got, "want": n})
		}
		c.t.Fail(rqkit.MsgNetClosedEarly, rqkit.P{"got": got, "want": n})
	}
	return buf
}

func (c *Conn) ReadUntil(delim []byte, timeout time.Duration) []byte {
	leave := core.Enter(c.t, channel, core.Player)
	defer leave()
	c.readDeadline(timeout)
	var got []byte
	for !bytes.HasSuffix(got, delim) {
		b, err := c.r.ReadByte()
		if err != nil {
			c.failOnTimeoutOrReset(err)
			c.t.Fail(rqkit.MsgNetNoDelimiter, rqkit.P{"got": len(got)})
		}
		got = append(got, b)
	}
	return got
}

func (c *Conn) ReadAll(timeout time.Duration) (b []byte, closed bool) {
	leave := core.Enter(c.t, channel, core.Player)
	defer leave()
	c.readDeadline(timeout)
	b, err := io.ReadAll(c.r)
	return b, !errors.Is(err, os.ErrDeadlineExceeded)
}

func (c *Conn) CloseWrite() {
	if tc, ok := c.c.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
	}
}

func (c *Conn) Close() {
	_ = c.c.Close()
}

func (c *Conn) readDeadline(timeout time.Duration) {
	d := time.Now().Add(timeout)
	if cd, ok := c.t.Context().Deadline(); ok && cd.Before(d) {
		d = cd
	}
	_ = c.c.SetReadDeadline(d)
}

func (c *Conn) failOnTimeoutOrReset(err error) (idle bool) {
	if c.t.Context().Err() != nil {
		core.FailTimeout(c.t)
	}
	if errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) {
		c.t.Fail(rqkit.MsgNetReset, rqkit.P{"addr": c.addr})
	}
	return errors.Is(err, os.ErrDeadlineExceeded)
}

func misuse(t *rqkit.T, format string, args ...any) {
	fmt.Fprintf(os.Stderr, "rqnet: "+format+"\n", args...)
	core.ErrorPanic(t)
}
