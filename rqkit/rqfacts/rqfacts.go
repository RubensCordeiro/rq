package rqfacts

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/internal/core"
)

const (
	channel = "facts"
	// t.Detail keeps only its first 20 lines, and the end of an output is what matters.
	detailLines = 20
)

type ContainerLogs map[string]ServiceLogs

type ServiceLogs struct {
	Tail  []string `json:"tail"`
	Lines int      `json:"lines"`
}

func Collector[D any](t *rqkit.T, id string) D {
	core.Declare(t, channel)
	if !slices.Contains(core.RunningStage(t).Facts, id) {
		misuse(t, "the manifest does not list the collector %q for this Stage", id)
	}
	return data[D](t, id, open(t).Collectors[id])
}

func Probe[D any](t *rqkit.T, id string) D {
	core.Declare(t, channel)
	if !slices.ContainsFunc(core.RunningStage(t).Probes, func(p any) bool { return probeID(p) == id }) {
		misuse(t, "the manifest does not list the probe %q for this Stage", id)
	}
	return data[D](t, id, open(t).Probes[id])
}

// A probe is listed by its id alone, or as a recipe with an id key.
func probeID(p any) any {
	if recipe, ok := p.(map[string]any); ok {
		return recipe["id"]
	}
	return p
}

func misuse(t *rqkit.T, format string, args ...any) {
	fmt.Fprintf(os.Stderr, "rqfacts: "+format+"\n", args...)
	core.ErrorPanic(t)
}

func data[D any](t *rqkit.T, id string, e Entry) D {
	switch e.Status {
	case OK:
	case PlayerFailed:
		failPlayer(t, id, e)
	case Error:
		t.Detail("%s: %s", e.Code, e.Message)
		t.Error(rqkit.MsgProbeFailed, rqkit.P{"probe": id})
	case Skipped:
		t.Fail(rqkit.MsgProbeSkipped, rqkit.P{"probe": id})
	default:
		misuse(t, "the entry %q has status %q", id, e.Status)
	}
	var d D
	if err := json.Unmarshal(e.Data, &d); err != nil {
		misuse(t, "the data of %q: %v", id, err)
	}
	return d
}

func failPlayer(t *rqkit.T, id string, e Entry) {
	var out struct {
		ExitCode   int    `json:"exit_code"`
		StdoutTail string `json:"stdout_tail"`
		StderrTail string `json:"stderr_tail"`
	}
	// A failed entry may have no data at all.
	_ = json.Unmarshal(e.Data, &out)
	var lines []string
	for _, tail := range []string{out.StdoutTail, out.StderrTail} {
		for line := range strings.Lines(tail) {
			lines = append(lines, strings.TrimRight(line, "\n"))
		}
	}
	for _, line := range lines[max(0, len(lines)-detailLines):] {
		t.Detail("%s", line)
	}
	t.Fail(rqkit.MsgProbePlayerFailed, rqkit.P{"probe": id, "exit_code": out.ExitCode})
}

type opened struct{ File }

func (*opened) Close() error { return nil }

func open(t *rqkit.T) File {
	return core.Shared(t, "rqfacts", func() *opened { return &opened{read(t)} }).File
}

func read(t *rqkit.T) File {
	raw, err := os.ReadFile(core.Env(t, "RQ_FACTS"))
	if err != nil {
		misuse(t, "cannot read RQ_FACTS: %v", err)
	}
	sum := hash(raw)
	if sum != core.Env(t, "RQ_FACTS_SHA256") {
		t.Error(rqkit.MsgFactsChanged, nil)
	}
	var f File
	if err := json.Unmarshal(raw, &f); err != nil {
		misuse(t, "facts.json is not valid: %v", err)
	}
	if f.Schema != schema {
		misuse(t, "facts.json has schema %d, this Tester reads %d", f.Schema, schema)
	}
	core.SetFactsMeta(t, sum, f.Run.Images)
	return f
}
