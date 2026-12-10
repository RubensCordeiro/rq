package stack_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
)

func tail(args []string, n int) []string {
	return args[max(0, len(args)-n):]
}

func TestUpWithForceRecreatePassesTheFlagAndTheServiceNames(t *testing.T) {
	fake := stacktest.FakeDocker(t, nil)

	err := stack.NewCLI(os.Environ(), nil).Up(context.Background(), project(t), stack.UpOpts{ForceRecreate: true, Services: []string{"box", "peer"}})
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"up", "-d", "--wait", "--wait-timeout", "120", "--force-recreate", "box", "peer"}
	if got := tail(fake.Calls(t)[0].Args, len(want)); !reflect.DeepEqual(got, want) {
		t.Fatalf("up args\n got %q\nwant %q", got, want)
	}
}

func TestStopWithNoNamesStopsTheProjectAndRemovesNothing(t *testing.T) {
	fake := stacktest.FakeDocker(t, nil)
	p := project(t)

	if err := stack.NewCLI(os.Environ(), nil).Stop(context.Background(), p); err != nil {
		t.Fatal(err)
	}

	calls := fake.Calls(t)
	want := []string{
		"compose", "-p", "rq-demo",
		"-f", p.Files[0], "-f", p.Files[1],
		"--profile", "app", "--profile", "test",
		"--progress", "plain",
		"stop",
	}
	if len(calls) != 1 || !reflect.DeepEqual(calls[0].Args, want) {
		t.Fatalf("calls %+v, want one: %q", calls, want)
	}
}

func TestExecReturnsExitCodeSevenAsAnExitAndNotAnError(t *testing.T) {
	fake := stacktest.FakeDocker(t, map[string]stacktest.Reply{"exec": {Stdout: "out\n", Stderr: "err\n", Exit: 7}})
	var out, errOut bytes.Buffer

	exit, err := stack.NewCLI(os.Environ(), nil).Exec(context.Background(), "quest-box", stack.ExecOpts{
		Cmd: []string{"sh", "-c", "exit 7"}, Stdout: &out, Stderr: &errOut,
	})

	if err != nil || exit != 7 {
		t.Fatalf("want exit 7 and no error, got %d, %v", exit, err)
	}
	if out.String() != "out\n" || errOut.String() != "err\n" {
		t.Errorf("output not passed through: %q %q", out.String(), errOut.String())
	}
	want := []string{"exec", "quest-box", "sh", "-c", "exit 7"}
	if got := fake.Calls(t)[0].Args; !reflect.DeepEqual(got, want) {
		t.Errorf("exec args\n got %q\nwant %q", got, want)
	}
}

func TestExecTellsADockerFailureFromAFailingCommand(t *testing.T) {
	for _, tc := range []struct {
		name, stderr string
		wantErr      bool
	}{
		{"missing container", "Error response from daemon: No such container: quest-box\n", true},
		{"no engine on the socket", "failed to connect to the docker API at unix:///nonexistent; check if the path is correct and if the daemon is running\n", true},
		{"no engine on the port", "Cannot connect to the Docker daemon at tcp://127.0.0.1:1. Is the docker daemon running?\n", true},
		{"command exits 1", "grep: nothing found\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stacktest.FakeDocker(t, map[string]stacktest.Reply{"exec": {Stderr: tc.stderr, Exit: 1}})

			exit, err := stack.NewCLI(os.Environ(), nil).Exec(context.Background(), "quest-box", stack.ExecOpts{Cmd: []string{"true"}})

			if !tc.wantErr {
				if err != nil || exit != 1 {
					t.Fatalf("want exit 1 and no error, got %d, %v", exit, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), strings.TrimSpace(tc.stderr)) {
				t.Fatalf("want an error with docker's message, got %v", err)
			}
		})
	}
}

