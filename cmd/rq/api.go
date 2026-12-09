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
)

type identity struct {
	Email string
	Label string
}

type Server interface {
	Me(ctx context.Context, token string) (identity, error)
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
		return identity{}, s.requestError(ctx, err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusUnauthorized:
		return identity{}, playerError("%s refused the token. Check it on the settings page.", shown)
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

func (s httpServer) requestError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	shown := displayServer(s.base)
	var netErr net.Error
	var opErr *net.OpError
	if errors.As(err, &opErr) || (errors.As(err, &netErr) && netErr.Timeout()) {
		msg := fmt.Sprintf("Cannot reach %s.", shown)
		if isLoopback(s.base.Hostname()) {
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
