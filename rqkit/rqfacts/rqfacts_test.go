package rqfacts_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/rqfacts"
)

const factsOK = `{
  "schema": 1,
  "run": {"stage": "S1", "images": {"tester": "sha256:aaa", "helpers": "sha256:bbb"}},
  "collectors": {
    "container_logs": {"status": "ok", "data": {"box": {"tail": ["started", "ready"], "lines": 2}}}
  },
  "probes": {}
}`

const manifest = `id: demo
challenge_version: 1.0.0
kind: challenge
channels: [facts]
stages:
  - id: S1
    facts: [container_logs]
`

func factsEnv(t *testing.T, text string) map[string]string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "facts.json")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(text))
	return map[string]string{"RQ_FACTS": path, "RQ_FACTS_SHA256": hex.EncodeToString(sum[:])}
}

func run(t *testing.T, manifest string, env map[string]string, checks ...func(t *rqkit.T)) (int, results.Part) {
	t.Helper()
	var reqs []rqkit.Requirement
	for i, c := range checks {
		reqs = append(reqs, rqkit.Requirement{ID: "S1.R" + string(rune('1'+i)), Title: "x", Check: c})
	}
	tt := rqkit.Tester{
		Manifest: []byte(manifest),
		Stages:   []rqkit.Stage{{ID: "S1", Title: "One", Requirements: reqs}},
	}
	dir := t.TempDir()
	full := map[string]string{"RQ_STAGES": "S1", "RQ_SEED": "a", "RQ_NONCE": "n", "RQ_OUT": dir}
	for k, v := range env {
		full[k] = v
	}
	code := rqkit.Run(tt, full, nil)
	p, err := results.ReadPart(dir)
	if err != nil {
		t.Fatal(err)
	}
	return code, p
}

func readLogs(t *rqkit.T) {
	rqfacts.Collector[rqfacts.ContainerLogs](t, "container_logs")
}

func expect(t *testing.T, code int, p results.Part, wantExit int, wantStatus results.Status, wantCode, wantMessage string) {
	t.Helper()
	r := p.Stages[0].Requirements[0]
	if code != wantExit || r.Status != wantStatus || r.Code != wantCode || r.Message != wantMessage {
		t.Fatalf("exit %d requirement %+v", code, r)
	}
}

func TestAChangedFileEndsTheRunAsErrorWithFactsChanged(t *testing.T) {
	env := factsEnv(t, factsOK)
	if err := os.WriteFile(env["RQ_FACTS"], []byte(factsOK+" "), 0o644); err != nil {
		t.Fatal(err)
	}
	code, p := run(t, manifest, env, readLogs)
	expect(t, code, p, 2, results.Error, "rq.error.facts_changed", "facts.json changed after rq wrote it")
}

