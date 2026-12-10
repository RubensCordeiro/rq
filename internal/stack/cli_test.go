package stack_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
)

func project(t *testing.T) stack.Project {
	t.Helper()
	dir := t.TempDir()
	return stack.Project{
		Name:     "rq-demo",
		Files:    []string{filepath.Join(dir, "compose.yml"), filepath.Join(dir, "override.yml")},
		Profiles: []string{"app", "test"},
	}
}

func TestUpPassesProjectFilesAndProfilesWithoutTheCurrentFolder(t *testing.T) {
	fake := stacktest.FakeDocker(t, nil)
	p := project(t)
	elsewhere := t.TempDir()
	t.Chdir(elsewhere)

	err := stack.NewCLI(os.Environ(), nil).Up(context.Background(), p, stack.UpOpts{Services: []string{"app"}, WaitTimeout: 90 * time.Second})
	if err != nil {
		t.Fatal(err)
	}

	calls := fake.Calls(t)
	if len(calls) != 1 {
		t.Fatalf("want 1 docker call, got %d", len(calls))
	}
	want := []string{
		"compose", "-p", "rq-demo",
		"-f", p.Files[0], "-f", p.Files[1],
		"--profile", "app", "--profile", "test",
		"--progress", "plain",
		"up", "-d", "--wait", "--wait-timeout", "90", "app",
	}
	if !reflect.DeepEqual(calls[0].Args, want) {
		t.Fatalf("args\n got %q\nwant %q", calls[0].Args, want)
	}
	if evalDir(t, calls[0].Dir) != evalDir(t, filepath.Dir(p.Files[0])) {
		t.Fatalf("ran in %q, not next to the compose file %q", calls[0].Dir, filepath.Dir(p.Files[0]))
	}
}

func TestRelativeComposeFilesAreRefused(t *testing.T) {
	stacktest.FakeDocker(t, nil)
	p := stack.Project{Name: "rq-demo", Files: []string{"compose.yml"}}
	err := stack.NewCLI(os.Environ(), nil).Up(context.Background(), p, stack.UpOpts{})
	if err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("want an error about absolute paths, got %v", err)
	}
}

func TestComposeVariablesFromTheParentAreNotPassedToTheChild(t *testing.T) {
	fake := stacktest.FakeDocker(t, nil)
	environ := append(os.Environ(),
		"COMPOSE_FILE=/evil.yml", "COMPOSE_PROJECT_NAME=evil", "COMPOSE_PROFILES=evil",
		"DOCKER_HOST=unix:///tmp/engine.sock", "DOCKER_CONTEXT=orbstack",
	)

	if err := stack.NewCLI(environ, nil).Up(context.Background(), project(t), stack.UpOpts{}); err != nil {
		t.Fatal(err)
	}

	env := fake.Calls(t)[0].Env
	for _, name := range []string{"COMPOSE_FILE", "COMPOSE_PROJECT_NAME", "COMPOSE_PROFILES"} {
		if v, ok := env[name]; ok {
			t.Errorf("%s reached the child as %q", name, v)
		}
	}
	if env["DOCKER_HOST"] != "unix:///tmp/engine.sock" || env["DOCKER_CONTEXT"] != "orbstack" {
		t.Errorf("DOCKER_HOST and DOCKER_CONTEXT must pass through, got %v", env)
	}
}

func TestFailingUpShowsTheLastTwentyLinesAndTheLogsCommand(t *testing.T) {
	var lines []string
	for i := 1; i <= 30; i++ {
		lines = append(lines, fmt.Sprintf("line %02d", i))
	}
	stacktest.FakeDocker(t, map[string]stacktest.Reply{
		"compose_up": {Stderr: strings.Join(lines, "\n") + "\n", Exit: 1},
	})

	err := stack.NewCLI(os.Environ(), nil).Up(context.Background(), project(t), stack.UpOpts{Services: []string{"app"}})

	if err == nil {
		t.Fatal("want an error")
	}
	msg := err.Error()
	for _, want := range []string{"line 11", "line 30", "docker compose -p rq-demo logs app"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error lacks %q:\n%s", want, msg)
		}
	}
	var ce *stack.CommandError
	if !errors.As(err, &ce) {
		t.Fatalf("want a CommandError, got %T", err)
	}
	if got := strings.Split(ce.Tail, "\n"); len(got) != 20 || got[0] != "line 11" {
		t.Errorf("tail has %d lines, first %q", len(got), got[0])
	}
}

