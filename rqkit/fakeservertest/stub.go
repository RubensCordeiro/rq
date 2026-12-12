package fakeservertest

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/RubensCordeiro/rq/rqkit/fakeserver"
)

type Object struct {
	Key    string `json:"key"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Stub is a Kind that answers every public call with 202 and logs what the
// request headers tell it to: X-Route sets the scenario and extra.route,
// X-Verify sets extra.verify, and each X-Extra-<name> header sets extra.<name>
// (dashes become underscores, a whole number becomes a number). Objects is what GET /_rq/objects lists.
type Stub struct {
	Name    string
	Version string
	Objects []Object

	mu      sync.Mutex
	script  []byte
	actions []map[string]any
	calls   map[string]int
	public  int
}

func (s *Stub) Script() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.script
}

func (s *Stub) Actions() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]map[string]any(nil), s.actions...)
}

func (s *Stub) PublicHits() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.public
}

func (s *Stub) Kind() fakeserver.Kind {
	s.calls = map[string]int{}
	name, version := s.Name, s.Version
	if name == "" {
		name = "http"
	}
	if version == "" {
		version = "1.0.0"
	}
	return fakeserver.Kind{
		Name:    name,
		Version: version,
		Public:  http.HandlerFunc(s.handlePublic),
		Admin:   http.HandlerFunc(s.admin),
		Script: func(doc []byte) (int, []fakeserver.ScriptError) {
			s.mu.Lock()
			s.script = doc
			s.mu.Unlock()
			return 1, nil
		},
		Counter: func() any {
			s.mu.Lock()
			defer s.mu.Unlock()
			routes := map[string]any{}
			for id, n := range s.calls {
				routes[id] = map[string]any{"calls": n}
			}
			return map[string]any{"routes": routes, "profile": "healthy"}
		},
		Control: func(action string, args map[string]any) (any, error) {
			s.mu.Lock()
			s.actions = append(s.actions, args)
			s.mu.Unlock()
			return nil, nil
		},
	}
}

func (s *Stub) handlePublic(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.public++
	id := r.Header.Get("X-Route")
	s.calls[id]++
	s.mu.Unlock()
	l := fakeserver.LogOf(r)
	if id != "" {
		l.Scenario(id)
		l.Extra("route", id)
	}
	l.Step(1)
	l.Extra("profile", "healthy")
	l.Extra("verify", r.Header.Get("X-Verify"))
	for name, values := range r.Header {
		extra, ok := strings.CutPrefix(name, "X-Extra-")
		if !ok {
			continue
		}
		extra = strings.ReplaceAll(strings.ToLower(extra), "-", "_")
		if n, err := strconv.Atoi(values[0]); err == nil {
			l.Extra(extra, n)
		} else {
			l.Extra(extra, values[0])
		}
	}
	_, _ = io.Copy(io.Discard, r.Body)
	w.WriteHeader(http.StatusAccepted)
}

func (s *Stub) admin(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/_rq/objects" || r.Method != http.MethodGet {
		http.NotFound(w, r)
		return
	}
	prefix := r.URL.Query().Get("prefix")
	keys := []Object{}
	for _, o := range s.Objects {
		if strings.HasPrefix(o.Key, prefix) {
			keys = append(keys, o)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"keys": keys})
}
