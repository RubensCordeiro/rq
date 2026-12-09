package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const defaultServer = "http://localhost:3100"

func dirOrDefault(override, home string, parts ...string) string {
	if override != "" {
		return override
	}
	return filepath.Join(append([]string{home}, parts...)...)
}

func resolveServer(env Env, flagValue string) (*url.URL, string, error) {
	raw, source := flagValue, "flag"
	if raw == "" {
		raw, source = env.Getenv("RQ_SERVER"), "environment"
	}
	if raw == "" {
		cfg, err := readConfig(env.ConfigDir)
		if err != nil {
			return nil, "", err
		}
		raw, source = cfg.Server, "config file"
	}
	if raw == "" {
		raw, source = defaultServer, "default"
	}
	u, err := parseServer(raw)
	return u, source, err
}

type config struct {
	Server     string `json:"server"`
	CatalogURL string `json:"catalog_url"`
}

func readConfig(dir string) (config, error) {
	path := filepath.Join(dir, "config.json")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return config{}, nil
	}
	if err != nil {
		return config{}, playerError("cannot read %s: %v", path, err)
	}
	var cfg config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return config{}, playerError("%s is not valid JSON: %v", path, err)
	}
	return cfg, nil
}

func parseServer(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, playerError("%q is not a server address; use http://localhost:3100 or an https:// URL", raw)
	}
	if u.Scheme == "http" && !isLoopback(u.Hostname()) {
		return nil, playerError("plain http is only allowed for localhost, 127.0.0.1 and ::1; use https for %s", u.Hostname())
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return u, nil
}

func isLoopback(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

func newHTTPClient(server *url.URL) *http.Client {
	host := server.Host
	return &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			Proxy:               http.ProxyFromEnvironment,
			DialContext:         (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			TLSHandshakeTimeout: 5 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 0 && via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme == "http" {
				return errors.New("refused redirect from https to http")
			}
			if req.URL.Host != host {
				return fmt.Errorf("refused redirect to another host (%s)", req.URL.Host)
			}
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}
}
