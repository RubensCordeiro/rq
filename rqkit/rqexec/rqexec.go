package rqexec

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/internal/core"
)

const channel = "exec"

var envName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

type Machine struct {
	t    *rqkit.T
	name string
	slot *slot
	pl   *pool
	cfg  execConfig
	mc   machineConfig
}

type pool struct {
	mu     sync.Mutex
	slots  map[string]*slot
	closed bool
}

type slot struct {
	dialing sync.Mutex
	client  *ssh.Client
}

func (p *pool) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	for _, sl := range p.slots {
		if sl.client != nil {
			_ = sl.client.Close()
			sl.client = nil
		}
	}
	return nil
}

func (p *pool) slot(name string) *slot {
	p.mu.Lock()
	defer p.mu.Unlock()
	sl, ok := p.slots[name]
	if !ok {
		sl = &slot{}
		p.slots[name] = sl
	}
	return sl
}

type Cmd struct {
	Argv    []string
	Script  string
	As      string
	Env     map[string]string
	Stdin   []byte
	Timeout time.Duration
}

type Result struct {
	ExitCode  int
	Stdout    []byte
	Stderr    []byte
	Duration  time.Duration
	TimedOut  bool
	Truncated bool
}

type machineConfig struct {
	Host string   `json:"host"`
	Port int      `json:"port"`
	User string   `json:"user"`
	As   []string `json:"as"`
}

type execConfig struct {
	KeyFile        string                   `json:"key_file"`
	KnownHostsFile string                   `json:"known_hosts_file"`
	Machines       map[string]machineConfig `json:"machines"`
}

func misuse(t *rqkit.T, format string, args ...any) {
	fmt.Fprintf(os.Stderr, "rqexec: "+format+"\n", args...)
	core.ErrorPanic(t)
}

func On(t *rqkit.T, machine string) *Machine {
	core.Declare(t, channel)
	raw := core.Env(t, "RQ_EXEC")
	if raw == "" {
		misuse(t, "RQ_EXEC is not set")
	}
	var cfg execConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		misuse(t, "RQ_EXEC is not valid JSON: %v", err)
	}
	mc, ok := cfg.Machines[machine]
	if !ok {
		misuse(t, "machine %q is not in RQ_EXEC", machine)
	}
	p := core.Shared(t, channel, func() *pool { return &pool{slots: map[string]*slot{}} })
	m := &Machine{t: t, name: machine, slot: p.slot(machine), pl: p, cfg: cfg, mc: mc}
	m.connect(p)
	return m
}

func (m *Machine) pool() *pool {
	return core.Shared(m.t, channel, func() *pool { return &pool{slots: map[string]*slot{}} })
}

func (m *Machine) connect(p *pool) *ssh.Client {
	m.slot.dialing.Lock()
	defer m.slot.dialing.Unlock()
	p.mu.Lock()
	c := m.slot.client
	p.mu.Unlock()
	if c != nil {
		return c
	}
	t, cfg, mc := m.t, m.cfg, m.mc
	key, err := os.ReadFile(cfg.KeyFile)
	if err != nil {
		misuse(t, "cannot read the key file: %v", err)
	}
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		misuse(t, "cannot parse the key file: %v", err)
	}
	hostKeys, err := knownhosts.New(cfg.KnownHostsFile)
	if err != nil {
		misuse(t, "cannot read the known_hosts file: %v", err)
	}
	leave := core.Enter(t, channel, core.Player)
	defer leave()
	config := &ssh.ClientConfig{User: mc.User, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}}
	c = dial(t, m.name, net.JoinHostPort(mc.Host, strconv.Itoa(mc.Port)), config, hostKeys)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		_ = c.Close()
		misuse(t, "the Tester already ended")
	}
	m.slot.client = c
	return c
}

func (m *Machine) liveClient() *ssh.Client {
	m.pl.mu.Lock()
	defer m.pl.mu.Unlock()
	return m.slot.client
}

func (m *Machine) drop(c *ssh.Client) {
	p := m.pool()
	p.mu.Lock()
	if m.slot.client == c {
		m.slot.client = nil
	}
	p.mu.Unlock()
	_ = c.Close()
}

const (
	dialTries  = 3
	dialWindow = 5 * time.Second
	dialPause  = time.Second
)

