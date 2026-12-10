package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
)

func boxQuest(t *testing.T) (*harness, string, *stacktest.Fake) {
	t.Helper()
	h, repo, eng := labQuest(t)
	eng.Containers = []stack.Container{{Service: "box", Name: "quest-box", State: "running"}}
	eng.ExecFunc = nil
	h.env.StdinTTY = true
	return h, repo, eng
}

func execCalls(f *stacktest.Fake) []stacktest.Call {
	var out []stacktest.Call
	for _, c := range f.Calls() {
		if c.Method == "Exec" {
			out = append(out, c)
		}
	}
	return out
}

func TestBoxOpensALoginShellAsPlayerInWorkWithATerminal(t *testing.T) {
	h, _, eng := boxQuest(t)

	if code := h.run("box"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	calls := execCalls(eng)
	if len(calls) != 1 {
		t.Fatalf("exec calls %+v", calls)
	}
	o := calls[0].Exec
	if calls[0].Container != "quest-box" || o.User != "player" || o.Workdir != "/work" || !slices.Equal(o.Cmd, []string{"bash", "-l"}) {
		t.Errorf("exec %s %+v", calls[0].Container, o)
	}
	if !o.TTY || o.Stdin != h.env.Stdin || o.Stdout != h.env.Stdout || o.Stderr != h.env.Stderr {
		t.Errorf("the terminal is not handed over: %+v", o)
	}
}

func TestBoxAsRootRunsTheShellAsRoot(t *testing.T) {
	h, _, eng := boxQuest(t)

	if code := h.run("box", "--as", "root"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if calls := execCalls(eng); len(calls) != 1 || calls[0].Exec.User != "root" {
		t.Errorf("exec calls %+v", calls)
	}
}

func TestBoxAsAnyOtherUserIsRefused(t *testing.T) {
	for _, user := range []string{"tester", "", "Root"} {
		h, _, eng := boxQuest(t)

		if code := h.run("box", "--as", user); code != 1 {
			t.Fatalf("--as %q: exit %d: %s%s", user, code, h.stdout.String(), h.stderr.String())
		}

		if got := h.stderr.String(); !strings.Contains(got, "only player and root are allowed") {
			t.Errorf("--as %q: stderr %q", user, got)
		}
		if calls := execCalls(eng); len(calls) != 0 {
			t.Errorf("--as %q: exec calls %+v", user, calls)
		}
	}
}

func TestBoxInAServicesQuestSaysThereIsNoBox(t *testing.T) {
	h, _, eng := startedQuest(t, withDB)

	if code := h.run("box"); code != 1 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if got := h.stderr.String(); got != "rq: This Quest has no box.\n" {
		t.Errorf("stderr %q", got)
	}
	if len(eng.Calls()) != 0 {
		t.Errorf("calls %+v", eng.Calls())
	}
}

func TestBoxThatIsNotRunningPointsToSandboxUp(t *testing.T) {
	for name, containers := range map[string][]stack.Container{
		"never started": nil,
		"stopped":       {{Service: "box", Name: "quest-box", State: "exited"}},
		"only a peer":   {{Service: "datasrv", Name: "quest-datasrv", State: "running"}},
	} {
		t.Run(name, func(t *testing.T) {
			h, _, eng := boxQuest(t)
			eng.Containers = containers

			if code := h.run("box"); code != 1 {
				t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
			}

			if got := h.stderr.String(); got != "rq: The box is not running. Run rq sandbox up.\n" {
				t.Errorf("stderr %q", got)
			}
			if calls := execCalls(eng); len(calls) != 0 {
				t.Errorf("exec calls %+v", calls)
			}
		})
	}
}

func TestBoxWithDockerNotReachableExitsTwoWithTheEnginesMessage(t *testing.T) {
	h, _, eng := boxQuest(t)
	eng.VersionErr = &stack.Problem{Kind: stack.EngineUnreachable, Detail: "Cannot connect to the Docker daemon"}
	eng.PsErr = errors.New("compose ps failed")

	if code := h.run("box"); code != 2 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if got := h.stderr.String(); got != "rq: engine not reachable: Cannot connect to the Docker daemon\n" {
		t.Errorf("stderr %q", got)
	}
}

func TestBoxWithoutATerminalOnStdinPassesStdinButAsksForNoTTY(t *testing.T) {
	h, _, eng := boxQuest(t)
	h.env.StdinTTY = false

	if code := h.run("box"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if calls := execCalls(eng); len(calls) != 1 || calls[0].Exec.TTY || calls[0].Exec.Stdin != h.env.Stdin {
		t.Errorf("exec calls %+v", calls)
	}
}

func TestBoxRunsDockerExecAndExitsWithTheShellsExitCode(t *testing.T) {
	h, _, _ := boxQuest(t)
	h.env.Engine = nil
	fake := stacktest.FakeDocker(t, map[string]stacktest.Reply{
		"info":            {Stdout: "27.0.1\n"},
		"compose_version": {Stdout: "2.29.0\n"},
		"compose_ps":      {Stdout: `{"Service":"box","Name":"quest-box","State":"running"}` + "\n"},
		"exec":            {Exit: 3},
	})

	if code := h.run("box"); code != 3 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if h.stdout.Len() != 0 || h.stderr.Len() != 0 {
		t.Errorf("rq adds its own output: %q %q", h.stdout.String(), h.stderr.String())
	}
	calls := fake.Calls(t)
	want := []string{"exec", "-u", "player", "-w", "/work", "-i", "-t", "quest-box", "bash", "-l"}
	if got := calls[len(calls)-1].Args; !slices.Equal(got, want) {
		t.Errorf("docker %q, want %q", got, want)
	}
}

func TestBoxIsRefusedWhileAnotherCommandHoldsTheLock(t *testing.T) {
	h, repo, eng := boxQuest(t)
	release, err := practice.Repo{Dir: repo}.Lock(777)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	if code := h.run("box"); code != 1 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if got := h.stderr.String(); !strings.Contains(got, "another rq command is running (pid 777)") {
		t.Errorf("stderr %q", got)
	}
	if len(eng.Calls()) != 0 {
		t.Errorf("calls %+v", eng.Calls())
	}
}

func buildRQ(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "rq")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v: %s", err, out)
	}
	return bin
}

func TestASecondRqCommandCanTakeTheLockWhileAShellIsOpen(t *testing.T) {
	_, repo, _ := boxQuest(t)
	bin := buildRQ(t)
	fake := stacktest.FakeDocker(t, map[string]stacktest.Reply{
		"info":            {Stdout: "27.0.1\n"},
		"compose_version": {Stdout: "2.29.0\n"},
		"compose_ps":      {Stdout: `{"Service":"box","Name":"quest-box","State":"running"}` + "\n"},
		"exec":            {Exit: 3},
	})
	rq := func(args ...string) *exec.Cmd {
		cmd := exec.Command(bin, args...)
		cmd.Dir = repo
		return cmd
	}
	shell := rq("box")
	keyboard, err := shell.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := shell.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = keyboard.Close(); _ = shell.Process.Kill() })
	for deadline := time.Now().Add(20 * time.Second); !slices.ContainsFunc(fake.Calls(t), isExec); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the shell never started")
		}
	}

	if out, err := rq("sandbox", "down").CombinedOutput(); err != nil {
		t.Errorf("second command: %v: %s", err, out)
	}

	if err := keyboard.Close(); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := shell.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Errorf("the shell was not open until its stdin closed, or lost its exit code: %v", err)
	}
}

