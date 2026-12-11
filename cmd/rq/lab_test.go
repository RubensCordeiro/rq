package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
)

const labProject = "rq-fixture-lab"

const labQuestYML = `id: fixture/lab
sandbox:
  kind: lab
lab:
  subnet: 10.77.0.0/24
  machines:
    box: {ip: 10.77.0.10, mem: 512m}
    datasrv: {ip: 10.77.0.11, mem: 128m}
`

func labQuest(t *testing.T) (*harness, string, *stacktest.Fake) {
	t.Helper()
	return labQuestWith(t, labQuestYML)
}

func labQuestWith(t *testing.T, questYML string) (*harness, string, *stacktest.Fake) {
	t.Helper()
	h := newHarness(t)
	repo := makeRepo(t)
	dir := filepath.Join(repo, "quests", "fixture-lab")
	for path, body := range map[string]string{
		"compose.yml":             "services: {}\nnetworks:\n  egress: {}\n",
		"quest.yml":               questYML,
		"challenge/challenge.yml": "id: fixture/lab\nexec_as:\n  box: [player, root]\n",
	} {
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(repo, ".rq"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".rq", "state.json"), []byte(`{"active_quest": "fixture/lab"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	eng := goodEngine()
	hostKey := newHostKey(t)
	eng.ExecFunc = func(container string, o stack.ExecOpts) (int, error) {
		if container != "quest-box" || !slices.Equal(o.Cmd, []string{"cat", "/opt/rq/ssh_host_ed25519_key.pub"}) {
			return 1, nil
		}
		_, err := io.WriteString(o.Stdout, hostKey)
		return 0, err
	}
	h.env.Engine = eng
	h.env.Cwd = repo
	return h, repo, eng
}

func newHostKey(t *testing.T) string {
	t.Helper()
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return string(ssh.MarshalAuthorizedKey(key))
}

func methods(f *stacktest.Fake) []string {
	var out []string
	for _, c := range f.Calls() {
		if c.Method == "Up" || c.Method == "Exec" {
			out = append(out, c.Method+" "+c.Container)
		}
	}
	return out
}

func TestLabUpMakesTheKeyThenRunsComposeUpThenWritesKnownHosts(t *testing.T) {
	h, repo, eng := labQuest(t)
	keys := filepath.Join(repo, ".rq", "keys", "fixture-lab")
	var keyAtUp, knownHostsAtUp bool
	eng.UpFunc = func(stack.Project, stack.UpOpts) error {
		_, err := os.Stat(filepath.Join(keys, "tester.pub"))
		keyAtUp = err == nil
		_, err = os.Stat(filepath.Join(keys, "known_hosts"))
		knownHostsAtUp = err == nil
		return nil
	}

	if code := h.run("sandbox", "up"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if !keyAtUp || knownHostsAtUp {
		t.Errorf("at up: key %v, known_hosts %v; want the key and no known_hosts", keyAtUp, knownHostsAtUp)
	}
	if got, want := methods(eng), []string{"Up ", "Exec quest-box"}; !slices.Equal(got, want) {
		t.Errorf("calls %v, want %v", got, want)
	}
	known, err := os.ReadFile(filepath.Join(keys, "known_hosts"))
	if err != nil || !strings.HasPrefix(string(known), "[box]:2222,[10.77.0.10]:2222 ssh-ed25519 ") {
		t.Errorf("known_hosts %q, %v", known, err)
	}
	ups := upCalls(eng)
	if len(ups) != 1 {
		t.Fatalf("ups %+v", ups)
	}
	up := ups[0]
	wantEnv := []string{
		"RQ_KEYS_DIR=" + keys,
		"RQ_UID=" + strconv.Itoa(os.Getuid()),
		"RQ_GID=" + strconv.Itoa(os.Getgid()),
		"RQ_TESTER_SUDO_BOX=player,root",
		"RQ_TESTER_SUDO_DATASRV=player",
	}
	if !slices.Equal(up.Project.Env, wantEnv) {
		t.Errorf("env %v, want %v", up.Project.Env, wantEnv)
	}
	if up.Project.Name != labProject || slices.Contains(up.Project.Profiles, "test") || len(up.Up.Services) != 0 {
		t.Errorf("up %+v", up)
	}
	if got, want := h.stdout.String(), "box up 10.77.0.10\ndatasrv up 10.77.0.11\n"; got != want {
		t.Errorf("stdout %q, want %q", got, want)
	}
}

func TestLabUpWaitsThreeHundredSecondsTheFirstTimeAndSixtyAfter(t *testing.T) {
	h, _, eng := labQuest(t)

	for range 2 {
		if code := h.run("sandbox", "up"); code != 0 {
			t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
		}
	}
	if code := h.run("sandbox", "up", "--wait-timeout", "90"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}

	var waits []time.Duration
	for _, c := range upCalls(eng) {
		waits = append(waits, c.Up.WaitTimeout)
	}
	if want := []time.Duration{300 * time.Second, 60 * time.Second, 90 * time.Second}; !slices.Equal(waits, want) {
		t.Errorf("waits %v, want %v", waits, want)
	}
}

func TestStartInALabPrintsTheBoxMessageAndStartsNoApp(t *testing.T) {
	h, _, eng := labQuest(t)

	if code := h.run("start"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	want := "box up 10.77.0.10\ndatasrv up 10.77.0.11\nYour code is in challenge/starter, mounted at /work. Run rq box for a shell.\n"
	if got := h.stdout.String(); got != want {
		t.Errorf("stdout %q, want %q", got, want)
	}
	ups := upCalls(eng)
	if len(ups) != 1 || slices.Contains(ups[0].Project.Profiles, "app") || len(ups[0].Up.Services) != 0 {
		t.Errorf("ups %+v", ups)
	}
	if got := methods(eng); !slices.Equal(got, []string{"Up ", "Exec quest-box"}) {
		t.Errorf("calls %v", got)
	}
}

func TestLabUpAndStartJSONListTheProjectTheMachinesAndKnownHosts(t *testing.T) {
	for _, args := range [][]string{{"sandbox", "up"}, {"start"}} {
		t.Run(args[0], func(t *testing.T) {
			h, repo, _ := labQuest(t)

			if code := h.run(append(args, "--json")...); code != 0 {
				t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
			}

			out := h.json()
			machines := []any{
				map[string]any{"name": "box", "address": "10.77.0.10", "addresses": map[string]any{"lab": "10.77.0.10"}, "status": "up"},
				map[string]any{"name": "datasrv", "address": "10.77.0.11", "addresses": map[string]any{"lab": "10.77.0.11"}, "status": "up"},
			}
			if out["project"] != labProject || !reflect.DeepEqual(out["machines"], machines) {
				t.Errorf("json %v", out)
			}
			if out["known_hosts"] != filepath.Join(repo, ".rq", "keys", "fixture-lab", "known_hosts") {
				t.Errorf("known_hosts %v", out["known_hosts"])
			}
		})
	}
}

func TestALabMachineThatStaysUnhealthyExitsTwoWithItsLastTwentyLogLines(t *testing.T) {
	var logs []string
	for i := 1; i <= 30; i++ {
		logs = append(logs, fmt.Sprintf("box log %02d", i))
	}
	ps := `{"Service":"box","State":"running","Health":"unhealthy"}` + "\n" + `{"Service":"datasrv","State":"running","Health":"healthy"}` + "\n"
	h, _, _ := labQuest(t)
	h.env.Engine = nil
	h.env.Getenv = func(k string) string { return h.vars[k] }
	fake := stacktest.FakeDocker(t, map[string]stacktest.Reply{
		"info":            {Stdout: "27.0.1\n"},
		"compose_version": {Stdout: "2.29.0\n"},
		"compose_up":      {Stderr: "container quest-box is unhealthy\n", Exit: 1},
		"compose_ps":      {Stdout: ps},
		"compose_logs":    {Stdout: strings.Join(logs, "\n") + "\n"},
	})

	if code := h.run("sandbox", "up"); code != 2 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	got := h.stderr.String()
	if !strings.Contains(got, "container quest-box is unhealthy") {
		t.Errorf("compose's own error is missing:\n%s", got)
	}
	if !strings.Contains(got, "box log 11\n") || !strings.Contains(got, "box log 30") || strings.Contains(got, "box log 10") {
		t.Errorf("want box log lines 11 to 30:\n%s", got)
	}
	if !strings.Contains(got, "docker compose -p "+labProject+" logs box") || strings.Contains(got, "logs datasrv") {
		t.Errorf("want the logs command of box only:\n%s", got)
	}
	var logCalls []string
	for _, c := range fake.Calls(t) {
		if slices.Contains(c.Args, "logs") {
			logCalls = append(logCalls, strings.Join(c.Args, " "))
		}
	}
	if len(logCalls) != 1 || !strings.HasSuffix(logCalls[0], " box") {
		t.Errorf("logs calls %q", logCalls)
	}
}

func TestALabSubnetClashExitsTwoNamingTheSubnet(t *testing.T) {
	h, _, eng := labQuest(t)
	eng.UpErr = &stack.CommandError{Op: "up", Exit: 1, Tail: "failed to create network rq-fixture-lab_lab: Error response from daemon: " +
		"invalid pool request: Pool overlaps with other one on this address space"}

	if code := h.run("sandbox", "up"); code != 2 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if got := h.stderr.String(); !strings.Contains(got, "10.77.0.0/24") || !strings.Contains(got, "another network may be using it") {
		t.Errorf("stderr %q", got)
	}
}

func TestAFailedLabUpKeepsComposesOwnError(t *testing.T) {
	h, _, eng := labQuest(t)
	eng.UpErr = &stack.CommandError{Op: "up", Exit: 1, Tail: `Error response from daemon: Conflict. The container name "/quest-box" is already in use`}
	eng.Containers = []stack.Container{{Service: "datasrv", State: "created"}}

	if code := h.run("sandbox", "up"); code != 2 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if got := h.stderr.String(); !strings.Contains(got, `The container name "/quest-box" is already in use`) {
		t.Errorf("the real error is hidden:\n%s", got)
	}
}
