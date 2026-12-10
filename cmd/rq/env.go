package main

import (
	"context"
	"io"
	"net/url"
	"os"
	"time"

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
	StdoutTTY bool
	Build     Build

	Engine stack.Engine

	TesterHardStop time.Duration
	Git            func(ctx context.Context, dir string, args ...string) error
	Server         *url.URL
	ServerSrc      string
	API            func(*url.URL) Server
	ConfigDir      string
	CacheDir       string
	Repo           practice.Repo
	Quest          string
	JSON           bool
	Verbose        bool
	NoColor        bool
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

func (e Env) Progress() io.Writer {
	if e.JSON {
		return e.Stderr
	}
	return e.Stdout
}

type Args struct {
	Pos      []string
	Token    string
	All      bool
	Lang     string
	NoSubmit bool

	WaitTimeout int
	WaitSet     bool
}

type Report struct {
	Text   string
	Fields map[string]any
	Exit   int
}
