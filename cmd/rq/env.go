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

	Server    *url.URL
	API       func(*url.URL) Server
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
	Pos   []string
	Token string
	All   bool
}

type Report struct {
	Text   string
	Fields map[string]any
}
