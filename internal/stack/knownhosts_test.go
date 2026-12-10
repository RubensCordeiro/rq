package stack_test

import (
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
)

const (
	boxHostKey  = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIKDdkYTNX3KMHNCJYN9sjFsS7Pl2mgpuaXDAvAkfluM2"
	peerHostKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIBxAV6tWpH5lLMHvSYxYFyLcrO6y4sNuO5DhnqkB9y9P"
)

var labMachines = []practice.Machine{{Name: "box", IP: "10.77.0.10"}, {Name: "datasrv", IP: "10.77.0.11"}}

func hostKeys(keys map[string]string) *stacktest.Fake {
	return &stacktest.Fake{ExecFunc: func(container string, o stack.ExecOpts) (int, error) {
		key, ok := keys[container]
		if !ok || len(o.Cmd) != 2 || o.Cmd[0] != "cat" || o.Cmd[1] != "/opt/rq/ssh_host_ed25519_key.pub" {
			return 1, nil
		}
		_, err := io.WriteString(o.Stdout, key+" root@host\n")
		return 0, err
	}}
}

func TestKnownHostsHasBracketedHostAndPortForTheNameAndTheAddress(t *testing.T) {
	s, dir := labStack(t, hostKeys(map[string]string{"quest-box": boxHostKey, "quest-datasrv": peerHostKey}))

	if err := s.KnownHosts(context.Background(), labMachines); err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(dir, "known_hosts")
	want := "[box]:2222,[10.77.0.10]:2222 " + boxHostKey + "\n" +
		"[datasrv]:2222,[10.77.0.11]:2222 " + peerHostKey + "\n"
	if got := read(t, file); got != want {
		t.Errorf("known_hosts\n got %q\nwant %q", got, want)
	}
	if got := mode(t, file); got != 0o644 {
		t.Errorf("mode %04o, want 0644", got)
	}
	check, err := knownhosts.New(file)
	if err != nil {
		t.Fatal(err)
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(boxHostKey))
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"box:2222", "10.77.0.10:2222"} {
		if err := check(host, &net.TCPAddr{IP: net.ParseIP("10.77.0.10"), Port: 2222}, key); err != nil {
			t.Errorf("%s is not trusted: %v", host, err)
		}
	}
}

func TestKnownHostsKeepsTheOldFileWhenAMachineCannotBeRead(t *testing.T) {
	fake := hostKeys(map[string]string{"quest-box": boxHostKey, "quest-datasrv": peerHostKey})
	s, dir := labStack(t, fake)
	if err := s.KnownHosts(context.Background(), labMachines); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "known_hosts")
	old := read(t, file)

	daemonDown := errors.New("docker exec failed: no such container")
	for name, exec := range map[string]func(string, stack.ExecOpts) (int, error){
		"cat fails": hostKeys(map[string]string{"quest-box": peerHostKey}).ExecFunc,
		"not a key": hostKeys(map[string]string{"quest-box": peerHostKey, "quest-datasrv": "garbage"}).ExecFunc,
		"docker fails": func(container string, o stack.ExecOpts) (int, error) {
			if container == "quest-datasrv" {
				return 0, daemonDown
			}
			return hostKeys(map[string]string{"quest-box": peerHostKey}).ExecFunc(container, o)
		},
	} {
		fake.ExecFunc = exec

		err := s.KnownHosts(context.Background(), labMachines)

		if err == nil || !strings.Contains(err.Error(), "datasrv") {
			t.Errorf("%s: want an error naming datasrv, got %v", name, err)
		}
		if got := read(t, file); got != old {
			t.Errorf("%s: known_hosts changed to %q", name, got)
		}
	}
}