func TestAnOKEntryReturnsItsData(t *testing.T) {
	var got rqfacts.ContainerLogs
	code, p := run(t, manifest, factsEnv(t, factsOK), func(t *rqkit.T) {
		got = rqfacts.Collector[rqfacts.ContainerLogs](t, "container_logs")
	})
	expect(t, code, p, 0, results.Pass, "", "")
	want := rqfacts.ContainerLogs{"box": {Tail: []string{"started", "ready"}, Lines: 2}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func withLogsEntry(entry string) string {
	return `{"schema": 1, "run": {}, "collectors": {"container_logs": ` + entry + `}, "probes": {}}`
}

func TestAPlayerFailedEntryFailsWithTheExitCodeAndTheOutputTail(t *testing.T) {
	text := withLogsEntry(`{"status": "player_failed", "code": "build_failed",
		"data": {"exit_code": 17, "stdout_tail": "step 1\nstep 2\n", "stderr_tail": "no such file\n"}}`)
	code, p := run(t, manifest, factsEnv(t, text), readLogs)
	expect(t, code, p, 1, results.Fail, "rq.probe.player_failed", "container_logs failed: exit code 17")
	want := []string{"step 1", "step 2", "no such file"}
	if got := p.Stages[0].Requirements[0].Detail; !reflect.DeepEqual(got, want) {
		t.Fatalf("detail %q", got)
	}
}

func TestALongOutputKeepsItsLastLinesInDetail(t *testing.T) {
	var out strings.Builder
	for i := 1; i <= 50; i++ {
		fmt.Fprintf(&out, "line %d\\n", i)
	}
	text := withLogsEntry(`{"status": "player_failed", "data": {"exit_code": 1, "stderr_tail": "` + out.String() + `"}}`)
	_, p := run(t, manifest, factsEnv(t, text), readLogs)
	got := p.Stages[0].Requirements[0].Detail
	if len(got) != 20 || got[0] != "line 31" || got[19] != "line 50" {
		t.Fatalf("detail %q", got)
	}
}

func TestAnErrorEntryEndsTheRunAsError(t *testing.T) {
	text := withLogsEntry(`{"status": "error", "code": "engine_unavailable", "message": "Docker did not answer"}`)
	code, p := run(t, manifest, factsEnv(t, text), readLogs)
	expect(t, code, p, 2, results.Error, "rq.error.probe_failed", "rq could not collect container_logs")
	want := []string{"engine_unavailable: Docker did not answer"}
	if got := p.Stages[0].Requirements[0].Detail; !reflect.DeepEqual(got, want) {
		t.Fatalf("detail %q", got)
	}
}

func TestASkippedEntryFailsWithProbeSkipped(t *testing.T) {
	code, p := run(t, manifest, factsEnv(t, withLogsEntry(`{"status": "skipped"}`)), readLogs)
	expect(t, code, p, 1, results.Fail, "rq.probe.skipped", "container_logs did not run because an earlier step failed")
}

func TestAnIDTheStageDoesNotListIsRefused(t *testing.T) {
	unlisted := strings.Replace(manifest, "facts: [container_logs]", "facts: [inspect]", 1)
	code, p := run(t, unlisted, factsEnv(t, factsOK), readLogs)
	expect(t, code, p, 2, results.Error, "rq.error.tester_panic", "the Tester crashed in S1.R1")
}

func TestAProbeIsReadByItsIDInBothManifestForms(t *testing.T) {
	text := `{"schema": 1, "run": {}, "collectors": {}, "probes": {
		"cache_hit_after_edit": {"status": "ok", "data": {"total": 9}},
		"health": {"status": "ok", "data": {"total": 2}}}}`
	probes := strings.Replace(manifest, "facts: [container_logs]",
		"probes: [cache_hit_after_edit, {id: health, timeout_s: 20}]", 1)
	var got []int
	code, p := run(t, probes, factsEnv(t, text), func(t *rqkit.T) {
		for _, id := range []string{"cache_hit_after_edit", "health"} {
			got = append(got, rqfacts.Probe[struct{ Total int }](t, id).Total)
		}
	})
	expect(t, code, p, 0, results.Pass, "", "")
	if !reflect.DeepEqual(got, []int{9, 2}) {
		t.Fatalf("got %v", got)
	}
}

func TestWriteReturnsTheSHA256OfTheBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "facts.json")
	sum, err := rqfacts.Write(path, rqfacts.File{Run: rqfacts.RunInfo{Stage: "S1"}})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256(raw)
	if sum != hex.EncodeToString(want[:]) {
		t.Fatalf("got %s for %s", sum, raw)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got["schema"] != 1.0 || got["run"] == nil ||
		!reflect.DeepEqual(got["collectors"], map[string]any{}) || !reflect.DeepEqual(got["probes"], map[string]any{}) {
		t.Fatalf("file %s", raw)
	}
}

func TestWriteRefusesAFileOverFiveMegabytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "facts.json")
	big := json.RawMessage(`"` + strings.Repeat("a", 5<<20) + `"`)
	_, err := rqfacts.Write(path, rqfacts.File{Probes: map[string]rqfacts.Entry{"p": {Status: rqfacts.OK, Data: big}}})
	if err == nil {
		t.Fatal("want an error")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the file was written: %v", err)
	}
}

func TestThePartMetaCarriesTheFactsHashAndTheImages(t *testing.T) {
	env := factsEnv(t, factsOK)
	_, p := run(t, manifest, env, readLogs)
	want := map[string]string{"tester": "sha256:aaa", "helpers": "sha256:bbb"}
	if p.Meta.FactsSHA256 != env["RQ_FACTS_SHA256"] || !reflect.DeepEqual(p.Meta.Images, want) {
		t.Fatalf("meta %+v", p.Meta)
	}
}

func TestTheFileIsOpenedOncePerProcess(t *testing.T) {
	env := factsEnv(t, factsOK)
	code, p := run(t, manifest, env, readLogs, func(t *rqkit.T) {
		if err := os.Remove(env["RQ_FACTS"]); err != nil {
			panic(err)
		}
		readLogs(t)
	})
	if code != 0 {
		t.Fatalf("exit %d requirements %+v", code, p.Stages[0].Requirements)
	}
}

func TestATesterWithoutTheFactsChannelIsRefused(t *testing.T) {
	undeclared := strings.Replace(manifest, "channels: [facts]", "channels: []", 1)
	code, p := run(t, undeclared, factsEnv(t, factsOK), readLogs)
	expect(t, code, p, 2, results.Error, "rq.error.channel_undeclared", "channel facts is not listed in the manifest")
}

func TestAWrongSchemaOrBadJSONIsRefused(t *testing.T) {
	for name, text := range map[string]string{
		"wrong schema": strings.Replace(factsOK, `"schema": 1`, `"schema": 2`, 1),
		"bad JSON":     `{"schema": 1,`,
	} {
		t.Run(name, func(t *testing.T) {
			code, p := run(t, manifest, factsEnv(t, text), readLogs)
			expect(t, code, p, 2, results.Error, "rq.error.tester_panic", "the Tester crashed in S1.R1")
		})
	}
}

func TestAnEntryWithAnUnknownStatusIsNotReadAsOK(t *testing.T) {
	code, p := run(t, manifest, factsEnv(t, withLogsEntry(`{"status": "timed_out", "data": {}}`)), readLogs)
	expect(t, code, p, 2, results.Error, "rq.error.tester_panic", "the Tester crashed in S1.R1")
}