func isExec(c stacktest.DockerCall) bool { return len(c.Args) > 0 && c.Args[0] == "exec" }

func TestBoxWithStdinFromDevNullAsksForNoTTY(t *testing.T) {
	_, repo, _ := boxQuest(t)
	bin := buildRQ(t)
	fake := stacktest.FakeDocker(t, map[string]stacktest.Reply{
		"info":            {Stdout: "27.0.1\n"},
		"compose_version": {Stdout: "2.29.0\n"},
		"compose_ps":      {Stdout: `{"Service":"box","Name":"quest-box","State":"running"}` + "\n"},
	})
	cmd := exec.Command(bin, "box")
	cmd.Dir = repo

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	calls := fake.Calls(t)
	if got := calls[len(calls)-1]; !isExec(got) || !slices.Contains(got.Args, "-i") || slices.Contains(got.Args, "-t") {
		t.Errorf("docker %q", got.Args)
	}
}

func TestBoxHandsTheRealStreamsToDockerWhenThereIsATerminal(t *testing.T) {
	h, _, _ := boxQuest(t)
	h.env.Engine = nil
	stacktest.FakeDocker(t, map[string]stacktest.Reply{
		"info":            {Stdout: "27.0.1\n"},
		"compose_version": {Stdout: "2.29.0\n"},
		"compose_ps":      {Stdout: `{"Service":"box","Name":"quest-box","State":"running"}` + "\n"},
	})
	rest, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := "#!/bin/sh\n[ \"$1\" = exec ] || exec " + rest + " \"$@\"\n[ -f /dev/stdin ] && [ -f /dev/stdout ] && [ -f /dev/stderr ]\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	file := func() *os.File {
		f, err := os.CreateTemp(dir, "stream")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	h.env.Stdin, h.env.Stdout, h.env.Stderr = file(), file(), file()

	if code := run(context.Background(), []string{"box"}, h.env); code != 0 {
		t.Errorf("exit %d: docker got a pipe in place of one of rq's own streams", code)
	}
}

func TestBoxTakesNoCommandToRun(t *testing.T) {
	h, _, eng := boxQuest(t)

	if code := h.run("box", "--", "ls"); code != 1 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if got := h.stderr.String(); !strings.Contains(got, "usage: rq box") || len(execCalls(eng)) != 0 {
		t.Errorf("stderr %q, calls %+v", got, eng.Calls())
	}
}
