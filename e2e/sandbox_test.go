//go:build e2e

package e2e_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/internal/practice"
)

const labProject = "rq-fixture-lab"

func buildRQ(t *testing.T) string {
	t.Helper()
	refuseNextToRealQuests(t)
	path := filepath.Join(t.TempDir(), "rq")
	if out, err := exec.Command("go", "build", "-o", path, "../cmd/rq").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v: %s", err, out)
	}
	return path
}

// The real rq binary removes every other Quest's containers to make room, the developer's own included.
func refuseNextToRealQuests(t *testing.T) {
	t.Helper()
	out, code := docker(t, ".", nil, "compose", "ls", "-a", "--format", "json")
	var projects []struct{ Name string }
	if err := json.Unmarshal([]byte(out), &projects); code != 0 || err != nil {
		t.Fatalf("docker compose ls: exit %d, %v: %s", code, err, out)
	}
	for _, p := range projects {
		if strings.HasPrefix(p.Name, "rq-") && !strings.HasPrefix(p.Name, "rq-test-") && p.Name != labProject {
			t.Fatalf("this test would remove the containers of %s; run `rq clean` or `docker compose -p %s down` first", p.Name, p.Name)
		}
	}
}

type practiceRepo struct{ dir, rqPath string }

func (r practiceRepo) rq(t *testing.T, args ...string) (string, int) {
	t.Helper()
	return r.runRQ(t, append([]string{"--quest", "fixture/lab"}, args...)...)
}

func (r practiceRepo) runRQ(t *testing.T, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(r.rqPath, args...)
	cmd.Dir = r.dir
	out, err := cmd.CombinedOutput()
	if ee, ok := err.(*exec.ExitError); ok {
		return string(out), ee.ExitCode()
	}
	if err != nil {
		t.Fatalf("rq %v: %v", args, err)
	}
	return string(out), 0
}

func (r practiceRepo) keys() string { return filepath.Join(r.dir, ".rq", "keys", "fixture-lab") }

func waitForFreeLabNames(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Minute)
	for {
		out, _ := docker(t, ".", nil, "ps", "-aq", "--filter", "name=^quest-box$", "--filter", "name=^quest-datasrv$")
		if strings.TrimSpace(out) == "" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("quest-box or quest-datasrv is still taken by another run")
		}
		time.Sleep(5 * time.Second)
	}
}

func addManifest(t *testing.T, dir string) {
	t.Helper()
	if _, err := (practice.Repo{Dir: dir}).AddManaged(nil); err != nil {
		t.Fatal(err)
	}
}

func labRepo(t *testing.T) practiceRepo {
	t.Helper()
	r := practiceRepo{dir: t.TempDir(), rqPath: buildRQ(t)}
	if err := os.WriteFile(filepath.Join(r.dir, "rq.yml"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	addManifest(t, r.dir)
	if err := os.CopyFS(filepath.Join(r.dir, "quests", "fixture-lab"), os.DirFS(fixtureLabDir)); err != nil {
		t.Fatal(err)
	}
	waitForFreeLabNames(t)
	t.Cleanup(func() {
		if out, code := r.rq(t, "sandbox", "down"); code != 0 {
			t.Errorf("rq sandbox down: %s", out)
		}
	})
	return r
}

func (r practiceRepo) up(t *testing.T) {
	t.Helper()
	out, code := r.rq(t, "sandbox", "up")
	if code != 0 || !strings.Contains(out, "box up 10.77.0.10\n") || !strings.Contains(out, "datasrv up 10.77.0.11\n") {
		logs, _ := docker(t, ".", nil, "logs", "quest-box")
		t.Fatalf("rq sandbox up: exit %d: %s\n%s", code, out, logs)
	}
}

func TestATesterLoginSucceedsRightAfterSandboxUpReturns(t *testing.T) {
	r := labRepo(t)
	r.up(t)

	out, code := docker(t, ".", nil, "run", "--rm", "--name", randomName(t), "--network", labProject+"_lab",
		"-v", r.keys()+":/k:ro", "--entrypoint", "ssh", boxImage,
		"-i", "/k/tester", "-p", "2222", "-o", "UserKnownHostsFile=/k/known_hosts", "-o", "StrictHostKeyChecking=yes",
		"-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "-o", "LogLevel=ERROR", "tester@box", "id", "-un")
	if code != 0 || strings.TrimSpace(out) != "tester" {
		t.Errorf("login: exit %d: %s", code, out)
	}
}

func TestSandboxDownThenUpGivesACleanBoxAndKeepsTheStarterAndTheKey(t *testing.T) {
	r := labRepo(t)
	r.up(t)
	if out, code := inQuestBox(t, "root", "touch /tmp/x && useradd ghost"); code != 0 {
		t.Fatalf("make a file and a user: %s", out)
	}
	key, err := os.ReadFile(filepath.Join(r.keys(), "tester"))
	if err != nil {
		t.Fatal(err)
	}

	if out, code := r.rq(t, "sandbox", "down"); code != 0 {
		t.Fatalf("rq sandbox down: exit %d: %s", code, out)
	}
	for _, list := range [][]string{{"ps", "-a"}, {"network", "ls"}} {
		left, _ := docker(t, ".", nil, append(list, "-q", "--filter", "label=com.docker.compose.project="+labProject)...)
		if strings.TrimSpace(left) != "" {
			t.Errorf("docker %s still lists %q", strings.Join(list, " "), left)
		}
	}
	r.up(t)

	if out, code := inQuestBox(t, "root", "test ! -e /tmp/x && ! id ghost"); code != 0 {
		t.Errorf("the file or the user survived down: %s", out)
	}
	if out, code := inQuestBox(t, "player", "test -f /work/logsum"); code != 0 {
		t.Errorf("/work/logsum is gone: %s", out)
	}
	if again, err := os.ReadFile(filepath.Join(r.keys(), "tester")); err != nil || string(again) != string(key) {
		t.Errorf("the key changed across down and up: %v", err)
	}
}

func TestPlayerCanWriteWorkTesterCannotAndTheHostIDsReadTheKey(t *testing.T) {
	r := labRepo(t)
	r.up(t)

	if out, code := inQuestBox(t, "player", "echo hi > /work/by-player && cat /work/by-player"); code != 0 || out != "hi" {
		t.Errorf("player cannot write /work: exit %d: %s", code, out)
	}
	ids := fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
	out, code := docker(t, ".", nil, "run", "--rm", "--name", randomName(t), "--user", ids,
		"-v", r.keys()+":/run/rq/keys:ro", "--entrypoint", "head", boxImage, "-n1", "/run/rq/keys/tester")
	if code != 0 || strings.TrimSpace(out) != "-----BEGIN OPENSSH PRIVATE KEY-----" {
		t.Errorf("the host ids cannot read the key: exit %d: %s", code, out)
	}

	if out, code := inQuestBox(t, "tester", "touch /work/by-tester"); code == 0 {
		owner, _ := inQuestBox(t, "root", "stat -c %u /work")
		if owner == "0" {
			engine, _ := docker(t, ".", nil, "info", "--format", "{{.OperatingSystem}}")
			t.Skipf("%s shows /work as root's and does not enforce its mode, so tester can write it", strings.TrimSpace(engine))
		}
		t.Errorf("tester wrote /work (owner %s): %s", owner, out)
	}
}
