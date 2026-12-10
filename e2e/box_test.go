//go:build e2e

package e2e_test

import (
	"archive/tar"
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	boxImage = "rq-box:local"
	login    = "ssh -p 2222 -i /tmp/k -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o BatchMode=yes -o LogLevel=ERROR tester@127.0.0.1 "
)

func newKey(t *testing.T) (private, public string) {
	t.Helper()
	private = filepath.Join(t.TempDir(), "tester")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", private).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v: %s", err, out)
	}
	return private, private + ".pub"
}

func startBox(t *testing.T, args ...string) string {
	t.Helper()
	name := randomName(t)
	t.Cleanup(func() { docker(t, ".", nil, "rm", "-f", name) })
	run := append([]string{"run", "-d", "--init", "--name", name}, args...)
	if out, code := docker(t, ".", nil, append(run, boxImage)...); code != 0 {
		t.Fatalf("docker run: exit %d: %s", code, out)
	}
	return name
}

func withKey(public string) []string {
	return []string{"-v", public + ":/opt/rq/authorized_keys:ro"}
}

func inBox(t *testing.T, name, script string) (string, int) {
	t.Helper()
	return docker(t, ".", nil, "exec", name, "bash", "-c", script)
}

func mustInBox(t *testing.T, name, script string) string {
	t.Helper()
	out, code := inBox(t, name, script)
	if code != 0 {
		t.Fatalf("%s: exit %d: %s", script, code, out)
	}
	return out
}

