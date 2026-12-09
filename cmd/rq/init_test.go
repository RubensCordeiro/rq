package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
)

func initHarness(t *testing.T) *harness {
	t.Helper()
	return doctorHarness(t, &doctorAPI{reply: goodCatalog()}, goodEngine())
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestInitInAnEmptyFolderWritesEveryFile(t *testing.T) {
	h := initHarness(t)
	dir := filepath.Join(h.env.Cwd, "practice")
	if code := h.run("init", dir); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, h.stdout.String(), h.stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		t.Fatalf("no git repo: %v", err)
	}
	rqYml := read(t, filepath.Join(dir, "rq.yml"))
	for _, want := range []string{"schema: 1", "play_language: python-fastapi", "ui_language: en"} {
		if !strings.Contains(rqYml, want) {
			t.Errorf("rq.yml lacks %q:\n%s", want, rqYml)
		}
	}
	if !strings.Contains(read(t, filepath.Join(dir, "ruff.toml")), "line-length = 100") {
		t.Error("ruff.toml is not the managed copy")
	}
	ignore := read(t, filepath.Join(dir, ".gitignore"))
	for _, want := range []string{".rq/*", "!.rq/manifest.json", "!.rq/briefs/"} {
		if !strings.Contains(ignore, want) {
			t.Errorf(".gitignore lacks %q:\n%s", want, ignore)
		}
	}
	entries, err := os.ReadDir(filepath.Join(dir, "quests"))
	if err != nil || len(entries) != 0 {
		t.Errorf("quests/ should exist and be empty: %v %v", entries, err)
	}
	var manifest struct {
		Schema int
		Files  []any
	}
	if err := json.Unmarshal([]byte(read(t, filepath.Join(dir, ".rq", "manifest.json"))), &manifest); err != nil || manifest.Schema != 1 {
		t.Errorf("bad manifest: %v %+v", err, manifest)
	}
	out := h.stdout.String()
	for _, want := range []string{"rq.yml", "ruff.toml", ".gitignore", "quests/", ".rq/manifest.json", "version"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestInitIgnoreRulesKeepOnlyTheManifestAndBriefs(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	h := initHarness(t)
	dir := filepath.Join(h.env.Cwd, "practice")
	if code := h.run("init", dir); code != 0 {
		t.Fatalf("exit %d", code)
	}
	for path, content := range map[string]string{
		".rq/state.json":             "{}",
		".rq/briefs/a-b/S1.first.md": "x",
		".rq/run/n/results.json":     "{}",
	} {
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, err := exec.Command("git", "-C", dir, "status", "--porcelain", "-uall").Output()
	if err != nil {
		t.Fatal(err)
	}
	status := string(out)
	for _, want := range []string{".rq/manifest.json", ".rq/briefs/a-b/S1.first.md"} {
		if !strings.Contains(status, want) {
			t.Errorf("%s should be tracked:\n%s", want, status)
		}
	}
	for _, bad := range []string{".rq/state.json", ".rq/run/"} {
		if strings.Contains(status, bad) {
			t.Errorf("%s should be ignored:\n%s", bad, status)
		}
	}
}

func TestInitASecondRunExitsOneAndChangesNothing(t *testing.T) {
	h := initHarness(t)
	dir := filepath.Join(h.env.Cwd, "practice")
	h.run("init", dir)
	before := snapshot(t, dir)
	if code := h.run("init", dir); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(h.stderr.String(), "already a Practice repo") {
		t.Errorf("stderr: %s", h.stderr.String())
	}
	if after := snapshot(t, dir); after != before {
		t.Errorf("folder changed:\n%s\n---\n%s", before, after)
	}
}

func snapshot(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if info.IsDir() {
			b.WriteString(rel + "/\n")
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "%s %x\n", rel, sha256.Sum256(data))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestInitMakesNoCommit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	h := initHarness(t)
	dir := filepath.Join(h.env.Cwd, "practice")
	h.run("init", dir)
	out, _ := exec.Command("git", "-C", dir, "rev-list", "--all", "--count").Output()
	if strings.TrimSpace(string(out)) != "0" {
		t.Errorf("commits: %s", out)
	}
}

func TestInitWithAFailingDoctorStillExitsZero(t *testing.T) {
	h := doctorHarness(t, &doctorAPI{catalogErr: &ExitError{Code: exitOffline, Msg: "Cannot reach x."}},
		&stacktest.Fake{VersionErr: &stack.Problem{Kind: stack.DockerMissing}})
	dir := filepath.Join(h.env.Cwd, "practice")
	if code := h.run("init", dir); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, h.stdout.String(), h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "docker was not found") {
		t.Errorf("doctor output missing:\n%s", h.stdout.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "rq.yml")); err != nil {
		t.Error(err)
	}
}

func gitRecorder(h *harness) *[][]string {
	var calls [][]string
	h.env.Git = func(_ context.Context, _ string, args ...string) error {
		calls = append(calls, args)
		return nil
	}
	return &calls
}

func TestInitInsideAnExistingGitRepoDoesNotRunGitInitAgain(t *testing.T) {
	h := initHarness(t)
	calls := gitRecorder(h)
	dir := filepath.Join(h.env.Cwd, "practice")
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code := h.run("init", dir); code != 0 {
		t.Fatalf("exit %d\n%s", code, h.stderr.String())
	}
	if len(*calls) != 0 {
		t.Errorf("git was run: %v", *calls)
	}
}

func TestInitInAFolderWithoutGitRunsGitInitOnce(t *testing.T) {
	h := initHarness(t)
	calls := gitRecorder(h)
	if code := h.run("init", filepath.Join(h.env.Cwd, "new")); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if len(*calls) != 1 || (*calls)[0][0] != "init" {
		t.Errorf("git calls: %v", *calls)
	}
}

func TestInitManifestListsRuffTomlWithItsSha256(t *testing.T) {
	h := initHarness(t)
	dir := filepath.Join(h.env.Cwd, "practice")
	h.run("init", dir)
	sum := sha256.Sum256([]byte(read(t, filepath.Join(dir, "ruff.toml"))))
	var m struct {
		Schema int `json:"schema"`
		Files  []struct {
			Path, Sha256, Owner string
		} `json:"files"`
	}
	if err := json.Unmarshal([]byte(read(t, filepath.Join(dir, ".rq", "manifest.json"))), &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Files) != 1 || m.Files[0].Path != "ruff.toml" || m.Files[0].Owner != "managed" || m.Files[0].Sha256 != hex.EncodeToString(sum[:]) {
		t.Errorf("manifest: %+v", m)
	}
}

func TestInitWithAnUnknownLanguageExitsOne(t *testing.T) {
	h := initHarness(t)
	dir := filepath.Join(h.env.Cwd, "practice")
	if code := h.run("init", "--lang", "go", dir); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("folder was made")
	}
	if code := h.run("init", "--lang", "python-fastapi", dir); code != 0 {
		t.Fatalf("exit %d", code)
	}
}

func TestInitJSONPrintsTheFilesAndTheDoctorResult(t *testing.T) {
	h := initHarness(t)
	dir := filepath.Join(h.env.Cwd, "practice")
	if code := h.run("init", "--json", dir); code != 0 {
		t.Fatalf("exit %d\n%s", code, h.stderr.String())
	}
	out := h.json()
	files, _ := out["files"].([]any)
	if len(files) == 0 {
		t.Errorf("files: %v", out["files"])
	}
	doc, _ := out["doctor"].(map[string]any)
	if doc == nil || doc["checks"] == nil || doc["exit"] == nil {
		t.Errorf("doctor: %v", out["doctor"])
	}
}

func TestInitWithoutADirUsesTheCurrentFolder(t *testing.T) {
	h := initHarness(t)
	if code := h.run("init"); code != 0 {
		t.Fatalf("exit %d\n%s", code, h.stderr.String())
	}
	if _, err := os.Stat(filepath.Join(h.env.Cwd, "rq.yml")); err != nil {
		t.Error(err)
	}
}
