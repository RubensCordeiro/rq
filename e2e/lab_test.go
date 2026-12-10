//go:build e2e

package e2e_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

const labCompose = `
x-machine: &machine
  image: ` + boxImage + `
  restart: "no"
  init: true
  stop_grace_period: 3s
  pids_limit: 256
  cap_drop: [NET_RAW, MKNOD, SETFCAP]
  environment:
    RQ_TESTER_SUDO: ${RQ_TESTER_SUDO_BOX:-player}
  volumes: ["./tester.pub:/opt/rq/authorized_keys:ro"]
  healthcheck:
    test: ["CMD", "test", "-f", "/run/rq/ready"]
    interval: 2s
    timeout: 2s
    retries: 15

services:
  box:
    <<: *machine
    networks: [lab, egress]
    ports: ["127.0.0.1::2222"]
  peer:
    <<: *machine
    networks: [lab]

networks:
  lab:
    internal: true
  egress: {}
`

type lab struct {
	dir, project string
	env          []string
	key          ssh.Signer
}

func newSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

func startLab(t *testing.T, env ...string) lab {
	t.Helper()
	l := lab{dir: t.TempDir(), project: randomName(t), env: env, key: newSigner(t)}
	if err := os.WriteFile(filepath.Join(l.dir, "compose.yml"), []byte(labCompose), 0o644); err != nil {
		t.Fatal(err)
	}
	pub := filepath.Join(l.dir, "tester.pub")
	if err := os.WriteFile(pub, ssh.MarshalAuthorizedKey(l.key.PublicKey()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(pub, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if out, code := l.compose(t, "down", "-v", "--remove-orphans"); code != 0 {
			t.Errorf("compose down: %s", out)
		}
	})
	if out, code := l.compose(t, "up", "-d", "--wait"); code != 0 {
		logs, _ := l.compose(t, "logs")
		t.Fatalf("the lab did not turn healthy: %s\n%s", out, logs)
	}
	return l
}

func (l lab) compose(t *testing.T, args ...string) (string, int) {
	t.Helper()
	return docker(t, l.dir, l.env, append([]string{"compose", "-p", l.project}, args...)...)
}

func (l lab) door(t *testing.T) string {
	t.Helper()
	out, code := l.compose(t, "port", "box", "2222")
	if code != 0 {
		t.Fatalf("compose port: %s", out)
	}
	return strings.TrimSpace(out)
}

func (l lab) hostKeysOf(t *testing.T, service string) ssh.HostKeyCallback {
	t.Helper()
	out, code := l.compose(t, "exec", "-T", service, "cat", "/opt/rq/ssh_host_ed25519_key.pub")
	if code != 0 {
		t.Fatalf("host key of %s: %s", service, out)
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(out))
	if err != nil {
		t.Fatalf("host key of %s: %v", service, err)
	}
	file := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(file, []byte(knownhosts.Line([]string{l.door(t)}, key)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	hostKeys, err := knownhosts.New(file)
	if err != nil {
		t.Fatal(err)
	}
	return hostKeys
}

func (l lab) dial(t *testing.T, key ssh.Signer, hostKeys ssh.HostKeyCallback) (*ssh.Client, error) {
	t.Helper()
	return ssh.Dial("tcp", l.door(t), &ssh.ClientConfig{
		User:            "tester",
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(key)},
		HostKeyCallback: hostKeys,
		Timeout:         10 * time.Second,
	})
}

func (l lab) login(t *testing.T) *ssh.Client {
	t.Helper()
	c, err := l.dial(t, l.key, l.hostKeysOf(t, "box"))
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func run(t *testing.T, c *ssh.Client, command string) (string, error) {
	t.Helper()
	s, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	out, err := s.CombinedOutput(command)
	return strings.TrimSpace(string(out)), err
}

func TestLabLogin(t *testing.T) {
	l := startLab(t)

	out, err := run(t, l.login(t), "id")
	if err != nil || !strings.HasPrefix(out, "uid=1001(tester)") {
		t.Errorf("id: %q, %v", out, err)
	}
}

func TestLabWrongKey(t *testing.T) {
	l := startLab(t)

	c, err := l.dial(t, newSigner(t), l.hostKeysOf(t, "box"))
	if err == nil {
		c.Close()
		t.Fatal("a different key logged in")
	}
	if !strings.Contains(err.Error(), "unable to authenticate") {
		t.Errorf("refused for another reason: %v", err)
	}
}

func TestLabWrongHostKey(t *testing.T) {
	l := startLab(t)
	l.login(t)

	c, err := l.dial(t, l.key, l.hostKeysOf(t, "peer"))
	if err == nil {
		c.Close()
		t.Fatal("the box passed for its peer")
	}
	var mismatch *knownhosts.KeyError
	if !errors.As(err, &mismatch) || len(mismatch.Want) == 0 {
		t.Errorf("not a host key mismatch: %v", err)
	}
}

func TestLabSudoMapping(t *testing.T) {
	asPlayer := func(t *testing.T, c *ssh.Client) {
		t.Helper()
		if out, err := run(t, c, "sudo -n -u player id -u"); err != nil || out != "1000" {
			t.Errorf("sudo -u player: %q, %v", out, err)
		}
	}
	t.Run("default", func(t *testing.T) {
		c := startLab(t, "RQ_TESTER_SUDO_BOX=").login(t)

		asPlayer(t, c)
		out, err := run(t, c, "sudo -n id -u")
		var refused *ssh.ExitError
		if !errors.As(err, &refused) || !strings.Contains(out, "a password is required") {
			t.Errorf("sudo as root was not refused: %q, %v", out, err)
		}
	})
	t.Run("root asked for", func(t *testing.T) {
		c := startLab(t, "RQ_TESTER_SUDO_BOX=player,root").login(t)

		asPlayer(t, c)
		if out, err := run(t, c, "sudo -n id -u"); err != nil || out != "0" {
			t.Errorf("sudo as root: %q, %v", out, err)
		}
	})
}

func TestLabPing(t *testing.T) {
	l := startLab(t)
	asPlayer := func(command ...string) (string, int) {
		return l.compose(t, append([]string{"exec", "-T", "-u", "player", "box"}, command...)...)
	}
	peer, code := l.compose(t, "exec", "-T", "peer", "hostname", "-i")
	if code != 0 {
		t.Fatalf("peer address: %s", peer)
	}
	peer = strings.TrimSpace(peer)

	status, _ := asPlayer("grep", "CapBnd", "/proc/self/status")
	bounding, err := strconv.ParseUint(strings.TrimSpace(strings.TrimPrefix(status, "CapBnd:")), 16, 64)
	if err != nil {
		t.Fatalf("capabilities: %q: %v", status, err)
	}
	const netRaw = 13
	if bounding&(1<<netRaw) != 0 {
		t.Fatal("the box still has NET_RAW")
	}
	if out, code := asPlayer("nc", "-z", "-w", "2", peer, "2222"); code != 0 {
		t.Fatalf("the box cannot reach its peer at %s: %s", peer, out)
	}

	if out, code := asPlayer("ping", "-c1", "-W2", peer); code != 0 {
		engine, _ := docker(t, ".", nil, "info", "--format", "{{.OperatingSystem}}, engine {{.ServerVersion}}")
		t.Skipf("ping does not work without NET_RAW on %s: %s", strings.TrimSpace(engine), out)
	}
}

const failOnPurpose = "RQ_TEST_FAIL_LAB"

func TestLabIsRemovedAfterAFailingTest(t *testing.T) {
	if os.Getenv(failOnPurpose) != "" {
		l := startLab(t)
		t.Logf("lab %s %s", l.project, filepath.Join(l.dir, "tester.pub"))
		t.Fatal("failing on purpose")
	}
	child := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
	child.Env = append(os.Environ(), failOnPurpose+"=1")
	out, err := child.CombinedOutput()
	found := regexp.MustCompile(`lab (rq-test-[0-9a-f]+) (.+)`).FindStringSubmatch(string(out))
	if err == nil || found == nil || !strings.Contains(string(out), "failing on purpose") {
		t.Fatalf("the child did not fail with a lab up: %v\n%s", err, out)
	}
	project, key := found[1], found[2]

	for _, list := range [][]string{{"ps", "-a"}, {"network", "ls"}} {
		left, code := docker(t, ".", nil, append(list, "-q", "--filter", "label=com.docker.compose.project="+project)...)
		if code != 0 || strings.TrimSpace(left) != "" {
			t.Errorf("docker %s of %s: exit %d: %q", strings.Join(list, " "), project, code, left)
		}
	}
	if _, err := os.Stat(key); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the key is still at %s: %v", key, err)
	}
}
