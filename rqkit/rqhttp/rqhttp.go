package rqhttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/internal/core"
)

const channel = "http"

var httpClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

type Client struct {
	t    *rqkit.T
	name string
	base string
}

type Req struct {
	Method string
	Path   string
	Header http.Header
	Body   any
}

type Response struct {
	Status   int
	Header   http.Header
	Body     []byte
	Duration time.Duration

	t      *rqkit.T
	method string
	path   string
}

func App(t *rqkit.T) *Client {
	core.Declare(t, channel)
	base := strings.TrimRight(core.Env(t, "RQ_APP_URL"), "/")
	if base == "" {
		misuse(t, "RQ_APP_URL is not set")
	}
	return &Client{t: t, name: "app", base: base}
}

func misuse(t *rqkit.T, format string, args ...any) {
	fmt.Fprintf(os.Stderr, "rqhttp: "+format+"\n", args...)
	core.ErrorPanic(t)
}

func (c *Client) Get(path string) *Response {
	return c.Do(Req{Method: http.MethodGet, Path: path})
}

func (c *Client) Post(path string, body any) *Response {
	return c.Do(Req{Method: http.MethodPost, Path: path, Body: body})
}

func (c *Client) request(r Req) (*http.Request, string) {
	method := r.Method
	if method == "" {
		method = http.MethodGet
	}
	var body io.Reader
	if r.Body != nil {
		raw, err := json.Marshal(r.Body)
		if err != nil {
			misuse(c.t, "the request body is not valid JSON: %v", err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(c.t.Context(), method, c.base+r.Path, body)
	if err != nil {
		misuse(c.t, "cannot build the request: %v", err)
	}
	for k, vs := range r.Header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	if r.Body != nil && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, method
}

func (c *Client) Do(r Req) *Response {
	leave := core.Enter(c.t, channel, core.Player)
	defer leave()
	req, method := c.request(r)
	start := time.Now()
	res, err := httpClient.Do(req)
	var raw []byte
	if err == nil {
		raw, err = io.ReadAll(res.Body)
		_ = res.Body.Close()
	}
	if err != nil {
		c.fail(err)
	}
	return &Response{
		Status:   res.StatusCode,
		Header:   res.Header,
		Body:     raw,
		Duration: time.Since(start),
		t:        c.t,
		method:   method,
		path:     r.Path,
	}
}

func (c *Client) fail(err error) {
	if c.t.Context().Err() != nil || errors.Is(err, context.DeadlineExceeded) {
		core.FailTimeout(c.t)
	}
	c.t.Fail(rqkit.MsgHTTPRefused, rqkit.P{"service": c.name})
}

func (r *Response) Expect(status int) *Response {
	if r.Status != status {
		r.t.Fail(rqkit.MsgHTTPStatus, rqkit.P{"method": r.method, "path": r.path, "got": r.Status, "want": status})
	}
	return r
}

func (r *Response) JSON(v any) {
	if err := json.Unmarshal(r.Body, v); err != nil {
		r.t.Fail(rqkit.MsgHTTPBadJSON, rqkit.P{"path": r.path})
	}
}
