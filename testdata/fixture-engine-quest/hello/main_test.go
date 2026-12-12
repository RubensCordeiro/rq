package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHelloAnswers200WithHelloAndSetsXHelloFromTheEnvironment(t *testing.T) {
	t.Setenv("HELLO_NAME", "engine")
	srv := httptest.NewServer(handler())
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != 200 || strings.TrimSpace(string(body)) != "hello" {
		t.Errorf("status %d, body %q", resp.StatusCode, body)
	}
	if got := resp.Header.Get("X-Hello"); got != "engine" {
		t.Errorf("X-Hello %q", got)
	}
}

func TestHealthcheckExits1WithNoServerAndExits0WithOne(t *testing.T) {
	srv := httptest.NewServer(handler())
	url := srv.URL + "/"

	if code := healthcheck(url); code != 0 {
		t.Errorf("with a server: exit %d", code)
	}
	srv.Close()
	if code := healthcheck(url); code != 1 {
		t.Errorf("with no server: exit %d", code)
	}
}

func TestHealthcheckExits1WhenTheServerDoesNotAnswer200(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	if code := healthcheck(srv.URL + "/"); code != 1 {
		t.Errorf("exit %d", code)
	}
}
