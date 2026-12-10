package facts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/RubensCordeiro/rq/rqkit/rqfacts"
)

// Probe is a timed action rq runs against the Player's work.
// It returns a *ScriptError when the Player's script failed. Any other error is ours.
type Probe func(ctx context.Context, h *Host) (data any, err error)

type Registry map[string]Probe

const defaultProbeTimeout = 120 * time.Second

type recipe struct {
	id      string
	timeout time.Duration
}

// A probe is listed by its id alone, or as a recipe with an id key.
func recipeOf(entry any) recipe {
	r := recipe{timeout: defaultProbeTimeout}
	if m, ok := entry.(map[string]any); ok {
		r.id, _ = m["id"].(string)
		if s, ok := m["timeout_s"].(int); ok && s > 0 {
			r.timeout = time.Duration(s) * time.Second
		}
		return r
	}
	r.id, _ = entry.(string)
	return r
}

func runProbes(ctx context.Context, s Stage, f *rqfacts.File, start time.Time) error {
	if len(s.Manifest.Probes) == 0 {
		return nil
	}
	home, err := os.MkdirTemp("", "rq-probe-home-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(home) }()
	h := &Host{dir: s.QuestDir, home: home, engine: s.Engine, project: s.Project.Name, quest: s.Run.Challenge}
	all, cancel := context.WithTimeout(ctx, s.ProbeBudget)
	defer cancel()
	f.Probes = map[string]rqfacts.Entry{}
	for _, listed := range s.Manifest.Probes {
		r := recipeOf(listed)
		fmt.Fprintf(s.Progress, "Running probe %s...\n", r.id)
		f.Probes[r.id] = s.timed(start, func() rqfacts.Entry { return runProbe(all, s.Probes[r.id], h, r.timeout) })
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return nil
}

func runProbe(ctx context.Context, probe Probe, h *Host, timeout time.Duration) rqfacts.Entry {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if ctx.Err() != nil {
		return failedEntry(rqfacts.Error, "probe_timeout", "no probe time was left in this Stage", nil)
	}
	h.refused = nil
	data, err := probe(ctx, h)
	if h.refused != nil {
		return failedEntry(rqfacts.Error, "refused_target", h.refused.Error(), nil)
	}
	return probeEntry(data, err, ctx.Err() != nil)
}

func probeEntry(data any, err error, overTime bool) rqfacts.Entry {
	var script *ScriptError
	if errors.As(err, &script) {
		code := "script_failed"
		if overTime {
			code = "script_timeout"
		}
		return failedEntry(rqfacts.PlayerFailed, code, err.Error(), script.Result)
	}
	if err != nil && overTime {
		return failedEntry(rqfacts.Error, "probe_timeout", err.Error(), nil)
	}
	var e rqfacts.Entry
	if err == nil {
		e, err = okEntry(data)
	}
	if err != nil {
		return failedEntry(rqfacts.Error, "probe_failed", err.Error(), nil)
	}
	return e
}

func failedEntry(status rqfacts.Status, code, message string, data any) rqfacts.Entry {
	raw, err := json.Marshal(data)
	if err != nil {
		raw = nil
	}
	return rqfacts.Entry{Status: status, Code: code, Message: message, Data: raw}
}
