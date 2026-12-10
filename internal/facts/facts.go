// Package facts writes facts.json: what rq saw of the Player's work before the Tester starts.
package facts

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"runtime"
	"strings"
	"time"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/rqkit/manifest"
	"github.com/RubensCordeiro/rq/rqkit/rqfacts"
)

const (
	containerLogs = "container_logs"
	tailBytes     = 8 << 10
)

type Stage struct {
	Manifest    manifest.Stage
	Run         rqfacts.RunInfo
	Engine      stack.Engine
	Project     stack.Project
	Now         func() time.Time
	Probes      Registry
	ProbeBudget time.Duration
	QuestDir    string
	Progress    io.Writer
}

// Write collects what the Stage lists, writes the file at path and returns its hash.
func Write(ctx context.Context, s Stage, path string) (string, error) {
	start := s.Now()
	containers, err := s.Engine.Ps(ctx, s.Project)
	if err != nil {
		return "", err
	}
	f := rqfacts.File{Run: s.Run, Collectors: map[string]rqfacts.Entry{}}
	if f.Run.Engine, err = engineInfo(ctx, s.Engine); err != nil {
		return "", err
	}
	f.Run.Images = map[string]string{}
	for _, c := range containers {
		info, err := s.Engine.Inspect(ctx, c.Name)
		if err != nil {
			return "", err
		}
		f.Run.Images[c.Service] = info.Image
	}
	for _, id := range s.Manifest.Facts {
		f.Collectors[id] = s.timed(start, func() rqfacts.Entry {
			logs, err := collectLogs(ctx, s, containers)
			var e rqfacts.Entry
			if err == nil {
				e, err = okEntry(logs)
			}
			if err != nil {
				return failedEntry(rqfacts.Error, "engine_unavailable", err.Error(), nil)
			}
			return e
		})
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
	}
	if err := runProbes(ctx, s, &f, start); err != nil {
		return "", err
	}
	now := s.Now()
	f.Run.WrittenAt = now.UTC().Format(time.RFC3339)
	f.Run.WallMs = now.Sub(start).Milliseconds()
	return rqfacts.Write(path, f)
}

func (s Stage) timed(start time.Time, collect func() rqfacts.Entry) rqfacts.Entry {
	began := s.Now()
	e := collect()
	e.StartedMs = began.Sub(start).Milliseconds()
	e.DurationMs = s.Now().Sub(began).Milliseconds()
	return e
}

func engineInfo(ctx context.Context, eng stack.Engine) (rqfacts.Engine, error) {
	version, err := eng.Version(ctx)
	if err != nil {
		return rqfacts.Engine{}, err
	}
	host, err := eng.Host(ctx)
	if err != nil {
		return rqfacts.Engine{}, err
	}
	return rqfacts.Engine{
		Name:       strings.ReplaceAll(strings.ToLower(string(host.Kind)), " ", "-"),
		Version:    version.Docker,
		Cgroup:     "v" + host.CgroupVersion,
		Arch:       runtime.GOARCH,
		MemTotalMB: host.MemTotal >> 20,
	}, nil
}

func collectLogs(ctx context.Context, s Stage, containers []stack.Container) (rqfacts.ContainerLogs, error) {
	p := s.Manifest.FactsParams.ContainerLogs
	logs := rqfacts.ContainerLogs{}
	for _, service := range p.Services {
		var out strings.Builder
		found := false
		for _, c := range containers {
			if c.Service != service {
				continue
			}
			found = true
			text, err := s.Engine.ContainerLogs(ctx, c.Name, p.Tail)
			if err != nil {
				return nil, err
			}
			out.WriteString(text)
		}
		if !found {
			return nil, fmt.Errorf("the service %s has no container in the project %s", service, s.Project.Name)
		}
		tail := lines(lastBytes(out.String()))
		logs[service] = rqfacts.ServiceLogs{Tail: tail, Lines: len(tail)}
	}
	return logs, nil
}

// lastBytes cuts the start of s, at a line break when there is one, so it is at most tailBytes long.
func lastBytes(s string) string {
	if len(s) <= tailBytes {
		return s
	}
	cut := len(s) - tailBytes
	if _, rest, found := strings.Cut(s[cut-1:], "\n"); found && rest != "" {
		return rest
	}
	return s[cut:]
}

func lines(s string) []string {
	out := []string{}
	for line := range strings.Lines(s) {
		out = append(out, strings.TrimRight(line, "\r\n"))
	}
	return out
}

func okEntry(data any) (rqfacts.Entry, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return rqfacts.Entry{}, fmt.Errorf("cannot encode facts: %w", err)
	}
	return rqfacts.Entry{Status: rqfacts.OK, Data: raw}, nil
}