func TestUpFailureFromARealRunKeepsItsOutput(t *testing.T) {
	stacktest.FakeDocker(t, map[string]stacktest.Reply{
		"compose_up": {Stderr: stacktest.Canned(t, "up-failure-5.5.0.txt"), Exit: 1},
	})
	err := stack.NewCLI(os.Environ(), nil).Up(context.Background(), project(t), stack.UpOpts{Services: []string{"test"}})
	var ce *stack.CommandError
	if !errors.As(err, &ce) || !strings.Contains(ce.Tail, "exited (1)") {
		t.Fatalf("want a CommandError with the compose output, got %v", err)
	}
}

func TestRunReturnsTheContainerExitCodeAsAnExitNotAnError(t *testing.T) {
	fake := stacktest.FakeDocker(t, map[string]stacktest.Reply{
		"compose_run": {Stdout: "from the tester\n", Stderr: "tester log\n", Exit: 1},
	})
	var out, errOut bytes.Buffer

	exit, err := stack.NewCLI(os.Environ(), nil).Run(context.Background(), project(t), stack.RunOpts{
		Service: "test",
		Args:    []string{"run"},
		Env:     map[string]string{"RQ_STAGES": "S1", "RQ_NONCE": "abc"},
		Mounts:  []string{"/host/out:/out"},
		Stdout:  &out,
		Stderr:  &errOut,
	})

	if err != nil || exit != 1 {
		t.Fatalf("want exit 1 and no error, got %d, %v", exit, err)
	}
	if out.String() != "from the tester\n" || errOut.String() != "tester log\n" {
		t.Errorf("output not passed through: %q %q", out.String(), errOut.String())
	}
	args := fake.Calls(t)[0].Args
	want := []string{"run", "--rm", "--no-deps", "-T", "-e", "RQ_NONCE=abc", "-e", "RQ_STAGES=S1", "-v", "/host/out:/out", "test", "run"}
	if got := args[len(args)-len(want):]; !reflect.DeepEqual(got, want) {
		t.Fatalf("run args\n got %q\nwant %q", got, want)
	}
}

func TestRunReportsADockerThatCannotStartAsAnError(t *testing.T) {
	stacktest.NoDocker(t)
	_, err := stack.NewCLI(os.Environ(), nil).Run(context.Background(), project(t), stack.RunOpts{Service: "test"})
	if err == nil {
		t.Fatal("want an error")
	}
}

func TestPsParsesLinePerObjectAndArrayOutput(t *testing.T) {
	for _, tc := range []struct {
		file string
		want int
	}{
		{"ps-lines-5.5.0.json", 1},
		{"ps-array-synthetic.json", 2},
	} {
		t.Run(tc.file, func(t *testing.T) {
			fake := stacktest.FakeDocker(t, map[string]stacktest.Reply{
				"compose_ps": {Stdout: stacktest.Canned(t, tc.file)},
			})
			got, err := stack.NewCLI(os.Environ(), nil).Ps(context.Background(), project(t))
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != tc.want {
				t.Fatalf("want %d containers, got %d", tc.want, len(got))
			}
			first := got[0]
			if first.Name != "rq-scratch-test-1" || first.Service != "test" || first.State != "exited" || first.ExitCode != 1 {
				t.Errorf("wrong container: %+v", first)
			}
			args := fake.Calls(t)[0].Args
			if !reflect.DeepEqual(args[len(args)-4:], []string{"ps", "-a", "--format", "json"}) {
				t.Errorf("ps args: %q", args)
			}
		})
	}
}