func waitReady(t *testing.T, name string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, code := inBox(t, name, "test -f /run/rq/ready"); code == 0 {
			return
		}
		if time.Now().After(deadline) {
			logs, _ := docker(t, ".", nil, "logs", name)
			t.Fatalf("%s did not turn ready: %s", name, logs)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func giveKey(t *testing.T, name, private string) {
	t.Helper()
	if out, code := docker(t, ".", nil, "cp", private, name+":/tmp/k"); code != 0 {
		t.Fatalf("docker cp: %s", out)
	}
	mustInBox(t, name, "chown root /tmp/k && chmod 600 /tmp/k")
}

func startWithDoor(t *testing.T, args ...string) string {
	t.Helper()
	private, public := newKey(t)
	name := startBox(t, append(withKey(public), args...)...)
	waitReady(t, name)
	giveKey(t, name, private)
	return name
}

func listening(t *testing.T, name, port string) bool {
	t.Helper()
	return strings.Contains(mustInBox(t, name, "ss -H -ltn 'sport = :"+port+"'"), "LISTEN")
}

func waitListening(t *testing.T, name, port string, want bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for listening(t, name, port) != want {
		if time.Now().After(deadline) {
			t.Fatalf("port %s listening: want %v", port, want)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestBoxWithoutAKeyHasNoDoor(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "tester.pub")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for label, args := range map[string][]string{"missing key file": nil, "empty key file": withKey(empty)} {
		t.Run(label, func(t *testing.T) {
			private, _ := newKey(t)
			name := startBox(t, args...)
			waitReady(t, name)

			if listening(t, name, "2222") {
				t.Error("something listens on port 2222")
			}
			giveKey(t, name, private)
			if out, code := inBox(t, name, login+"id"); code == 0 {
				t.Errorf("tester logged in: %s", out)
			}
		})
	}
}

func TestBoxWithAKeyTurnsReadyOnlyAfterTheDoorListens(t *testing.T) {
	private, public := newKey(t)
	name := startBox(t, withKey(public)...)
	waitReady(t, name)

	if !listening(t, name, "2222") {
		t.Fatal("ready, but nothing listens on port 2222")
	}
	giveKey(t, name, private)
	if got := strings.TrimSpace(mustInBox(t, name, login+"id")); got != "uid=1001(tester) gid=1001(tester) groups=1001(tester)" {
		t.Errorf("id through the door: %q", got)
	}
}

func TestBoxLetsTheTesterRunAsPlayerOnlyByDefault(t *testing.T) {
	name := startWithDoor(t)

	if got := strings.TrimSpace(mustInBox(t, name, login+"sudo -n -u player id -un")); got != "player" {
		t.Errorf("sudo -u player: %q", got)
	}
	if out, code := inBox(t, name, login+"sudo -n id -un"); code == 0 {
		t.Errorf("tester ran as root: %s", out)
	}
}

func TestBoxLetsTheTesterRunAsRootWhenAsked(t *testing.T) {
	name := startWithDoor(t, "-e", "RQ_TESTER_SUDO=player,root")

	if got := strings.TrimSpace(mustInBox(t, name, login+"sudo -n id -un")); got != "root" {
		t.Errorf("sudo: %q", got)
	}
	if got := strings.TrimSpace(mustInBox(t, name, login+"sudo -n -u player id -un")); got != "player" {
		t.Errorf("sudo -u player: %q", got)
	}
}

func TestBoxStopsWithTheExitCodeOfAFailingSetup(t *testing.T) {
	seed := t.TempDir()
	if err := os.WriteFile(filepath.Join(seed, "setup.sh"), []byte("echo seed broke >&2\nexit 7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	name := startBox(t, "-v", seed+":/seed:ro")

	waitCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	code, err := exec.CommandContext(waitCtx, "docker", "wait", name).Output()
	if err != nil {
		t.Fatalf("the container did not stop: %v", err)
	}
	if got := strings.TrimSpace(string(code)); got != "7" {
		t.Errorf("exit code %s, want 7", got)
	}
	logs := exec.Command("docker", "logs", name)
	var stderr bytes.Buffer
	logs.Stderr = &stderr
	if err := logs.Run(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr.String(), "seed broke") {
		t.Errorf("stderr: %q", stderr.String())
	}
}

func TestBoxRunsSetupBeforeItTurnsReady(t *testing.T) {
	seed := t.TempDir()
	script := "sleep 1\ntest ! -e /run/rq/ready && echo seeded > /tmp/seeded\n"
	if err := os.WriteFile(filepath.Join(seed, "setup.sh"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	name := startBox(t, "-v", seed+":/seed:ro")
	waitReady(t, name)

	if got := strings.TrimSpace(mustInBox(t, name, "cat /tmp/seeded")); got != "seeded" {
		t.Errorf("setup.sh left %q", got)
	}
}

func TestBoxDoorSurvivesStoppingTheNormalSSHD(t *testing.T) {
	name := startWithDoor(t)

	mustInBox(t, name, "service ssh start")
	waitListening(t, name, "22", true)
	mustInBox(t, name, `kill "$(cat /run/sshd.pid)"`)
	waitListening(t, name, "22", false)

	if got := strings.TrimSpace(mustInBox(t, name, login+"id -un")); got != "tester" {
		t.Errorf("through the door: %q", got)
	}
}

func TestBoxDoorAnswersTheFirstConnectInTwentyStarts(t *testing.T) {
	private, public := newKey(t)
	for i := 1; i <= 20; i++ {
		name := startBox(t, withKey(public)...)
		waitReady(t, name)
		giveKey(t, name, private)
		if out, code := inBox(t, name, login+"true"); code != 0 {
			t.Fatalf("start %d: first connect: exit %d: %s", i, code, out)
		}
		docker(t, ".", nil, "rm", "-f", name)
	}
}

func TestBoxHasAPlayerWithSudoAndATesterWithNoPassword(t *testing.T) {
	name := startWithDoor(t)

	for script, want := range map[string]string{
		"id -u player":                        "1000",
		"id -u tester":                        "1001",
		"getent shadow tester | cut -d: -f2":  "*",
		"runuser -u player -- sudo -n id -un": "root",
	} {
		if got := strings.TrimSpace(mustInBox(t, name, script)); got != want {
			t.Errorf("%s: %q, want %q", script, got, want)
		}
	}
	config := mustInBox(t, name, "/usr/sbin/sshd -T -f /opt/rq/sshd_config")
	for _, line := range []string{
		"port 2222", "allowusers tester", "passwordauthentication no", "kbdinteractiveauthentication no",
		"permittty no", "allowtcpforwarding no", "x11forwarding no",
	} {
		if !strings.Contains(config, line+"\n") {
			t.Errorf("the door config has no %q", line)
		}
	}
}

func TestBoxSleepsByDefaultAndAPlayerShellStartsAtHome(t *testing.T) {
	name := startBox(t)
	waitReady(t, name)

	cmd, _ := docker(t, ".", nil, "inspect", "-f", "{{json .Config.Cmd}}", name)
	if got := strings.TrimSpace(cmd); got != `["sleep","infinity"]` {
		t.Errorf("command: %s", got)
	}
	pwd, code := docker(t, ".", nil, "exec", "-u", "player", name, "pwd")
	if got := strings.TrimSpace(pwd); code != 0 || got != "/home/player" {
		t.Errorf("pwd: exit %d, %q", code, got)
	}
}

// On Linux a mounted key file keeps the owner it has on the host.
func TestBoxDoorAcceptsAKeyFileOwnedByTheHostUser(t *testing.T) {
	private, public := newKey(t)
	key, err := os.ReadFile(public)
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	if err := tw.WriteHeader(&tar.Header{Name: "authorized_keys", Mode: 0o644, Uid: 1000, Gid: 1000, Size: int64(len(key))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(key); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	name := randomName(t)
	t.Cleanup(func() { docker(t, ".", nil, "rm", "-f", name) })
	if out, code := docker(t, ".", nil, "create", "--init", "--name", name, boxImage); code != 0 {
		t.Fatalf("docker create: %s", out)
	}
	cp := exec.Command("docker", "cp", "-a", "-", name+":/opt/rq/")
	cp.Stdin = &archive
	if out, err := cp.CombinedOutput(); err != nil {
		t.Fatalf("docker cp: %v: %s", err, out)
	}
	if out, code := docker(t, ".", nil, "start", name); code != 0 {
		t.Fatalf("docker start: %s", out)
	}
	waitReady(t, name)
	giveKey(t, name, private)

	if got := strings.TrimSpace(mustInBox(t, name, "stat -c %u /opt/rq/authorized_keys")); got != "1000" {
		t.Fatalf("key file owner %s, want 1000", got)
	}
	if got := strings.TrimSpace(mustInBox(t, name, login+"id -un")); got != "tester" {
		t.Errorf("through the door: %q", got)
	}
}

func TestBoxComesBackAfterARestart(t *testing.T) {
	seed := t.TempDir()
	if err := os.WriteFile(filepath.Join(seed, "setup.sh"), []byte("sleep 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	name := startWithDoor(t, "-v", seed+":/seed:ro")
	hostKey := mustInBox(t, name, "cat /opt/rq/ssh_host_ed25519_key.pub")

	if out, code := docker(t, ".", nil, "restart", "-t", "1", name); code != 0 {
		t.Fatalf("docker restart: %s", out)
	}
	if _, code := inBox(t, name, "test ! -e /run/rq/ready"); code != 0 {
		t.Error("the box says ready while its setup is still running")
	}
	waitReady(t, name)

	if got := mustInBox(t, name, "cat /opt/rq/ssh_host_ed25519_key.pub"); got != hostKey {
		t.Error("the host key changed, so a known_hosts line written before no longer matches")
	}
	if got := strings.TrimSpace(mustInBox(t, name, login+"id -un")); got != "tester" {
		t.Errorf("through the door: %q", got)
	}
}

func TestPlayerTakesTheOwnerOfWorkSoPlayerCanWriteItAndTesterCannot(t *testing.T) {
	for _, owner := range []string{"1000", "1234", "1001"} {
		t.Run(owner, func(t *testing.T) {
			name := startBox(t, "--tmpfs", "/work:uid="+owner+",gid="+owner+",mode=755")
			waitReady(t, name)

			if got := strings.TrimSpace(mustInBox(t, name, "id -u player")); got != owner {
				t.Errorf("player is uid %s, want %s", got, owner)
			}
			if out, code := docker(t, ".", nil, "exec", "-u", "player", name, "touch", "/work/p"); code != 0 {
				t.Errorf("player cannot write /work: %s", out)
			}
			if out, code := docker(t, ".", nil, "exec", "-u", "tester", name, "touch", "/work/t"); code == 0 {
				t.Errorf("tester wrote /work: %s", out)
			}
			if out, code := docker(t, ".", nil, "exec", "-u", "player", name, "test", "-O", "/home/player/.bashrc"); code != 0 {
				t.Errorf("player does not own its home: %s", out)
			}
		})
	}
}

func TestBoxRefusesAWorkOwnedByAnotherUserOfTheImage(t *testing.T) {
	name := startBox(t, "--tmpfs", "/work:uid=65534,gid=65534,mode=755")
	deadline := time.Now().Add(10 * time.Second)
	for {
		out, _ := docker(t, ".", nil, "inspect", "-f", "{{.State.Status}}", name)
		if strings.TrimSpace(out) == "exited" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the box is still %s", out)
		}
		time.Sleep(100 * time.Millisecond)
	}
	logs, _ := docker(t, ".", nil, "logs", name)
	if !strings.Contains(logs, "/work is owned by uid 65534, which is nobody in the box") {
		t.Errorf("logs: %s", logs)
	}
}
