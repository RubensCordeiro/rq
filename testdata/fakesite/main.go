package main

import (
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
)

const goodToken = "test-token"

func newHandler(catalog []byte) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /kits/catalog.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(catalog)
	})
	mux.HandleFunc("GET /api/v1/me", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer "+goodToken {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":"unauthorized"}`)
			return
		}
		fmt.Fprint(w, `{"player":{"email_address":"fixture@example.com"},"token":{"label":"laptop"}}`)
	})
	return mux
}

func main() {
	addr := flag.String("addr", "127.0.0.1:0", "address to listen on")
	catalogPath := flag.String("catalog", "rqkit/testdata/catalog/catalog.json", "catalog file to serve at /kits/catalog.json")
	flag.Parse()
	catalog, err := os.ReadFile(*catalogPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	l, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("http://%s\n", l.Addr())
	if err := http.Serve(l, newHandler(catalog)); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