func TestPsIgnoresWarningsOnStderr(t *testing.T) {
	stacktest.FakeDocker(t, map[string]stacktest.Reply{
		"compose_ps": {Stdout: stacktest.Canned(t, "ps-lines-5.5.0.json"), Stderr: "WARN[0000] a warning, not json\n"},
	})
	got, err := stack.NewCLI(os.Environ(), nil).Ps(context.Background(), project(t))
	if err != nil || len(got) != 1 {
		t.Fatalf("want 1 container, got %v, %v", got, err)
	}
}

func TestPsWithNoContainersIsEmpty(t *testing.T) {
	stacktest.FakeDocker(t, nil)
	got, err := stack.NewCLI(os.Environ(), nil).Ps(context.Background(), project(t))
	if err != nil || len(got) != 0 {
		t.Fatalf("want nothing, got %v, %v", got, err)
	}
}

func TestVersionTellsEachProblemApart(t *testing.T) {
	good := map[string]stacktest.Reply{
		"info":            {Stdout: "29.8.2\n"},
		"compose_version": {Stdout: stacktest.Canned(t, "compose-version-5.5.0.txt")},
	}
	tests := []struct {
		name    string
		setup   func(t *testing.T)
		want    stack.ProblemKind
		wantErr bool
	}{
		{"docker missing", func(t *testing.T) { stacktest.NoDocker(t) }, stack.DockerMissing, true},
		{"engine unreachable", func(t *testing.T) {
			stacktest.FakeDocker(t, map[string]stacktest.Reply{"info": {Stderr: "ERROR: Cannot connect to the Docker daemon\n", Exit: 1}})
		}, stack.EngineUnreachable, true},
		{"engine unreachable but docker info exits 0", func(t *testing.T) {
			stacktest.FakeDocker(t, map[string]stacktest.Reply{"info": {Stdout: "\n", Stderr: "Cannot connect to the Docker daemon at unix:///nonexistent. Is the docker daemon running?\n"}})
		}, stack.EngineUnreachable, true},
		{"compose missing", func(t *testing.T) {
			stacktest.FakeDocker(t, map[string]stacktest.Reply{
				"info":            good["info"],
				"compose_version": {Stderr: "docker: unknown command: docker compose\n", Exit: 1},
			})
		}, stack.ComposeMissing, true},
		{"compose too old", func(t *testing.T) {
			stacktest.FakeDocker(t, map[string]stacktest.Reply{
				"info":            good["info"],
				"compose_version": {Stdout: "1.29.2\n"},
			})
		}, stack.ComposeTooOld, true},
		{"compose 5 is fine", func(t *testing.T) { stacktest.FakeDocker(t, good) }, "", false},
		{"v prefix and suffix are fine", func(t *testing.T) {
			stacktest.FakeDocker(t, map[string]stacktest.Reply{
				"info":            good["info"],
				"compose_version": {Stdout: "v2.38.2-desktop.1\n"},
			})
		}, "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.setup(t)
			info, err := stack.NewCLI(os.Environ(), nil).Version(context.Background())
			if !tc.wantErr {
				if err != nil {
					t.Fatal(err)
				}
				if info.Docker != "29.8.2" || info.Compose == "" {
					t.Errorf("info: %+v", info)
				}
				return
			}
			kind, ok := stack.ProblemKindOf(err)
			if !ok || kind != tc.want {
				t.Fatalf("want problem %q, got %v", tc.want, err)
			}
		})
	}
}

func TestVerbosePrintsEachCommandLineBeforeItRuns(t *testing.T) {
	stacktest.FakeDocker(t, map[string]stacktest.Reply{"info": {Stdout: "29.8.2\n"}})
	var verbose bytes.Buffer
	p := project(t)

	_ = stack.NewCLI(os.Environ(), &verbose).Up(context.Background(), p, stack.UpOpts{Services: []string{"app"}})
	_, _ = stack.NewCLI(os.Environ(), &verbose).Version(context.Background())

	got := strings.Split(strings.TrimSpace(verbose.String()), "\n")
	wantFirst := fmt.Sprintf("docker compose -p rq-demo -f %s -f %s --profile app --profile test --progress plain up -d --wait --wait-timeout 120 app", p.Files[0], p.Files[1])
	if len(got) != 3 || got[0] != wantFirst {
		t.Fatalf("verbose output:\n%s\nwant first line:\n%s", verbose.String(), wantFirst)
	}
	if got[1] != "docker info --format '{{.ServerVersion}}'" || got[2] != "docker compose version --short" {
		t.Errorf("version lines: %q", got[1:])
	}
}

