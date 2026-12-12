package fakeservertest_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit/fakeserver"
	"github.com/RubensCordeiro/rq/rqkit/fakeservertest"
)

type stub struct {
	mu     sync.Mutex
	script []byte
	resets int
}

func (s *stub) kind() fakeserver.Kind {
	return fakeserver.Kind{
		Name:    "stub",
		Version: "0.1.0",
		Public: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTeapot)
		}),
		Script: func(doc []byte) (int, []fakeserver.ScriptError) {
			var parsed struct {
				Scenarios []string `json:"scenarios"`
			}
			dec := json.NewDecoder(bytes.NewReader(doc))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&parsed); err != nil {
				return 0, []fakeserver.ScriptError{{Path: "$", Message: err.Error()}}
			}
			s.mu.Lock()
			s.script = doc
			s.mu.Unlock()
			return len(parsed.Scenarios), nil
		},
		CurrentScript: func() []byte {
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.script
		},
		Reset: func() {
			s.mu.Lock()
			s.resets++
			s.script = []byte(`{"scenarios": []}`)
			s.mu.Unlock()
		},
		Control: func(action string, args map[string]any) (any, error) {
			return nil, fmt.Errorf("unknown action %q", action)
		},
		Counter: func() map[string]int64 {
			s.mu.Lock()
			defer s.mu.Unlock()
			return map[string]int64{"resets": int64(s.resets)}
		},
	}
}

func TestContract(t *testing.T) {
	s := &stub{script: []byte(`{"scenarios": []}`)}
	fakeservertest.Run(t, s.kind())
}
