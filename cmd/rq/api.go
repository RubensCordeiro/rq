package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/RubensCordeiro/rq/rqkit/catalog"
)

var errTokenRefused = errors.New("token refused")

type identity struct {
	Email string
	Label string
}

type catalogReply struct {
	Status  int
	Elapsed time.Duration
	Catalog catalog.Catalog
}

type Server interface {
	Me(ctx context.Context, token string) (identity, error)
	FetchCatalog(ctx context.Context, rawURL string) (catalogReply, error)
}

func (e Env) api() Server {
	if e.API != nil {
		return e.API(e.Server)
	}
	return httpServer{base: e.Server, client: newHTTPClient(e.Server)}
}

func displayServer(u *url.URL) string {
	c := *u
	c.User = nil
	return c.String()
}

type httpServer struct {
	base   *url.URL
	client *http.Client
}

func (s httpServer) Me(ctx context.Context, token string) (identity, error) {
	shown := displayServer(s.base)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, shown+"/api/v1/me", nil)
	if err != nil {
		return identity{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		return identity{}, s.requestError(ctx, err, s.base)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusUnauthorized:
		return identity{}, &ExitError{Code: exitPlayer, Msg: fmt.Sprintf("%s refused the token. Check it on the settings page.", shown), Err: errTokenRefused}
	case resp.StatusCode >= 500:
		return identity{}, &ExitError{Code: exitOffline, Msg: fmt.Sprintf("%s answered with an error (%d). Try again later.", shown, resp.StatusCode)}
	default:
		return identity{}, fmt.Errorf("%s answered %d to the token check", shown, resp.StatusCode)
	}

	var body struct {
		Player struct {
			Email string `json:"email_address"`
		} `json:"player"`
		Token struct {
			Label string `json:"label"`
		} `json:"token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return identity{}, fmt.Errorf("%s sent an answer rq cannot read: %w", shown, err)
	}
	return identity{Email: body.Player.Email, Label: body.Token.Label}, nil
}

func (s httpServer) FetchCatalog(ctx context.Context, rawURL string) (catalogReply, error) {
	target, err := parseServer(rawURL)
	if err != nil {
		return catalogReply{}, err
	}
	shown := displayServer(target)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, shown, nil)
	if err != nil {
		return catalogReply{}, err
	}
	req.Header.Set("Accept", "application/json")
	start := time.Now()
	resp, err := s.client.Do(req)
	if err != nil {
		return catalogReply{}, s.requestError(ctx, err, target)
	}
	defer resp.Body.Close()
	reply := catalogReply{Status: resp.StatusCode, Elapsed: time.Since(start)}
	if resp.StatusCode != http.StatusOK {
		return reply, &ExitError{Code: exitOffline, Msg: fmt.Sprintf("%s answered %d", shown, resp.StatusCode)}
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&reply.Catalog); err != nil {
		return reply, &ExitError{Code: exitOffline, Msg: fmt.Sprintf("%s sent a catalog rq cannot read", shown)}
	}
	return reply, nil
}

func (s httpServer) requestError(ctx context.Context, err error, target *url.URL) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	shown := displayServer(target)
	var netErr net.Error
	var opErr *net.OpError
	if errors.As(err, &opErr) || (errors.As(err, &netErr) && netErr.Timeout()) {
		msg := fmt.Sprintf("Cannot reach %s.", shown)
		if isLoopback(target.Hostname()) {
			msg += " Is bin/play running?"
		}
		return &ExitError{Code: exitOffline, Msg: msg}
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Errorf("request to %s failed: %w", shown, urlErr.Err)
	}
	return err
}
