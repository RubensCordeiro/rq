package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/internal/practice"
)

const fakeTofu = "#!/bin/sh\necho tofu\n"

func fakeTofuSHA() string {
	s := sha256.Sum256([]byte(fakeTofu))
	return hex.EncodeToString(s[:])
}

func pinTofu(t *testing.T, repo string) {
	t.Helper()
	body := fmt.Sprintf("tools:\n  tofu:\n    version: 1.13.11\n    platforms:\n      %s_%s: {archive_sha256: %s, archive_size: 1234, binary_sha256: %s}\n",
		runtime.GOOS, runtime.GOARCH, strings.Repeat("c", 64), fakeTofuSHA())
	if err := os.WriteFile(filepath.Join(repo, "quests", "fixture-hello-counter", "versions.yml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func cacheTofu(t *testing.T, h *harness, body string) {
	t.Helper()
	path := filepath.Join(h.vars["RQ_CACHE_DIR"], "tools", fakeTofuSHA(), "tofu")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestToolListWithNoPinsSaysSo(t *testing.T) {
	h, _, _ := startedQuest(t, noServices)
	if code := h.run("tool", "list"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if got := strings.TrimSpace(h.stdout.String()); got != "This Quest pins no host tools." {
		t.Fatalf("stdout %q", got)
	}
}

func TestToolFetchOfAToolTheQuestDoesNotPinExitsOneAndListsThePins(t *testing.T) {
	h, _, _ := startedQuest(t, noServices)
	if code := h.run("tool", "fetch", "tofu"); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if got := h.stderr.String(); !strings.Contains(got, `does not pin a host tool called "tofu". It pins none.`) {
		t.Fatalf("stderr %q", got)
	}
}

func TestToolFetchWithNoPinsAndNoNameSaysSo(t *testing.T) {
	h, _, _ := startedQuest(t, noServices)
	if code := h.run("tool", "fetch"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if got := strings.TrimSpace(h.stdout.String()); got != "This Quest pins no host tools." {
		t.Fatalf("stdout %q", got)
	}
}

func TestToolListShowsTheThreeStates(t *testing.T) {
	h, repo, _ := startedQuest(t, noServices)
	pinTofu(t, repo)
	for _, c := range []struct{ body, want string }{
		{"", "not fetched"},
		{fakeTofu, "cached"},
		{"changed", "hash mismatch"},
	} {
		if c.body != "" {
			cacheTofu(t, h, c.body)
		}
		if code := h.run("tool", "list"); code != 0 {
			t.Fatalf("%s: exit %d: %s", c.want, code, h.stderr.String())
		}
		if got := strings.Fields(h.stdout.String()); strings.Join(got, " ") != "tofu 1.13.11 "+c.want {
			t.Fatalf("stdout %q, want tofu 1.13.11 %s", h.stdout.String(), c.want)
		}
		h.run("tool", "list", "--json")
		tools, _ := h.json()["tools"].([]any)
		if len(tools) != 1 {
			t.Fatalf("json tools: %s", h.stdout.String())
		}
		tool := tools[0].(map[string]any)
		if tool["name"] != "tofu" || tool["version"] != "1.13.11" || tool["status"] != c.want {
			t.Fatalf("json tool %v, want status %s", tool, c.want)
		}
	}
}

func TestToolFetchFromTheCacheSaysAlreadyFetched(t *testing.T) {
	h, repo, _ := startedQuest(t, noServices)
	pinTofu(t, repo)
	cacheTofu(t, h, fakeTofu)
	if code := h.run("tool", "fetch", "tofu"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if got := strings.TrimSpace(h.stdout.String()); got != "tofu 1.13.11 already fetched" {
		t.Fatalf("stdout %q", got)
	}
}

func TestToolFetchTakesTheLockButListDoesNot(t *testing.T) {
	h, repo, _ := startedQuest(t, noServices)
	pinTofu(t, repo)
	cacheTofu(t, h, fakeTofu)
	release, err := practice.Repo{Dir: repo}.Lock(999)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if code := h.run("tool", "fetch"); code != 1 || !strings.Contains(h.stderr.String(), "another rq command is running") {
		t.Fatalf("fetch: exit %d: %s", code, h.stderr.String())
	}
	if code := h.run("tool", "list"); code != 0 {
		t.Fatalf("list: exit %d: %s", code, h.stderr.String())
	}
}

func TestToolWithoutASubcommandShowsTheUsage(t *testing.T) {
	h, _, _ := startedQuest(t, noServices)
	if code := h.run("tool"); code != 1 || !strings.Contains(h.stderr.String(), "rq tool fetch [<name>]") {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
}

func TestDoctorMapsTheToolStatesToOkWarnAndFail(t *testing.T) {
	h, repo, _ := questDoctor(t, noServices)
	pinTofu(t, repo)
	wantCheck(t, h, "tools", "warn", "tofu 1.13.11 is not fetched yet. Run rq tool fetch.")
	cacheTofu(t, h, fakeTofu)
	wantCheck(t, h, "tools", "ok", "tofu 1.13.11 is cached")
	cacheTofu(t, h, "changed")
	wantCheck(t, h, "tools", "fail", "tofu 1.13.11 does not match its pin. Run rq tool fetch.")
	if code := h.run("doctor"); code != 2 {
		t.Fatalf("exit %d, want 2\n%s", code, h.stdout.String())
	}
}

func TestDoctorHasNoToolsCheckWhenTheQuestPinsNone(t *testing.T) {
	h, _, _ := questDoctor(t, noServices)
	h.run("doctor", "--json")
	_, by := checkIDs(t, h)
	if _, ok := by["tools"]; ok {
		t.Fatalf("unexpected tools check: %s", h.stdout.String())
	}
}