func dial(t *rqkit.T, machine, addr string, config *ssh.ClientConfig, hostKeys ssh.HostKeyCallback) *ssh.Client {
	ctx, cancel := context.WithTimeout(t.Context(), dialWindow)
	defer cancel()
	for try := 1; ; try++ {
		client, err := dialOnce(ctx, addr, config, hostKeys)
		if err == nil {
			return client
		}
		var hk hostKeyError
		if errors.As(err, &hk) {
			fmt.Fprintf(os.Stderr, "rqexec: %s: %v\n", machine, err)
			t.Error(rqkit.MsgExecHostkey, rqkit.P{"machine": machine})
		}
		if strings.Contains(err.Error(), "unable to authenticate") {
			fmt.Fprintf(os.Stderr, "rqexec: %s: %v\n", machine, err)
			t.Error(rqkit.MsgExecAuth, rqkit.P{"machine": machine})
		}
		if t.Context().Err() != nil {
			core.FailTimeout(t)
		}
		if try == dialTries || ctx.Err() != nil {
			fmt.Fprintf(os.Stderr, "rqexec: %s: %v\n", machine, err)
			t.Fail(rqkit.MsgExecUnreachable, rqkit.P{"machine": machine})
		}
		select {
		case <-time.After(dialPause):
		case <-ctx.Done():
		}
	}
}

type hostKeyError struct{ err error }

func (e hostKeyError) Error() string { return e.err.Error() }

func dialOnce(ctx context.Context, addr string, config *ssh.ClientConfig, hostKeys ssh.HostKeyCallback) (*ssh.Client, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()
	cfg := *config
	cfg.HostKeyAlgorithms = knownAlgorithms(hostKeys, addr, conn.RemoteAddr())
	cfg.HostKeyCallback = func(host string, remote net.Addr, key ssh.PublicKey) error {
		if err := hostKeys(host, remote, key); err != nil {
			return hostKeyError{err}
		}
		return nil
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, &cfg)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if !stop() {
		_ = c.Close()
		return nil, ctx.Err()
	}
	return ssh.NewClient(c, chans, reqs), nil
}

func knownAlgorithms(hostKeys ssh.HostKeyCallback, addr string, remote net.Addr) []string {
	_, probe, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil
	}
	signer, err := ssh.NewSignerFromKey(probe)
	if err != nil {
		return nil
	}
	var ke *knownhosts.KeyError
	if !errors.As(hostKeys(addr, remote, signer.PublicKey()), &ke) {
		return nil
	}
	var algos []string
	for _, k := range ke.Want {
		switch t := k.Key.Type(); t {
		case ssh.KeyAlgoRSA:
			algos = append(algos, ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256)
		default:
			algos = append(algos, t)
		}
	}
	return algos
}

const defaultTimeout = 10 * time.Second

func (m *Machine) Run(c Cmd) Result {
	m.validate(&c)
	leave := core.Enter(m.t, channel, core.Player)
	defer leave()
	stdout, stderr := &capped{}, &capped{}
	timeout := c.Timeout
	if timeout == 0 {
		timeout = defaultTimeout
	}
	start := time.Now()
	client, s := m.start(command(c), c.Stdin, stdout, stderr)
	defer func() { _ = s.Close() }()
	done := make(chan error, 1)
	go func() { done <- s.Wait() }()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var r Result
	var err error
	select {
	case err = <-done:
	case <-timer.C:
		r.TimedOut = true
		r.ExitCode = -1
		stopCommand(s)
	case <-m.t.Context().Done():
		stopCommand(s)
		core.FailTimeout(m.t)
	}
	r.Duration = time.Since(start)
	if !r.TimedOut {
		var exit *ssh.ExitError
		switch {
		case err == nil:
		case errors.As(err, &exit):
			r.ExitCode = exit.ExitStatus()
		default:
			m.lost(client, err)
		}
	}
	var cutOut, cutErr bool
	r.Stdout, cutOut = stdout.result()
	r.Stderr, cutErr = stderr.result()
	r.Truncated = cutOut || cutErr
	return r
}

func (m *Machine) validate(c *Cmd) {
	if c.As == "" {
		c.As = asPlayer
	}
	m.allow(c.As)
	if (len(c.Argv) == 0) == (c.Script == "") {
		misuse(m.t, "set exactly one of Argv and Script")
	}
	for name := range c.Env {
		if !envName.MatchString(name) {
			misuse(m.t, "env name %q must match %s", name, envName)
		}
	}
}

