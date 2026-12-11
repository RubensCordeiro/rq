package rqnet

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"sort"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/internal/core"
)

const channel = "net"

const (
	maxScanPorts    = 4096
	scanConcurrency = 64
	scanConnect     = 500 * time.Millisecond
)

type TLS struct {
	ServerName string
	MinVersion string
	MaxVersion string
	TrustFile  string
}

type Conn struct {
	t       *rqkit.T
	addr    string
	c       net.Conn
	r       *bufio.Reader
	udp     bool
	tlsConn *tls.Conn
}

func Dial(t *rqkit.T, network, addr string, cfg *TLS) *Conn {
	leave := core.Enter(t, channel, core.Player)
	defer leave()
	if network != "tcp" && network != "udp" {
		misuse(t, "Dial supports only the networks %q and %q, got %q", "tcp", "udp", network)
	}
	if cfg != nil && network != "tcp" {
		misuse(t, "TLS works only over %q, got %q", "tcp", network)
	}
	if network == "udp" {
		return dialUDP(t, addr)
	}
	var d net.Dialer
	c, err := d.DialContext(t.Context(), network, addr)
	if err != nil {
		failDial(t, err)
		if errors.Is(err, syscall.ECONNRESET) {
			t.Fail(rqkit.MsgNetReset, rqkit.P{"addr": addr})
		}
		t.Fail(rqkit.MsgNetRefused, rqkit.P{"addr": addr})
	}
	context.AfterFunc(t.Context(), func() { _ = c.Close() })
	conn := &Conn{t: t, addr: addr, c: c, r: bufio.NewReader(c)}
	if cfg != nil {
		conn.handshake(cfg)
	}
	return conn
}

func failDial(t *rqkit.T, err error) {
	if t.Context().Err() != nil || errors.Is(err, context.DeadlineExceeded) {
		core.FailTimeout(t)
	}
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
	if c.udp {
		misuse(c.t, "ReadUntil does not work on a UDP Conn: a datagram has no delimiter")
	}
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
	if cw, ok := c.c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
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

func (c *Conn) pastRequirementDeadline() bool {
	d, ok := c.t.Context().Deadline()
	return ok && !time.Now().Before(d)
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

func Exchange(t *rqkit.T, addr string, payload []byte, timeout time.Duration) ([]byte, bool) {
	leave := core.Enter(t, channel, core.Player)
	defer leave()
	c := dialUDP(t, addr)
	defer c.Close()
	c.write(payload)
	c.readDeadline(timeout)
	buf := make([]byte, 65535)
	n, err := c.c.Read(buf)
	if err != nil {
		if c.failOnTimeoutOrReset(err) && c.pastRequirementDeadline() {
			core.FailTimeout(c.t)
		}
		return []byte{}, false
	}
	return buf[:n], true
}

func dialUDP(t *rqkit.T, addr string) *Conn {
	var d net.Dialer
	c, err := d.DialContext(t.Context(), "udp", addr)
	if err != nil {
		failDial(t, err)
		misuse(t, "cannot use %q as a UDP address: %v", addr, err)
	}
	context.AfterFunc(t.Context(), func() { _ = c.Close() })
	return &Conn{t: t, addr: addr, c: c, r: bufio.NewReader(c), udp: true}
}

func OpenPorts(t *rqkit.T, host string, ports []int) []int {
	leave := core.Enter(t, channel, core.Player)
	defer leave()
	if len(ports) > maxScanPorts {
		misuse(t, "OpenPorts takes at most %d ports, got %d", maxScanPorts, len(ports))
	}
	open := make([]bool, len(ports))
	sem := make(chan struct{}, scanConcurrency)
	var wg sync.WaitGroup
	for i, p := range ports {
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			ctx, cancel := context.WithTimeout(t.Context(), scanConnect)
			defer cancel()
			var d net.Dialer
			c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(p)))
			if err == nil {
				_ = c.Close()
				open[i] = true
			}
		}()
	}
	wg.Wait()
	if t.Context().Err() != nil {
		core.FailTimeout(t)
	}
	found := []int{}
	for i, p := range ports {
		if open[i] {
			found = append(found, p)
		}
	}
	sort.Ints(found)
	return slices.Compact(found)
}
