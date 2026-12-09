package main

import (
	"io"
	"net/url"
	"time"
)

type Build struct {
	Version string
	Commit  string
	Go      string
}

type Env struct {
	Stdout    io.Writer
	Stderr    io.Writer
	Getenv    func(string) string
	Home      string
	Cwd       string
	Now       func() time.Time
	Pid       int
	StdoutTTY bool
	Build     Build

	Server    *url.URL
	ConfigDir string
	RepoDir   string
	JSON      bool
	Verbose   bool
	NoColor   bool
}

func (e Env) Progress() io.Writer {
	if e.JSON {
		return e.Stderr
	}
	return e.Stdout
}

type Args struct {
	Pos []string
}

type Report struct {
	Text   string
	Fields map[string]any
}
