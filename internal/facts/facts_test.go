package facts_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/internal/facts"
	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/manifest"
	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/rqfacts"
)

const challenge = `id: fixture/lab
challenge_version: 1.0.0
kind: challenge
channels: [facts]
stages:
  - id: S1
    facts: [container_logs]
    facts_params:
      container_logs: {services: [box], tail: 20}
    probes: [fake]
`

func writeFacts(t *testing.T) (path, sum string) {
	t.Helper()
	m, err := manifest.Read([]byte(challenge))
	if err != nil {
		t.Fatal(err)
	}
	eng := &stacktest.Fake{
		Containers:  []stack.Container{{Name: "quest-box", Service: "box"}},
		Inspections: map[string]stack.ContainerInfo{"quest-box": {Image: "sha256:box"}},
		LogsOf:      map[string]string{"quest-box": "ready\n"},
	}
	path = filepath.Join(t.TempDir(), "facts.json")
	sum, err = facts.Write(context.Background(), facts.Stage{
		Manifest:    m.Stages[0],
		Engine:      eng,
		Now:         time.Now,
		Probes:      facts.Registry{"fake": func(context.Context, *facts.Host) (any, error) { return map[string]int{"answer": 42}, nil }},
		ProbeBudget: m.ProbeBudget(),
		Progress:    os.Stderr,
	}, path)
	if err != nil {
		t.Fatal(err)
	}
	return path, sum
}

func judge(t *testing.T, path, sum string) (int, results.PartRequirement) {
	t.Helper()
	out := t.TempDir()
	code := rqkit.Run(rqkit.Tester{
		Manifest: []byte(challenge),
		Stages: []rqkit.Stage{{ID: "S1", Title: "One", Requirements: []rqkit.Requirement{{ID: "S1.R1", Title: "x", Check: func(t *rqkit.T) {
			logs := rqfacts.Collector[rqfacts.ContainerLogs](t, "container_logs")
			probe := rqfacts.Probe[map[string]int](t, "fake")
			if logs["box"].Lines != 1 || probe["answer"] != 42 {
				t.Fail(rqkit.Msg("wrong", "wrong facts"), nil)
			}
		}}}}},
	}, map[string]string{"RQ_STAGES": "S1", "RQ_SEED": "a", "RQ_NONCE": "n", "RQ_OUT": out, "RQ_FACTS": path, "RQ_FACTS_SHA256": sum}, nil)
	p, err := results.ReadPart(out)
	if err != nil {
		t.Fatal(err)
	}
	return code, p.Stages[0].Requirements[0]
}

func TestATesterReadsTheFactsAndProbeResultsThatRqWrote(t *testing.T) {
	path, sum := writeFacts(t)

	if code, r := judge(t, path, sum); code != 0 || r.Status != results.Pass {
		t.Fatalf("exit %d: %+v", code, r)
	}
}

func TestATesterRefusesAFactsFileChangedAfterRqWroteIt(t *testing.T) {
	path, sum := writeFacts(t)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, ' '), 0o644); err != nil {
		t.Fatal(err)
	}

	if code, r := judge(t, path, sum); code != 2 || r.Code != "rq.error.facts_changed" {
		t.Fatalf("exit %d: %+v", code, r)
	}
}

func TestAProbeIsRefusedAnUnlabelledContainerWhenTheQuestOrProjectNameIsEmpty(t *testing.T) {
	cases := map[string]struct{ project, quest string }{
		"no Quest id":     {"rq-fixture-lab", ""},
		"no project name": {"", "fixture/lab"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "facts.json")
			_, err := facts.Write(context.Background(), facts.Stage{
				Manifest: manifest.Stage{ID: "S1", Probes: []any{"fake"}},
				Run:      rqfacts.RunInfo{Challenge: c.quest},
				Project:  stack.Project{Name: c.project},
				Engine:   &stacktest.Fake{Inspections: map[string]stack.ContainerInfo{"postgres": {}}},
				Now:      time.Now,
				Probes: facts.Registry{"fake": func(ctx context.Context, h *facts.Host) (any, error) {
					return h.Container(ctx, "postgres")
				}},
				ProbeBudget: time.Minute,
				Progress:    io.Discard,
			}, path)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var f rqfacts.File
			if err := json.Unmarshal(raw, &f); err != nil {
				t.Fatal(err)
			}
			if e := f.Probes["fake"]; e.Status != rqfacts.Error || e.Code != "refused_target" {
				t.Errorf("entry %+v", e)
			}
		})
	}
}