func TestExecPassesTTYUserFolderAndInputOnlyWhenAsked(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts stack.ExecOpts
		want []string
	}{
		{"nothing asked", stack.ExecOpts{Cmd: []string{"id"}}, []string{"exec", "quest-box", "id"}},
		{"tty", stack.ExecOpts{TTY: true, Cmd: []string{"id"}}, []string{"exec", "-t", "quest-box", "id"}},
		{
			"everything",
			stack.ExecOpts{User: "player", Workdir: "/home/player", Stdin: strings.NewReader("hi"), TTY: true, Cmd: []string{"id"}},
			[]string{"exec", "-u", "player", "-w", "/home/player", "-i", "-t", "quest-box", "id"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := stacktest.FakeDocker(t, nil)

			if _, err := stack.NewCLI(os.Environ(), nil).Exec(context.Background(), "quest-box", tc.opts); err != nil {
				t.Fatal(err)
			}

			if got := fake.Calls(t)[0].Args; !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("exec args\n got %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestExecFeedsTheInputToTheCommand(t *testing.T) {
	fake := stacktest.FakeDocker(t, nil)

	_, err := stack.NewCLI(os.Environ(), nil).Exec(context.Background(), "quest-box", stack.ExecOpts{Stdin: strings.NewReader("line one\nline two\n"), Cmd: []string{"cat"}})
	if err != nil {
		t.Fatal(err)
	}

	if got := fake.Calls(t)[0].Stdin; got != "line one\nline two\n" {
		t.Fatalf("docker read %q", got)
	}
}

func TestNetworkConnectsAndDisconnectsAContainer(t *testing.T) {
	fake := stacktest.FakeDocker(t, nil)
	engine := stack.NewCLI(os.Environ(), nil)

	for _, op := range []stack.NetOp{stack.NetConnect, stack.NetDisconnect} {
		if err := engine.Network(context.Background(), op, "rq-demo_egress", "quest-box"); err != nil {
			t.Fatal(err)
		}
	}

	var got [][]string
	for _, c := range fake.Calls(t) {
		got = append(got, c.Args)
	}
	want := [][]string{
		{"network", "connect", "rq-demo_egress", "quest-box"},
		{"network", "disconnect", "rq-demo_egress", "quest-box"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("calls\n got %q\nwant %q", got, want)
	}
}

func TestNetworkWithAMissingNetworkOrContainerIsAnError(t *testing.T) {
	for _, op := range []stack.NetOp{stack.NetConnect, stack.NetDisconnect} {
		for _, message := range []string{
			"Error response from daemon: No such container: quest-box",
			"Error response from daemon: network rq-demo_egress not found",
		} {
			stacktest.FakeDocker(t, map[string]stacktest.Reply{"network_" + string(op): {Stderr: message + "\n", Exit: 1}})

			err := stack.NewCLI(os.Environ(), nil).Network(context.Background(), op, "rq-demo_egress", "quest-box")

			if err == nil || !strings.Contains(err.Error(), message) {
				t.Errorf("%s: want an error with %q, got %v", op, message, err)
			}
		}
	}
}

func TestDisconnectOfADetachedContainerIsNotAnError(t *testing.T) {
	stacktest.FakeDocker(t, map[string]stacktest.Reply{
		"network_disconnect": {Stderr: stacktest.Canned(t, "disconnect-detached-29.8.2.txt"), Exit: 1},
	})

	err := stack.NewCLI(os.Environ(), nil).Network(context.Background(), stack.NetDisconnect, "rq-demo_egress", "quest-box")

	if err != nil {
		t.Fatal(err)
	}
}

func TestInspectReadsTheImageIDAndTheOOMFlag(t *testing.T) {
	killed := `{"image":"sha256:abc","state":"exited","oomKilled":true,"health":"","labels":{}}`
	for _, tc := range []struct {
		reply string
		want  stack.ContainerInfo
	}{
		{stacktest.Canned(t, "inspect-29.8.2.json"), stack.ContainerInfo{
			Image:  "sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0",
			State:  "running",
			Health: "healthy",
			Labels: map[string]string{"com.docker.compose.project": "rq-test-9a127b9e", "com.docker.compose.service": "app", "rq.e2e": "sleeper"},
		}},
		{killed + "\n", stack.ContainerInfo{Image: "sha256:abc", State: "exited", OOMKilled: true, Labels: map[string]string{}}},
	} {
		fake := stacktest.FakeDocker(t, map[string]stacktest.Reply{"inspect": {Stdout: tc.reply}})

		got, err := stack.NewCLI(os.Environ(), nil).Inspect(context.Background(), "quest-box")

		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("got %+v, %v\nwant %+v", got, err, tc.want)
		}
		args := fake.Calls(t)[0].Args
		if len(args) != 6 || !reflect.DeepEqual(args[:4], []string{"inspect", "--type", "container", "--format"}) || args[5] != "quest-box" {
			t.Errorf("inspect args: %q", args)
		}
	}
}

func TestInspectOfAMissingContainerIsAnError(t *testing.T) {
	stacktest.FakeDocker(t, map[string]stacktest.Reply{"inspect": {Stderr: "Error response from daemon: No such container: quest-box\n", Exit: 1}})

	_, err := stack.NewCLI(os.Environ(), nil).Inspect(context.Background(), "quest-box")

	if err == nil || !strings.Contains(err.Error(), "No such container: quest-box") {
		t.Fatalf("want an error naming the missing container, got %v", err)
	}
}

func TestProjectsReadsArrayAndLinePerObjectOutput(t *testing.T) {
	want := []stack.ProjectInfo{
		{Name: "rq-test-9a127b9e", Status: "running(1)", Files: []string{"/tmp/one/compose.yml"}},
		{Name: "rq-net-linux", Status: "exited(2)", Files: []string{"/tmp/two/compose.yml", "/tmp/two/override.yml"}},
	}
	for _, file := range []string{"ls-array-synthetic.json", "ls-lines-synthetic.json"} {
		t.Run(file, func(t *testing.T) {
			fake := stacktest.FakeDocker(t, map[string]stacktest.Reply{"compose_ls": {Stdout: stacktest.Canned(t, file), Stderr: "WARN[0000] not json\n"}})

			got, err := stack.NewCLI(os.Environ(), nil).Projects(context.Background())

			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v, %v\nwant %+v", got, err, want)
			}
			wantArgs := []string{"compose", "ls", "-a", "--format", "json"}
			if args := fake.Calls(t)[0].Args; !reflect.DeepEqual(args, wantArgs) {
				t.Errorf("ls args: %q", args)
			}
		})
	}
}

func TestVerbosePrintsTheCommandLineOfEveryLabCall(t *testing.T) {
	stacktest.FakeDocker(t, map[string]stacktest.Reply{"inspect": {Stdout: stacktest.Canned(t, "inspect-29.8.2.json")}})
	var verbose bytes.Buffer
	engine := stack.NewCLI(os.Environ(), &verbose)
	ctx, p := context.Background(), project(t)

	_ = engine.Up(ctx, p, stack.UpOpts{ForceRecreate: true, Services: []string{"box"}})
	_ = engine.Stop(ctx, p, "box")
	_, _ = engine.Exec(ctx, "quest-box", stack.ExecOpts{User: "player", Cmd: []string{"id"}})
	_ = engine.Network(ctx, stack.NetDisconnect, "rq-demo_egress", "quest-box")
	_, _ = engine.Inspect(ctx, "quest-box")
	_, _ = engine.Projects(ctx)

	got := strings.Split(strings.TrimSpace(verbose.String()), "\n")
	compose := fmt.Sprintf("docker compose -p rq-demo -f %s -f %s --profile app --profile test --progress plain ", p.Files[0], p.Files[1])
	want := []string{
		compose + "up -d --wait --wait-timeout 120 --force-recreate box",
		compose + "stop box",
		"docker exec -u player quest-box id",
		"docker network disconnect rq-demo_egress quest-box",
		"docker inspect --type container --format ",
		"docker compose ls -a --format json",
	}
	if len(got) != len(want) {
		t.Fatalf("want %d lines:\n%s", len(want), verbose.String())
	}
	for i := range want {
		if !strings.HasPrefix(got[i], want[i]) {
			t.Errorf("line %d\n got %s\nwant %s", i+1, got[i], want[i])
		}
	}
}
