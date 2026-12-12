package main

import (
	"context"
	"io"
	"math/rand/v2"
	"net/url"
	"os"
	"time"

	"github.com/RubensCordeiro/rq/internal/facts"
	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack"
)

type Build struct {
	Version string
	Commit  string
	Go      string
}

type Env struct {
	Stdin     io.Reader
	Stdout    io.Writer
	Stderr    io.Writer
	Getenv    func(string) string
	Home      string
	Cwd       string
	Now       func() time.Time
	Pid       int
	Sleep     func(ctx context.Context, d time.Duration) error
	Jitter    func() float64
	StdinTTY  bool
	StdoutTTY bool
	Build     Build

	Engine   stack.Engine
	FreeDisk func(dir string) (int64, error)
	LookPath func(name string) (string, error)
	Registry string
	Probes   facts.Registry

	After       func(d time.Duration) <-chan time.Time
	ResetBudget time.Duration
	Git         func(ctx context.Context, dir string, args ...string) error
	Server      *url.URL
	ServerSrc   string
	API         func(*url.URL) Server
	ConfigDir   string
	CacheDir    string
	Repo        practice.Repo
	Quest       string
	JSON        bool
	Verbose     bool
	NoColor     bool
	stopped     *[]string
	modified    *[]string
}

func (e Env) after(d time.Duration) <-chan time.Time {
	if e.After != nil {
		return e.After(d)
	}
	return time.After(d)
}

func (e Env) engine() stack.Engine {
	if e.Engine != nil {
		return e.Engine
	}
	var verbose io.Writer
	if e.Verbose {
		verbose = e.Stderr
	}
	return stack.NewCLI(os.Environ(), verbose)
}

func (e Env) sleep(ctx context.Context, d time.Duration) error {
	if e.Sleep != nil {
		return e.Sleep(ctx, d)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func (e Env) jittered(d time.Duration) time.Duration {
	j := rand.Float64
	if e.Jitter != nil {
		j = e.Jitter
	}
	return d + time.Duration(j()*float64(d/5))
}

func (e Env) Progress() io.Writer {
	if e.JSON {
		return e.Stderr
	}
	return e.Stdout
}

type Args struct {
	Pos       []string
	Token     string
	TokenSet  bool
	All       bool
	Lang      string
	NoSubmit  bool
	NoReset   bool
	NoQuality bool
	As        string
	Yes       bool
	Unsafe    bool

	WaitTimeout int
	WaitSet     bool
}

type Report struct {
	Text   string
	Fields map[string]any
	Exit   int
}
