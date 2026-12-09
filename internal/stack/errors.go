package stack

import (
	"errors"
	"fmt"
	"strings"
)

type CommandError struct {
	Op   string
	Exit int
	Tail string
	Logs []string
}

func (e *CommandError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "docker compose %s failed (exit %d)", e.Op, e.Exit)
	if e.Tail != "" {
		b.WriteString("\n")
		b.WriteString(e.Tail)
	}
	if len(e.Logs) > 0 {
		b.WriteString("\n\nSee the logs:")
		for _, l := range e.Logs {
			b.WriteString("\n  ")
			b.WriteString(l)
		}
	}
	return b.String()
}

type ProblemKind string

const (
	DockerMissing     ProblemKind = "docker not found on PATH"
	EngineUnreachable ProblemKind = "engine not reachable"
	ComposeMissing    ProblemKind = "docker compose missing"
	ComposeTooOld     ProblemKind = "docker compose too old"
)

type Problem struct {
	Kind   ProblemKind
	Detail string
}

func (p *Problem) Error() string {
	if p.Detail == "" {
		return string(p.Kind)
	}
	return string(p.Kind) + ": " + p.Detail
}

func ProblemKindOf(err error) (ProblemKind, bool) {
	var p *Problem
	if errors.As(err, &p) {
		return p.Kind, true
	}
	return "", false
}

func tailLines(s string, n int) string {
	s = strings.TrimRight(s, "\r\n ")
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