func TestDownAndVolumes(t *testing.T) {
	fake := stacktest.FakeDocker(t, nil)
	if err := stack.NewCLI(os.Environ(), nil).Down(context.Background(), project(t), true); err != nil {
		t.Fatal(err)
	}
	args := fake.Calls(t)[0].Args
	if !reflect.DeepEqual(args[len(args)-3:], []string{"down", "-v", "--remove-orphans"}) {
		t.Errorf("down args: %q", args)
	}
	if !contains(args, "--profile") {
		t.Errorf("down must name the profiles so profile services are removed: %q", args)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func evalDir(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestPsReadsPublishedPorts(t *testing.T) {
	line := `{"ID":"a1","Name":"rq-x-app-1","Service":"app","State":"running","Health":"healthy","ExitCode":0,"Publishers":[{"URL":"127.0.0.1","TargetPort":8000,"PublishedPort":8001,"Protocol":"tcp"}]}`
	stacktest.FakeDocker(t, map[string]stacktest.Reply{"compose_ps": {Stdout: line + "\n"}})
	got, err := stack.NewCLI(os.Environ(), nil).Ps(context.Background(), project(t))
	if err != nil {
		t.Fatal(err)
	}
	want := []stack.Publisher{{URL: "127.0.0.1", TargetPort: 8000, PublishedPort: 8001, Protocol: "tcp"}}
	if len(got) != 1 || !reflect.DeepEqual(got[0].Publishers, want) {
		t.Fatalf("publishers: %+v", got)
	}
}

func TestStopNamesTheServicesToStop(t *testing.T) {
	fake := stacktest.FakeDocker(t, map[string]stacktest.Reply{})
	if err := stack.NewCLI(os.Environ(), nil).Stop(context.Background(), project(t), "app"); err != nil {
		t.Fatal(err)
	}
	args := fake.Calls(t)[0].Args
	want := []string{"stop", "app"}
	if got := args[len(args)-len(want):]; !reflect.DeepEqual(got, want) {
		t.Fatalf("stop args %q, want %q", got, want)
	}
}

func TestStopFailureKeepsTheComposeOutput(t *testing.T) {
	stacktest.FakeDocker(t, map[string]stacktest.Reply{"compose_stop": {Stderr: "no such service\n", Exit: 1}})
	err := stack.NewCLI(os.Environ(), nil).Stop(context.Background(), project(t), "app")
	var ce *stack.CommandError
	if !errors.As(err, &ce) || ce.Op != "stop" || !strings.Contains(ce.Tail, "no such service") {
		t.Fatalf("want a stop CommandError, got %v", err)
	}
}

func TestRunPassesUserToComposeOnlyWhenSet(t *testing.T) {
	for _, tc := range []struct {
		user string
		want []string
	}{
		{"1000:1001", []string{"--no-deps", "-T", "--user", "1000:1001", "test"}},
		{"", []string{"--no-deps", "-T", "test"}},
	} {
		fake := stacktest.FakeDocker(t, map[string]stacktest.Reply{"compose_run": {}})
		if _, err := stack.NewCLI(os.Environ(), nil).Run(context.Background(), project(t), stack.RunOpts{Service: "test", User: tc.user}); err != nil {
			t.Fatal(err)
		}
		args := fake.Calls(t)[0].Args
		if got := args[len(args)-len(tc.want):]; !reflect.DeepEqual(got, tc.want) {
			t.Errorf("user %q: run args\n got %q\nwant %q", tc.user, got, tc.want)
		}
	}
}
