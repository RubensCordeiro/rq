package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
)

const engineQuest = "id: fixture/hello-counter\nservices: []\nsandbox:\n  kind: engine\n"

func scriptTool(t *testing.T, h *harness, repo, body string) {
	t.Helper()
	script := "#!/bin/sh\n" + body
	sum := sha256.Sum256([]byte(script))
	sha := hex.EncodeToString(sum[:])
	versions := fmt.Sprintf("tools:\n  tofu:\n    version: 1.13.11\n    platforms:\n      %s_%s: {archive_sha256: %s, archive_size: 1234, binary_sha256: %s}\n",
		runtime.GOOS, runtime.GOARCH, strings.Repeat("c", 64), sha)
	if err := os.WriteFile(filepath.Join(repo, "quests", "fixture-hello-counter", "versions.yml"), []byte(versions), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(h.vars["RQ_CACHE_DIR"], "tools", sha, "tofu")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func localSocket(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "docker.sock")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return "unix://" + path
}

func toolRunHarness(t *testing.T, questYML, body string) (*harness, string) {
	t.Helper()
	h, repo, _ := startedQuest(t, questYML)
	h.env.Engine = nil
	scriptTool(t, h, repo, body)
	if err := os.MkdirAll(filepath.Join(repo, "quests", "fixture-hello-counter", "challenge", "starter"), 0o755); err != nil {
		t.Fatal(err)
	}
	h.vars["DOCKER_HOST"] = localSocket(t)
	return h, repo
}

func TestToolRunDoesNotPassTheShellsVariablesToTheTool(t *testing.T) {
	t.Setenv("TF_VAR_x", "1")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret")
	t.Setenv("DOCKER_CONTEXT", "other")
	h, _ := toolRunHarness(t, noServices, "env\n")
	h.vars["TF_VAR_x"] = "1"
	if code := h.run("tool", "tofu"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	out := h.stdout.String()
	for _, banned := range []string{"TF_VAR_x", "AWS_", "DOCKER_CONTEXT"} {
		if strings.Contains(out, banned) {
			t.Fatalf("%s reached the tool:\n%s", banned, out)
		}
	}
	if !strings.Contains(out, "DOCKER_HOST="+h.vars["DOCKER_HOST"]+"\n") || !strings.Contains(out, "HOME="+h.env.Home+"\n") {
		t.Fatalf("env:\n%s", out)
	}
}

func TestToolRunAddsTheAutomationVariablesOnlyWhenStdinIsNotATerminal(t *testing.T) {
	h, _ := toolRunHarness(t, noServices, "env\n")
	h.run("tool", "tofu")
	if !strings.Contains(h.stdout.String(), "TF_IN_AUTOMATION=1\n") || !strings.Contains(h.stdout.String(), "TF_INPUT=0\n") {
		t.Fatalf("env:\n%s", h.stdout.String())
	}
	h.env.StdinTTY = true
	h.run("tool", "tofu")
	if strings.Contains(h.stdout.String(), "TF_") {
		t.Fatalf("env:\n%s", h.stdout.String())
	}
}

func TestToolRunUsesDockerHostFromRQsOwnEnvironmentBeforeTheContext(t *testing.T) {
	h, _ := toolRunHarness(t, noServices, "echo \"$DOCKER_HOST\"\n")
	fake := stacktest.FakeDocker(t, map[string]stacktest.Reply{"context_inspect": {Stdout: "unix:///not/this\n"}})
	if code := h.run("tool", "tofu"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if got := strings.TrimSpace(h.stdout.String()); got != h.vars["DOCKER_HOST"] {
		t.Fatalf("DOCKER_HOST %q", got)
	}
	if len(fake.Calls(t)) != 0 {
		t.Fatal("docker was asked for the context")
	}
}

func TestToolRunTakesTheEndpointFromTheDockerContext(t *testing.T) {
	h, _ := toolRunHarness(t, noServices, "echo \"$DOCKER_HOST\"\n")
	delete(h.vars, "DOCKER_HOST")
	want := localSocket(t)
	stacktest.FakeDocker(t, map[string]stacktest.Reply{"context_inspect": {Stdout: want + "\n"}})
	if code := h.run("tool", "tofu"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if got := strings.TrimSpace(h.stdout.String()); got != want {
		t.Fatalf("DOCKER_HOST %q, want %q", got, want)
	}
}

func TestToolRunPrintsTheEndpointOnceWithVerbose(t *testing.T) {
	h, _ := toolRunHarness(t, noServices, "true\n")
	if code := h.run("-v", "tool", "tofu"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if n := strings.Count(h.stderr.String(), h.vars["DOCKER_HOST"]); n != 1 {
		t.Fatalf("the endpoint is printed %d times:\n%s", n, h.stderr.String())
	}
}

func TestToolRunRefusesARemoteOrMissingEndpointAndStartsNothing(t *testing.T) {
	for _, endpoint := range []string{"tcp://10.0.0.5:2375", "ssh://me@host", "unix:///no/such/docker.sock"} {
		t.Run(endpoint, func(t *testing.T) {
			h, _ := toolRunHarness(t, noServices, "touch \"$HOME/started\"\n")
			h.vars["DOCKER_HOST"] = endpoint
			if code := h.run("tool", "tofu"); code != 2 {
				t.Fatalf("exit %d", code)
			}
			got := h.stderr.String()
			if !strings.HasPrefix(got, "rq: ") || !strings.Contains(got, endpoint) || !strings.Contains(got, "rq tool supports a local engine only") {
				t.Fatalf("stderr %q", got)
			}
			if _, err := os.Stat(filepath.Join(h.env.Home, "started")); err == nil {
				t.Fatal("the tool was started")
			}
		})
	}
}

func TestToolRunExitsWithTheToolsOwnExitCode(t *testing.T) {
	for _, want := range []int{0, 2, 7} {
		h, _ := toolRunHarness(t, noServices, fmt.Sprintf("exit %d\n", want))
		if code := h.run("tool", "tofu", "--", "plan", "-detailed-exitcode"); code != want {
			t.Fatalf("exit %d, want %d: %s", code, want, h.stderr.String())
		}
	}
}

func TestToolRunPassesTheArgumentsAfterTheDoubleDashAndStdinStraightThrough(t *testing.T) {
	h, _ := toolRunHarness(t, noServices, "echo \"$@\"\ncat\necho oops >&2\n")
	h.env.Stdin = strings.NewReader("typed\n")
	if code := h.run("tool", "tofu", "--", "-chdir=x", "-v", "plan"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if got := h.stdout.String(); got != "-chdir=x -v plan\ntyped\n" {
		t.Fatalf("stdout %q", got)
	}
	if got := h.stderr.String(); got != "oops\n" {
		t.Fatalf("stderr %q", got)
	}
}

func TestToolRunRefusesAChangedBinaryAndDoesNotStartIt(t *testing.T) {
	h, _ := toolRunHarness(t, noServices, "touch \"$HOME/started\"\n")
	sum := sha256.Sum256([]byte("#!/bin/sh\ntouch \"$HOME/started\"\n"))
	path := filepath.Join(h.vars["RQ_CACHE_DIR"], "tools", hex.EncodeToString(sum[:]), "tofu")
	if err := os.WriteFile(path, []byte("#!/bin/sh\ntouch \"$HOME/started\"\n# changed\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code := h.run("tool", "tofu"); code != 2 {
		t.Fatalf("exit %d", code)
	}
	if got := h.stderr.String(); !strings.HasPrefix(got, "rq: ") || !strings.Contains(got, "run rq tool fetch") {
		t.Fatalf("stderr %q", got)
	}
	if _, err := os.Stat(filepath.Join(h.env.Home, "started")); err == nil {
		t.Fatal("the changed binary was started")
	}
}

func TestToolRunWithAColdCacheExitsThree(t *testing.T) {
	h, _ := toolRunHarness(t, noServices, "true\n")
	if err := os.RemoveAll(filepath.Join(h.vars["RQ_CACHE_DIR"], "tools")); err != nil {
		t.Fatal(err)
	}
	if code := h.run("tool", "tofu"); code != 3 {
		t.Fatalf("exit %d", code)
	}
	if got := h.stderr.String(); !strings.HasPrefix(got, "rq: ") || !strings.Contains(got, "run rq tool fetch while online") {
		t.Fatalf("stderr %q", got)
	}
}

func TestToolRunOfAnUnknownNameExitsOneAndListsThePins(t *testing.T) {
	h, _ := toolRunHarness(t, noServices, "true\n")
	if code := h.run("tool", "kind"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if got := h.stderr.String(); !strings.Contains(got, `"kind"`) || !strings.Contains(got, "It pins: tofu.") {
		t.Fatalf("stderr %q", got)
	}
}

func TestToolRunOutsideAQuestExitsOne(t *testing.T) {
	h, repo := toolRunHarness(t, noServices, "true\n")
	if err := os.WriteFile(filepath.Join(repo, ".rq", "state.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := h.run("tool", "tofu"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if got := h.stderr.String(); !strings.HasPrefix(got, "rq: ") || !strings.Contains(got, "Started Quests") {
		t.Fatalf("stderr %q", got)
	}
}

func TestToolRunHasNoJSONOutput(t *testing.T) {
	h, _ := toolRunHarness(t, noServices, "touch \"$HOME/started\"\n")
	if code := h.run("--json", "tool", "tofu"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if _, err := os.Stat(filepath.Join(h.env.Home, "started")); err == nil {
		t.Fatal("the tool was started")
	}
}

func TestToolRunStartsInTheCurrentFolderInsideTheQuestElseInTheStarter(t *testing.T) {
	h, repo := toolRunHarness(t, noServices, "pwd\n")
	quest := filepath.Join(repo, "quests", "fixture-hello-counter")
	starter := filepath.Join(quest, "challenge", "starter")
	sub := filepath.Join(quest, "work")
	for _, d := range []string{starter, sub} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for cwd, want := range map[string]string{sub: sub, repo: starter} {
		h.env.Cwd = cwd
		if code := h.run("tool", "tofu"); code != 0 {
			t.Fatalf("exit %d: %s", code, h.stderr.String())
		}
		real, _ := filepath.EvalSymlinks(want)
		if got := strings.TrimSpace(h.stdout.String()); got != real {
			t.Fatalf("from %s: folder %q, want %q", cwd, got, real)
		}
	}
}

func TestToolRunPassesCtrlCToTheToolAndExits130AfterItEnds(t *testing.T) {
	h, _ := toolRunHarness(t, noServices, "trap 'echo got-int; exit 0' INT\necho ready\nwhile :; do sleep 0.05; done\n")
	ctx, cancel := context.WithCancel(context.Background())
	out := &syncBuffer{}
	h.env.Stdout = out
	done := make(chan int, 1)
	go func() { done <- run(ctx, []string{"tool", "tofu"}, h.env) }()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(out.String(), "ready") {
		if time.Now().After(deadline) {
			t.Fatal("the tool never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case code := <-done:
		if code != 130 {
			t.Fatalf("exit %d", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("rq did not end")
	}
	if !strings.Contains(out.String(), "got-int") {
		t.Fatalf("the tool did not get the interrupt:\n%s", out.String())
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestToolRunOfAnEngineQuestHoldsTheLockAndASecondCallExitsOne(t *testing.T) {
	h, repo := toolRunHarness(t, engineQuest, "touch \"$HOME/started\"\nwhile [ ! -f \"$HOME/release\" ]; do sleep 0.05; done\n")
	done := make(chan int, 1)
	go func() { done <- h.run("tool", "tofu") }()
	started := filepath.Join(h.env.Home, "started")
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the tool never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	_, err := practice.Repo{Dir: repo}.Lock(999)
	if err == nil || !strings.Contains(err.Error(), "another rq command is running") {
		t.Fatalf("the lock was not held: %v", err)
	}
	if err := os.WriteFile(filepath.Join(h.env.Home, "release"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if code := <-done; code != 0 {
		t.Fatalf("exit %d", code)
	}
	if release, err := (practice.Repo{Dir: repo}).Lock(999); err != nil {
		t.Fatalf("the lock was not released: %v", err)
	} else {
		release()
	}
}

func TestToolRunOfAnEngineQuestRefusesWhileAnotherRQHoldsTheLock(t *testing.T) {
	h, repo := toolRunHarness(t, engineQuest, "touch \"$HOME/started\"\n")
	release, err := practice.Repo{Dir: repo}.Lock(999)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if code := h.run("tool", "tofu"); code != 1 || !strings.Contains(h.stderr.String(), "another rq command is running") {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if _, err := os.Stat(filepath.Join(h.env.Home, "started")); err == nil {
		t.Fatal("the tool was started")
	}
}

func TestToolRunOfAnotherQuestKindDoesNotTakeTheLock(t *testing.T) {
	h, repo := toolRunHarness(t, noServices, "true\n")
	release, err := practice.Repo{Dir: repo}.Lock(999)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if code := h.run("tool", "tofu"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
}
