package stack_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
)

func shellTool(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func runHost(t *testing.T, c stack.HostCmd) (stdout, stderr string, exit int) {
	t.Helper()
	var out, errOut bytes.Buffer
	c.Stdout, c.Stderr = &out, &errOut
	exit, err := stack.RunHost(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	return out.String(), errOut.String(), exit
}

func envNames(out string) []string {
	var names []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		name, _, _ := strings.Cut(line, "=")
		if name != "PWD" && name != "SHLVL" && name != "_" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func TestRunHostBuildsTheEnvironmentFromNothing(t *testing.T) {
	t.Setenv("TF_VAR_x", "1")
	t.Setenv("AWS_ACCESS_KEY_ID", "key")
	t.Setenv("DOCKER_CONTEXT", "other")
	tool := shellTool(t, "env\n")
	out, _, exit := runHost(t, stack.HostCmd{Path: tool, Dir: t.TempDir(), DockerHost: "unix:///tmp/d.sock", Home: "/home/p", Terminal: true})
	if exit != 0 {
		t.Fatalf("exit %d", exit)
	}
	if got := strings.Join(envNames(out), " "); got != "DOCKER_HOST HOME PATH" {
		t.Fatalf("variables %q\n%s", got, out)
	}
	for _, want := range []string{"DOCKER_HOST=unix:///tmp/d.sock", "HOME=/home/p", "PATH=" + filepath.Dir(tool) + ":/usr/bin:/bin"} {
		if !strings.Contains(out, want+"\n") {
			t.Fatalf("missing %q in\n%s", want, out)
		}
	}
}

func TestRunHostSetsTheAutomationVariablesOnlyWithoutATerminal(t *testing.T) {
	tool := shellTool(t, "env\n")
	out, _, _ := runHost(t, stack.HostCmd{Path: tool, Dir: t.TempDir(), DockerHost: "unix:///d", Home: "/h", Terminal: false})
	for _, want := range []string{"TF_IN_AUTOMATION=1\n", "TF_INPUT=0\n"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in\n%s", want, out)
		}
	}
	out, _, _ = runHost(t, stack.HostCmd{Path: tool, Dir: t.TempDir(), DockerHost: "unix:///d", Home: "/h", Terminal: true})
	if strings.Contains(out, "TF_") {
		t.Fatalf("a terminal run got TF_ variables:\n%s", out)
	}
}

func TestRunHostReturnsTheToolsOwnExitCodeAndPassesArgsFolderAndStreams(t *testing.T) {
	dir := t.TempDir()
	tool := shellTool(t, "pwd; echo \"$1|$2\"; echo oops >&2; cat; exit 2\n")
	var out, errOut bytes.Buffer
	exit, err := stack.RunHost(context.Background(), stack.HostCmd{
		Path: tool, Args: []string{"plan", "-detailed-exitcode"}, Dir: dir,
		DockerHost: "unix:///d", Home: "/h", Terminal: true,
		Stdin: strings.NewReader("typed\n"), Stdout: &out, Stderr: &errOut,
	})
	if err != nil || exit != 2 {
		t.Fatalf("exit %d, err %v", exit, err)
	}
	real, _ := filepath.EvalSymlinks(dir)
	if want := real + "\nplan|-detailed-exitcode\ntyped\n"; out.String() != want {
		t.Fatalf("stdout %q, want %q", out.String(), want)
	}
	if errOut.String() != "oops\n" {
		t.Fatalf("stderr %q", errOut.String())
	}
}

func TestRunHostPassesAnInterruptToTheToolAndWaitsForIt(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "got-int")
	tool := shellTool(t, "trap 'echo int > "+marker+"; exit 0' INT\necho ready\nwhile :; do sleep 0.05; done\n")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := stack.RunHost(ctx, stack.HostCmd{Path: tool, Dir: t.TempDir(), DockerHost: "unix:///d", Home: "/h", Stdout: w, Stderr: w})
		done <- err
	}()
	buf := make([]byte, 6)
	if _, err := r.Read(buf); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("RunHost did not return")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the tool did not get the interrupt: %v", err)
	}
}

func socketStandIn(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "docker.sock")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return "unix://" + path
}

func getenv(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestEndpointPrefersDockerHostFromRQsOwnEnvironment(t *testing.T) {
	want := socketStandIn(t)
	fake := stacktest.FakeDocker(t, map[string]stacktest.Reply{"context_inspect": {Stdout: "unix:///not/this\n"}})
	got, err := stack.Endpoint(context.Background(), getenv(map[string]string{"DOCKER_HOST": want}))
	if err != nil || got != want {
		t.Fatalf("got %q, err %v", got, err)
	}
	if n := len(fake.Calls(t)); n != 0 {
		t.Fatalf("docker was called %d times", n)
	}
}

func TestEndpointComesFromTheActiveDockerContext(t *testing.T) {
	want := socketStandIn(t)
	fake := stacktest.FakeDocker(t, map[string]stacktest.Reply{"context_inspect": {Stdout: want + "\n"}})
	got, err := stack.Endpoint(context.Background(), getenv(nil))
	if err != nil || got != want {
		t.Fatalf("got %q, err %v", got, err)
	}
	calls := fake.Calls(t)
	if len(calls) != 1 || strings.Join(calls[0].Args, " ") != "context inspect --format {{.Endpoints.docker.Host}}" {
		t.Fatalf("calls %+v", calls)
	}
}

func TestEndpointRefusesAnythingButAnExistingLocalSocket(t *testing.T) {
	for name, endpoint := range map[string]string{
		"tcp":            "tcp://10.0.0.5:2375",
		"ssh":            "ssh://me@host",
		"missing socket": "unix:///no/such/docker.sock",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := stack.Endpoint(context.Background(), getenv(map[string]string{"DOCKER_HOST": endpoint}))
			if err == nil || !strings.Contains(err.Error(), endpoint) || !strings.Contains(err.Error(), "rq tool supports a local engine only") {
				t.Fatalf("err %v", err)
			}
		})
	}
}
