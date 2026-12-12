package fakeserver

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime/debug"
	"strconv"
	"sync"
	"time"
)

type Kind struct {
	Name          string
	Version       string
	Build         string
	Public        http.Handler
	Script        func(doc []byte) (scenarios int, errs []ScriptError)
	CurrentScript func() []byte
	Reset         func()
	Control       func(action string, args map[string]any) (any, error)
	Counter       func() any
	Admin         http.Handler
}

type ScriptError struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

type Config struct {
	Name        string
	Token       string
	AdminCIDR   string
	ImageDigest string
	PublicHost  string
	PublicPort  int
	AdminPort   int
	Stdout      io.Writer
}

const maxBody = 1 << 20

type Server struct {
	kind    Kind
	config  Config
	started time.Time

	resetMu sync.Mutex
	log     *requestLog

	adminSrv  *http.Server
	adminLn   net.Listener
	publicSrv *http.Server

	mu           sync.Mutex
	publicLn     net.Listener
	publicAddr   string
	publicListen string
}

func Start(k Kind, c Config) (*Server, error) {
	if c.Token == "" {
		return nil, errors.New("RQ_ADMIN_TOKEN is not set")
	}
	ip, err := adminIP(c.AdminCIDR)
	if err != nil {
		return nil, err
	}
	s := &Server{kind: k, config: c, started: time.Now()}
	s.log = newRequestLog(c.Name, s.started)

	adminLn, err := net.Listen("tcp", net.JoinHostPort(ip.String(), strconv.Itoa(c.AdminPort)))
	if err != nil {
		return nil, fmt.Errorf("admin listener: %w", err)
	}
	publicLn, err := net.Listen("tcp", net.JoinHostPort(c.PublicHost, strconv.Itoa(c.PublicPort)))
	if err != nil {
		_ = adminLn.Close()
		return nil, fmt.Errorf("public listener: %w", err)
	}
	s.adminLn = adminLn
	s.publicLn = publicLn
	s.publicAddr = publicLn.Addr().String()
	s.publicListen = net.JoinHostPort(c.PublicHost, strconv.Itoa(publicLn.Addr().(*net.TCPAddr).Port))

	s.adminSrv = &http.Server{Handler: s.adminHandler(), ReadHeaderTimeout: 10 * time.Second}
	public := k.Public
	if public == nil {
		public = http.NotFoundHandler()
	}
	stdout := c.Stdout
	if stdout == nil {
		stdout = io.Discard
	}
	lines := &lineWriter{out: stdout}
	s.publicSrv = &http.Server{Handler: s.log.wrap(lines.wrap(public)), ReadHeaderTimeout: 10 * time.Second}

	go func() { _ = s.adminSrv.Serve(adminLn) }()
	go func() { _ = s.publicSrv.Serve(publicLn) }()
	return s, nil
}

func adminIP(cidr string) (net.IP, error) {
	_, subnet, err := net.ParseCIDR(cidr)
	if err != nil {
		return nil, fmt.Errorf("RQ_ADMIN_CIDR %q is not a CIDR: %w", cidr, err)
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, fmt.Errorf("list interfaces: %w", err)
	}
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip := ipNet.IP.To4()
		if ip == nil || ip.IsUnspecified() || !subnet.Contains(ip) {
			continue
		}
		return ip, nil
	}
	return nil, fmt.Errorf("no interface has an address in RQ_ADMIN_CIDR %s", cidr)
}

func (s *Server) PublicAddr() string { return s.publicAddr }

func (s *Server) switchPublic(open bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if (s.publicLn != nil) == open {
		return nil
	}
	if !open {
		err := s.publicLn.Close()
		s.publicLn = nil
		return err
	}
	ln, err := net.Listen("tcp", s.publicListen)
	if err != nil {
		return err
	}
	s.publicLn = ln
	go func() { _ = s.publicSrv.Serve(ln) }()
	return nil
}

func (s *Server) AdminAddr() string { return s.adminLn.Addr().String() }

func (s *Server) Close() error {
	return errors.Join(s.adminSrv.Close(), s.publicSrv.Close())
}

func (s *Server) adminHandler() http.Handler {
	open := http.NewServeMux()
	guarded := http.NewServeMux()
	open.HandleFunc("GET /_rq/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	})
	open.Handle("/", s.requireToken(guarded))

	guarded.HandleFunc("GET /_rq/info", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"api":          "rq.fake/1",
			"kind":         s.kind.Name,
			"name":         s.config.Name,
			"version":      s.kind.Version,
			"build":        s.build(),
			"image_digest": s.config.ImageDigest,
		})
	})
	guarded.HandleFunc("GET /_rq/now", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"now_ms": time.Since(s.started).Milliseconds()})
	})
	guarded.HandleFunc("POST /_rq/reset", func(w http.ResponseWriter, r *http.Request) {
		epoch := s.reset()
		writeJSON(w, http.StatusOK, map[string]any{"epoch": epoch})
	})
	guarded.HandleFunc("GET /_rq/script", func(w http.ResponseWriter, r *http.Request) {
		doc := []byte("null")
		if s.kind.CurrentScript != nil {
			if current := s.kind.CurrentScript(); current != nil {
				doc = current
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(doc)
	})
	guarded.HandleFunc("PUT /_rq/script", func(w http.ResponseWriter, r *http.Request) {
		doc, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"errors": []ScriptError{{Path: "$", Message: "script is larger than 1 MB"}}})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if s.kind.Script == nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"errors": []ScriptError{{Path: "$", Message: "this Fake takes no script"}}})
			return
		}
		scenarios, errs := s.kind.Script(doc)
		if len(errs) > 0 {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"errors": errs})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "scenarios": scenarios})
	})
	guarded.HandleFunc("GET /_rq/requests", func(w http.ResponseWriter, r *http.Request) {
		s.log.handle(w, r)
	})
	guarded.HandleFunc("GET /_rq/counters", func(w http.ResponseWriter, r *http.Request) {
		var counters any = map[string]any{}
		if s.kind.Counter != nil {
			if got := s.kind.Counter(); got != nil {
				counters = got
			}
		}
		writeJSON(w, http.StatusOK, counters)
	})
	guarded.HandleFunc("POST /_rq/control", s.control)
	if s.kind.Admin != nil {
		guarded.Handle("/_rq/", s.kind.Admin)
	}
	return open
}

func (s *Server) control(w http.ResponseWriter, r *http.Request) {
	var args map[string]any
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&args); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "body must be a JSON object with an action"})
		return
	}
	action, _ := args["action"].(string)
	var result any
	var err error
	switch {
	case action == "":
		err = errors.New("missing action")
	case action == "refuse", action == "accept":
		if err = s.switchPublic(action == "accept"); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	case s.kind.Control == nil:
		err = fmt.Errorf("unknown action %q", action)
	default:
		result, err = s.kind.Control(action, args)
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if result == nil {
		result = map[string]any{"ok": true}
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) requireToken(next http.Handler) http.Handler {
	want := sha256.Sum256([]byte("Bearer " + s.config.Token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := sha256.Sum256([]byte(r.Header.Get("Authorization")))
		if s.config.Token == "" || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "admin calls need Authorization: Bearer <RQ_ADMIN_TOKEN>"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) build() string {
	if s.kind.Build != "" {
		return s.kind.Build
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	for _, setting := range info.Settings {
		if setting.Key == "vcs.revision" {
			return setting.Value
		}
	}
	return "unknown"
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) reset() int64 {
	s.resetMu.Lock()
	defer s.resetMu.Unlock()
	if s.kind.Reset != nil {
		s.kind.Reset()
	}
	return s.log.reset()
}
