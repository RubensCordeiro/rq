package sshtest

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

type Handler func(cmd string, stdin io.Reader, stdout, stderr io.Writer, stop <-chan struct{}) int

type Server struct {
	Host    string
	Port    int
	HostKey ssh.PublicKey

	l       net.Listener
	config  *ssh.ServerConfig
	handler Handler

	mu       sync.Mutex
	accepted int
	open     int
	conns    map[net.Conn]bool
	wg       sync.WaitGroup
}

func NewSigner() (ssh.Signer, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	return ssh.NewSignerFromKey(priv)
}

func Start(authorized ssh.PublicKey, h Handler, extraHostKeys ...ssh.Signer) (*Server, error) {
	hostKey, err := NewSigner()
	if err != nil {
		return nil, err
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	config := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if string(k.Marshal()) == string(authorized.Marshal()) {
				return nil, nil
			}
			return nil, errors.New("key not authorized")
		},
	}
	config.AddHostKey(hostKey)
	for _, k := range extraHostKeys {
		config.AddHostKey(k)
	}
	addr := l.Addr().(*net.TCPAddr)
	s := &Server{Host: addr.IP.String(), Port: addr.Port, HostKey: hostKey.PublicKey(), l: l, config: config, handler: h, conns: map[net.Conn]bool{}}
	s.wg.Add(1)
	go s.accept()
	return s, nil
}

func (s *Server) Accepted() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accepted
}

func (s *Server) Open() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.open
}

func (s *Server) Close() {
	_ = s.l.Close()
	s.wg.Wait()
}

func (s *Server) accept() {
	defer s.wg.Done()
	for {
		c, err := s.l.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.accepted++
		s.conns[c] = true
		s.mu.Unlock()
		go s.serve(c)
	}
}

func (s *Server) CutConnections() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.conns {
		_ = c.Close()
	}
}

func (s *Server) serve(c net.Conn) {
	defer func() {
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
	}()
	conn, chans, reqs, err := ssh.NewServerConn(c, s.config)
	if err != nil {
		_ = c.Close()
		return
	}
	s.mu.Lock()
	s.open++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.open--
		s.mu.Unlock()
	}()
	go ssh.DiscardRequests(reqs)
	go func() {
		for nc := range chans {
			if nc.ChannelType() != "session" {
				_ = nc.Reject(ssh.UnknownChannelType, "only sessions")
				continue
			}
			ch, creqs, err := nc.Accept()
			if err != nil {
				continue
			}
			go s.session(ch, creqs)
		}
	}()
	_ = conn.Wait()
}

func (s *Server) session(ch ssh.Channel, reqs <-chan *ssh.Request) {
	stop := make(chan struct{})
	var once sync.Once
	halt := func() { once.Do(func() { close(stop) }) }
	started := false
	for req := range reqs {
		if req.Type != "exec" || started {
			if req.Type == "signal" {
				halt()
			}
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
			continue
		}
		started = true
		var payload struct{ Command string }
		if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
			_ = req.Reply(false, nil)
			_ = ch.Close()
			return
		}
		_ = req.Reply(true, nil)
		go func() {
			code := s.handler(payload.Command, ch, ch, ch.Stderr(), stop)
			status := make([]byte, 4)
			binary.BigEndian.PutUint32(status, uint32(code))
			_, _ = ch.SendRequest("exit-status", false, status)
			_ = ch.Close()
		}()
	}
	halt()
}

type Machine struct {
	Host string   `json:"host"`
	Port int      `json:"port"`
	User string   `json:"user"`
	As   []string `json:"as"`
}

func (s *Server) Machine() Machine {
	return Machine{Host: s.Host, Port: s.Port, User: "tester", As: []string{"player"}}
}

type Lab struct {
	KeyFile        string             `json:"key_file"`
	KnownHostsFile string             `json:"known_hosts_file"`
	Machines       map[string]Machine `json:"machines"`

	Key ssh.Signer `json:"-"`
}

func NewLab(dir string) (*Lab, error) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	key, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		return nil, err
	}
	l := &Lab{
		KeyFile:        filepath.Join(dir, "tester"),
		KnownHostsFile: filepath.Join(dir, "known_hosts"),
		Machines:       map[string]Machine{},
		Key:            key,
	}
	if err := os.WriteFile(l.KeyFile, pem.EncodeToMemory(block), 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(l.KnownHostsFile, nil, 0o600); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *Lab) Trust(host string, port int, key ssh.PublicKey) error {
	f, err := os.OpenFile(l.KnownHostsFile, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	addr := knownhosts.Normalize(net.JoinHostPort(host, strconv.Itoa(port)))
	if _, err := fmt.Fprintln(f, knownhosts.Line([]string{addr}, key)); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func (l *Lab) Add(name string, s *Server) error {
	l.Machines[name] = s.Machine()
	return l.Trust(s.Host, s.Port, s.HostKey)
}

func (l *Lab) Env() string {
	b, err := json.Marshal(l)
	if err != nil {
		panic(err)
	}
	return string(b)
}
