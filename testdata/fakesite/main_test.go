package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func get(t *testing.T, token string) *http.Response {
	t.Helper()
	srv := httptest.NewServer(newHandler([]byte(sampleCatalog)))
	t.Cleanup(srv.Close)
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/me", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestMeAnswers200ForTheTestToken(t *testing.T) {
	resp := get(t, "test-token")
	if resp.StatusCode != 200 {
		t.Fatalf("status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"email_address":"fixture@example.com"`) || !strings.Contains(string(body), `"label":"laptop"`) {
		t.Fatalf("body %q", body)
	}
}

func TestMeAnswers401ForAnyOtherToken(t *testing.T) {
	for _, token := range []string{"", "wrong"} {
		if resp := get(t, token); resp.StatusCode != 401 {
			t.Fatalf("token %q: status %d", token, resp.StatusCode)
		}
	}
}

const sampleCatalog = `{"schema":1,"sequence":1,"generated_at":"2026-12-09T14:03:11Z","entries":[]}`

func TestServesTheCatalogAtTheKitsPath(t *testing.T) {
	srv := httptest.NewServer(newHandler([]byte(sampleCatalog)))
	t.Cleanup(srv.Close)
	resp, err := http.Get(srv.URL + "/kits/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || string(body) != sampleCatalog {
		t.Fatalf("status %d body %q", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content type %q", ct)
	}
}
