//go:build e2e

package e2e_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type labNetRepo struct{ dir, rqPath, quest string }

func (r labNetRepo) rq(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.Command(r.rqPath, append([]string{"--quest", r.quest}, args...)...)
	cmd.Dir = r.dir
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	var exited *exec.ExitError
	if err := cmd.Run(); errors.As(err, &exited) {
		return out.String(), errOut.String(), exited.ExitCode()
	} else if err != nil {
		t.Fatalf("rq %v: %v", args, err)
	}
	return out.String(), errOut.String(), 0
}

func (r labNetRepo) project() string { return "rq-" + r.quest }

func (r labNetRepo) keys() string { return filepath.Join(r.dir, ".rq", "keys", r.quest) }

func waitForFreeNames(t *testing.T, names ...string) {
	t.Helper()
	args := []string{"ps", "-aq"}
	for _, name := range names {
		args = append(args, "--filter", "name=^"+name+"$")
	}
	deadline := time.Now().Add(10 * time.Minute)
	for {
		out, _ := docker(t, ".", nil, args...)
		if strings.TrimSpace(out) == "" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("one of %v is still taken by another run", names)
		}
		time.Sleep(5 * time.Second)
	}
}

// rq names the Compose project after the Quest folder, so this folder makes it rq-test-<random>.
func newLabNetRepo(t *testing.T, execAs string) labNetRepo {
	t.Helper()
	r := labNetRepo{dir: t.TempDir(), rqPath: buildRQ(t), quest: strings.TrimPrefix(randomName(t), "rq-")}
	if err := os.WriteFile(filepath.Join(r.dir, "rq.yml"), []byte("schema: 1\nplay_language: python-fastapi\nui_language: en\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	addManifest(t, r.dir)
	quest := filepath.Join(r.dir, "quests", r.quest)
	if err := os.CopyFS(quest, os.DirFS(fixtureLabNetDir)); err != nil {
		t.Fatal(err)
	}
	challenge := filepath.Join(quest, "challenge", "challenge.yml")
	b, err := os.ReadFile(challenge)
	if err != nil {
		t.Fatal(err)
	}
	const fixtureExecAs = "exec_as:\n  router: [root]\n  server: [root]\n"
	if !bytes.Contains(b, []byte(fixtureExecAs)) {
		t.Fatalf("the fixture's exec_as changed:\n%s", b)
	}
	if err := os.WriteFile(challenge, bytes.Replace(b, []byte(fixtureExecAs), []byte(execAs), 1), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForFreeNames(t, labNetContainers...)
	t.Cleanup(func() { r.down(t) })
	return r
}

func (r labNetRepo) down(t *testing.T) {
	t.Helper()
	if out, errOut, code := r.rq(t, "sandbox", "down"); code != 0 {
		t.Errorf("rq sandbox down: exit %d: %s%s", code, out, errOut)
	}
}

// The Tester's own view: a container on both lab networks with the key folder, as the test service has.
func (r labNetRepo) asTester(t *testing.T, script string) (string, int) {
	t.Helper()
	name := randomName(t)
	t.Cleanup(func() { docker(t, ".", nil, "rm", "-f", name) })
	if out, code := docker(t, ".", nil, "create", "--name", name, "--network", r.project()+"_lab",
		"-v", r.keys()+":/k:ro", "--entrypoint", "bash", boxImage, "-c", script); code != 0 {
		t.Fatalf("docker create: %s", out)
	}
	if out, code := docker(t, ".", nil, "network", "connect", r.project()+"_lab2", name); code != 0 {
		t.Fatalf("docker network connect: %s", out)
	}
	return docker(t, ".", nil, "start", "-a", name)
}

const sshToDoor = "ssh -i /k/tester -p 2222 -o UserKnownHostsFile=/k/known_hosts -o StrictHostKeyChecking=yes " +
	"-o BatchMode=yes -o ConnectTimeout=5 -o LogLevel=ERROR "

func TestLabTestable(t *testing.T) {
	r := newLabNetRepo(t, "exec_as:\n  router: [root]\n  server: [player]\n")
	out, errOut, code := r.rq(t, "sandbox", "up", "--json")
	if code != 0 {
		logs, _ := docker(t, ".", nil, "compose", "-p", r.project(), "logs")
		t.Fatalf("rq sandbox up: exit %d: %s%s\n%s", code, out, errOut, logs)
	}

	t.Run("doors", func(t *testing.T) {
		if doors, want := doorsOf(t, out), map[string]bool{"box": true, "router": true, "server": true}; !maps.Equal(doors, want) {
			t.Errorf("--json doors %v, want %v", doors, want)
		}

		script := "for h in box router server; do (" + sshToDoor + `tester@$h 'echo $(hostname) $(id -un); sleep 2' || echo "$h failed") & done; wait`
		got, code := r.asTester(t, script)
		for _, want := range []string{"box tester", "router tester", "server tester"} {
			if code != 0 || !strings.Contains(got, want+"\n") {
				t.Errorf("three logins at once: exit %d, no %q in:\n%s", code, want, got)
			}
		}
	})

	t.Run("known_hosts", func(t *testing.T) {
		known, err := os.ReadFile(filepath.Join(r.keys(), "known_hosts"))
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("known_hosts:\n%s", known)
		lines := strings.Split(strings.TrimSpace(string(known)), "\n")
		want := map[string]string{
			"box":    "[box]:2222,[10.77.0.10]:2222",
			"router": "[router]:2222,[10.77.0.12]:2222,[10.77.1.12]:2222",
			"server": "[server]:2222,[10.77.1.11]:2222",
		}
		if len(lines) != len(want) {
			t.Fatalf("want one line per door machine, got %d", len(lines))
		}
		for _, line := range lines {
			hosts, key, _ := strings.Cut(line, " ")
			name := strings.TrimSuffix(strings.TrimPrefix(strings.Split(hosts, ",")[0], "["), "]:2222")
			if hosts != want[name] {
				t.Errorf("%s: hosts %q, want %q", name, hosts, want[name])
			}
			hostKey := mustInBox(t, "quest-"+name, "cut -d' ' -f1,2 /opt/rq/ssh_host_ed25519_key.pub")
			if strings.TrimSpace(hostKey) != key {
				t.Errorf("%s: known_hosts has %q, the machine has %q", name, key, hostKey)
			}
		}
	})

	t.Run("root_only_where_listed", func(t *testing.T) {
		if got, code := r.asTester(t, sshToDoor+"tester@router sudo -n iptables -S"); code != 0 || !strings.Contains(got, "-P FORWARD") {
			t.Errorf("iptables -S as root on the router: exit %d: %s", code, got)
		}
		for _, h := range []string{"server", "box"} {
			if got, code := r.asTester(t, sshToDoor+"tester@"+h+" sudo -n -u player id -un"); code != 0 || strings.TrimSpace(got) != "player" {
				t.Errorf("player on %s: exit %d: %s", h, code, got)
			}
			if got, code := r.asTester(t, sshToDoor+"tester@"+h+" sudo -n -u root id"); code == 0 || strings.Contains(got, "uid=0") {
				t.Errorf("root on %s was not refused: exit %d: %s", h, code, got)
			}
		}
	})

	r.down(t)

	t.Run("no_door_on_plain_peer", func(t *testing.T) {
		plain := labRepo(t)
		cmd := exec.Command(plain.rqPath, "--quest", "fixture/lab", "sandbox", "up", "--json")
		cmd.Dir = plain.dir
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("rq sandbox up: %v: %s", err, out)
		}
		if doors, want := doorsOf(t, string(out)), map[string]bool{"box": true, "datasrv": false}; !maps.Equal(doors, want) {
			t.Errorf("--json doors %v, want %v", doors, want)
		}
		if listening(t, "quest-datasrv", "2222") {
			t.Error("datasrv is not testable but listens on 2222")
		}
		if !listening(t, "quest-box", "2222") {
			t.Error("the box has no door")
		}
		known, err := os.ReadFile(filepath.Join(plain.keys(), "known_hosts"))
		if err != nil || strings.Contains(string(known), "datasrv") || strings.Count(string(known), "\n") != 1 {
			t.Errorf("known_hosts should have the box only: %q, %v", known, err)
		}
	})
}

func doorsOf(t *testing.T, upJSON string) map[string]bool {
	t.Helper()
	var up struct {
		Machines []struct {
			Name string `json:"name"`
			Door bool   `json:"door"`
		} `json:"machines"`
	}
	if err := json.Unmarshal([]byte(upJSON), &up); err != nil {
		t.Fatalf("%v: %s", err, upJSON)
	}
	doors := map[string]bool{}
	for _, m := range up.Machines {
		doors[m.Name] = m.Door
	}
	return doors
}
