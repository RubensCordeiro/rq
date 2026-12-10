package main

import (
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sync"
)

const goodToken = "test-token"

func newKitsHandler(catalog []byte, kitsDir string) http.Handler {
	mux := http.NewServeMux()
	if kitsDir != "" {
		mux.Handle("GET /kits/", http.StripPrefix("/kits/", http.FileServer(http.Dir(kitsDir))))
	} else {
		mux.HandleFunc("GET /kits/catalog.json", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Write(catalog)
		})
	}
	mux.HandleFunc("GET /api/v1/me", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer "+goodToken {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":"unauthorized"}`)
			return
		}
		fmt.Fprint(w, `{"player":{"email_address":"fixture@example.com"},"token":{"label":"laptop"}}`)
	})
	var mu sync.Mutex
	seen := map[[32]byte]bool{}
	mux.HandleFunc("POST /api/v1/results", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer "+goodToken {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":"unauthorized"}`)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
		var file struct {
			Challenge string `json:"challenge"`
			Status    string `json:"status"`
		}
		if err != nil || json.Unmarshal(body, &file) != nil || file.Challenge == "" || file.Status == "" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			fmt.Fprint(w, `{"error":"the body is not a results file"}`)
			return
		}
		hash := sha256.Sum256(body)
		mu.Lock()
		duplicate := seen[hash]
		seen[hash] = true
		attempt := len(seen)
		mu.Unlock()
		state, awarded := "in_progress", 0
		if file.Status == "pass" {
			state, awarded = "cleared", 110
		}
		reply := map[string]any{
			"attempt_id": attempt,
			"duplicate":  duplicate,
			"status":     file.Status,
			"quest":      map[string]any{"id": file.Challenge, "state": state},
			"xp":         map[string]any{"awarded": awarded, "total": awarded},
			"debriefs":   []any{},
		}
		json.NewEncoder(w).Encode(reply)
	})
	return mux
}

func main() {
	addr := flag.String("addr", "127.0.0.1:0", "address to listen on")
	catalogPath := flag.String("catalog", "rqkit/testdata/catalog/catalog.json", "catalog file to serve at /kits/catalog.json")
	kitsDir := flag.String("kits", "", "folder served under /kits/ (catalog.json and files/); replaces -catalog")
	flag.Parse()
	var catalog []byte
	if *kitsDir == "" {
		var err error
		if catalog, err = os.ReadFile(*catalogPath); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	l, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("http://%s\n", l.Addr())
	if err := http.Serve(l, newKitsHandler(catalog, *kitsDir)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