const (
	asPlayer = "player"
	asTester = "tester"
	asRoot   = "root"
)

func (m *Machine) allow(as string) {
	if as == asTester || (as == asPlayer || as == asRoot) && slices.Contains(m.mc.As, as) {
		return
	}
	m.t.Error(rqkit.MsgExecAsRefused, rqkit.P{"machine": m.name, "as": as})
}

func (m *Machine) ReadFile(path string) []byte {
	r := m.Run(Cmd{Argv: []string{"cat", "--", path}})
	if r.ExitCode != 0 {
		m.t.Logf("rqexec: %s: %s", m.name, r.Stderr)
		m.t.Fail(rqkit.MsgExecFileMissing, rqkit.P{"path": shorten(path)})
	}
	return r.Stdout
}

const maxParam = 64

func shorten(path string) string {
	if len(path) <= maxParam {
		return path
	}
	tail := path[len(path)-maxParam+3:]
	for tail != "" && !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}
	return "..." + tail
}

func stopCommand(s *ssh.Session) {
	_ = s.Signal(ssh.SIGKILL)
	_ = s.Close()
}

const openTimeout = 2 * time.Second

var errHung = errors.New("no answer from the SSH connection")

type opened struct {
	s        *ssh.Session
	err      error
	execSent bool
}

func (m *Machine) start(cmd string, stdin []byte, stdout, stderr *capped) (*ssh.Client, *ssh.Session) {
	client := m.connect(m.pool())
	for redialed := false; ; redialed = true {
		o := m.open(client, cmd, stdin, stdout, stderr)
		if o.err == nil {
			return client, o.s
		}
		if o.execSent || redialed {
			m.lost(client, o.err)
		}
		m.drop(client)
		client = m.connect(m.pool())
	}
}

func (m *Machine) open(client *ssh.Client, cmd string, stdin []byte, stdout, stderr *capped) opened {
	ch := make(chan opened, 1)
	go func() {
		s, err := client.NewSession()
		if err != nil {
			ch <- opened{err: err}
			return
		}
		s.Stdout = stdout
		s.Stderr = stderr
		// Not s.Stdin: Wait would report EOF when the command exits without reading it all.
		in, err := s.StdinPipe()
		if err != nil {
			_ = s.Close()
			ch <- opened{err: err}
			return
		}
		if err := s.Start(cmd); err != nil {
			_ = s.Close()
			ch <- opened{err: err, execSent: true}
			return
		}
		go func() {
			_, _ = in.Write(stdin)
			_ = in.Close()
		}()
		ch <- opened{s: s, execSent: true}
	}()
	timer := time.NewTimer(openTimeout)
	defer timer.Stop()
	select {
	case o := <-ch:
		return o
	case <-timer.C:
		return opened{err: errHung, execSent: true}
	case <-m.t.Context().Done():
		return opened{err: m.t.Context().Err(), execSent: true}
	}
}

func (m *Machine) lost(client *ssh.Client, err error) {
	m.drop(client)
	if m.t.Context().Err() != nil {
		core.FailTimeout(m.t)
	}
	fmt.Fprintf(os.Stderr, "rqexec: %s: %v\n", m.name, err)
	m.t.Fail(rqkit.MsgExecUnreachable, rqkit.P{"machine": m.name})
}

const maxOutput = 1 << 20

type capped struct {
	mu  sync.Mutex
	buf bytes.Buffer
	cut bool
}

func (c *capped) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	room := maxOutput - c.buf.Len()
	if len(p) > room {
		c.cut = true
		c.buf.Write(p[:room])
		return len(p), nil
	}
	c.buf.Write(p)
	return len(p), nil
}

func (c *capped) result() ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return bytes.Clone(c.buf.Bytes()), c.cut
}

func command(c Cmd) string {
	script := c.Script
	if script == "" {
		words := make([]string, len(c.Argv))
		for i, a := range c.Argv {
			words[i] = quote(a)
		}
		script = strings.Join(words, " ")
	}
	line := "bash -lc " + quote(script)
	if len(c.Env) > 0 {
		env := "env "
		for _, name := range slices.Sorted(maps.Keys(c.Env)) {
			env += quote(name+"="+c.Env[name]) + " "
		}
		line = env + line
	}
	switch c.As {
	case asTester:
		return line
	case asRoot:
		return "sudo -n " + line
	}
	return "sudo -n -u player -H " + line
}

func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
