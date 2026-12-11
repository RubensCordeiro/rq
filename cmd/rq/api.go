package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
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

var errSiteUnreachable = errors.New("site not reachable")

type submitAnswer struct {
	Duplicate bool   `json:"duplicate"`
	Status    string `json:"status"`
	Quest     struct {
		ID    string `json:"id"`
		State string `json:"state"`
	} `json:"quest"`
	XP struct {
		Awarded int `json:"awarded"`
		Total   int `json:"total"`
	} `json:"xp"`
	Debriefs []struct {
		Stage string `json:"stage"`
		URL   string `json:"url"`
		New   bool   `json:"new"`
	} `json:"debriefs"`
}

type submitReply struct {
	Code       int
	Reason     string
	Answer     submitAnswer
	RetryAfter time.Duration
}

type progressReply struct {
	Code int
	Body json.RawMessage
}

type deviceCode struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

type deviceAnswer struct {
	Token string
	Error string
}

type Server interface {
	StartDevice(ctx context.Context, label string) (deviceCode, error)
	PollDevice(ctx context.Context, code string) (deviceAnswer, error)
	SubmitResult(ctx context.Context, token string, body []byte) (submitReply, error)
	Me(ctx context.Context, token string) (identity, error)
	FetchCatalog(ctx context.Context, rawURL string) (catalogReply, error)
	Progress(ctx context.Context, token string) (progressReply, error)
}

func (e Env) api() Server {
	if e.API != nil {
		return e.API(e.Server)
	}
	return httpServer{base: e.Server, client: newHTTPClient(e.Server), version: e.Build.Version}
}

func displayServer(u *url.URL) string {
	c := *u
	c.User = nil
	return c.String()
}

type httpServer struct {
	base    *url.URL
	client  *http.Client
	version string
}

func (s httpServer) Me(ctx context.Context, token string) (identity, error) {
	shown := displayServer(s.base)
	req, err := s.newRequest(ctx, http.MethodGet, "/api/v1/me", nil)
	if err != nil {
		return identity{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := s.client.Do(req)
	if err != nil {
		return identity{}, s.requestError(ctx, err, s.base)
	}
	defer func() { _ = resp.Body.Close() }()

	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusUnauthorized:
		return identity{}, &ExitError{Code: exitPlayer, Msg: fmt.Sprintf("%s refused the token. Check it on the settings page.", shown), Err: errTokenRefused}
	case resp.StatusCode >= 500:
		return identity{}, serverTrouble(shown, resp.StatusCode)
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

func (s httpServer) Progress(ctx context.Context, token string) (progressReply, error) {
	req, err := s.newRequest(ctx, http.MethodGet, "/api/v1/progress", nil)
	if err != nil {
		return progressReply{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "rq/"+s.version)
	resp, err := s.client.Do(req)
	if err != nil {
		return progressReply{}, s.requestError(ctx, err, s.base)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return progressReply{}, s.requestError(ctx, err, s.base)
	}
	return progressReply{Code: resp.StatusCode, Body: body}, nil
}

func serverTrouble(shown string, status int) error {
	if status < 500 {
		return nil
	}
	return serverErrorExit(shown, status)
}

func serverErrorExit(shown string, status int) error {
	return &ExitError{Code: exitOffline, Msg: fmt.Sprintf("%s answered with an error (%d). Try again later.", shown, status)}
}

func (s httpServer) newRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, displayServer(s.base)+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	return req, nil
}

func (s httpServer) postJSON(ctx context.Context, path string, payload any) (int, []byte, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, err
	}
	req, err := s.newRequest(ctx, http.MethodPost, path, bytes.NewReader(data))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "rq/"+s.version)
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, nil, s.requestError(ctx, err, s.base)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, nil, s.requestError(ctx, err, s.base)
	}
	return resp.StatusCode, body, nil
}

func (s httpServer) StartDevice(ctx context.Context, label string) (deviceCode, error) {
	shown := displayServer(s.base)
	status, body, err := s.postJSON(ctx, "/api/v1/device/code", map[string]string{"label": label})
	if err != nil {
		return deviceCode{}, err
	}
	if err := serverTrouble(shown, status); err != nil {
		return deviceCode{}, err
	}
	var code deviceCode
	if status != http.StatusOK || json.Unmarshal(body, &code) != nil || code.DeviceCode == "" || code.UserCode == "" {
		return deviceCode{}, fmt.Errorf("%s answered %d to the login request", shown, status)
	}
	return code, nil
}

func (s httpServer) PollDevice(ctx context.Context, code string) (deviceAnswer, error) {
	shown := displayServer(s.base)
	status, body, err := s.postJSON(ctx, "/api/v1/device/token", map[string]string{"device_code": code})
	if err != nil {
		return deviceAnswer{}, err
	}
	if err := serverTrouble(shown, status); err != nil {
		return deviceAnswer{}, err
	}
	var answer struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	_ = json.Unmarshal(body, &answer)
	switch {
	case status == http.StatusOK && answer.AccessToken != "":
		return deviceAnswer{Token: answer.AccessToken}, nil
	case status == http.StatusBadRequest && answer.Error != "":
		return deviceAnswer{Error: answer.Error}, nil
	}
	return deviceAnswer{}, fmt.Errorf("%s answered %d to the login check", shown, status)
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
	defer func() { _ = resp.Body.Close() }()
	reply := catalogReply{Status: resp.StatusCode, Elapsed: time.Since(start)}
	if resp.StatusCode != http.StatusOK {
		return reply, &ExitError{Code: exitOffline, Msg: fmt.Sprintf("%s answered %d", shown, resp.StatusCode)}
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&reply.Catalog); err != nil {
		return reply, &ExitError{Code: exitOffline, Msg: fmt.Sprintf("%s sent a catalog rq cannot read", shown)}
	}
	return reply, nil
}

func (s httpServer) SubmitResult(ctx context.Context, token string, body []byte) (submitReply, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, displayServer(s.base)+"/api/v1/results", bytes.NewReader(body))
	if err != nil {
		return submitReply{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "rq/"+s.version)

	resp, err := s.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return submitReply{}, ctx.Err()
		}
		return submitReply{}, fmt.Errorf("%w: %v", errSiteUnreachable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	reply := submitReply{Code: resp.StatusCode}
	if secs, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && secs > 0 {
		reply.RetryAfter = time.Duration(secs) * time.Second
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return submitReply{}, fmt.Errorf("%w: %v", errSiteUnreachable, err)
	}
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(data, &reply.Answer); err != nil {
			return reply, fmt.Errorf("%s sent an answer rq cannot read: %w", displayServer(s.base), err)
		}
		return reply, nil
	}
	var failure struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(data, &failure) == nil && failure.Error != "" {
		reply.Reason = failure.Error
	} else {
		reply.Reason = fmt.Sprintf("the site answered %d", resp.StatusCode)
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
