package stack

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"

	"golang.org/x/crypto/ssh"

	"github.com/RubensCordeiro/rq/internal/fsx"
	"github.com/RubensCordeiro/rq/internal/practice"
)

const (
	doorPort        = "2222"
	hostKeyFile     = "/opt/rq/ssh_host_ed25519_key.pub"
	containerPrefix = "quest-"
)

func (s Stack) KnownHosts(ctx context.Context, machines []practice.Machine) error {
	if err := s.ownKeysDir(); err != nil {
		return err
	}
	var file bytes.Buffer
	for _, m := range machines {
		key, err := s.hostKey(ctx, m.Name)
		if err != nil {
			return fmt.Errorf("cannot read the host key of %s: %w", m.Name, err)
		}
		fmt.Fprintf(&file, "[%s]:%s,[%s]:%s %s", m.Name, doorPort, m.IP, doorPort, ssh.MarshalAuthorizedKey(key))
	}
	return fsx.WriteAtomic(filepath.Join(s.keysDir(), "known_hosts"), file.Bytes(), 0o644)
}

func (s Stack) hostKey(ctx context.Context, machine string) (ssh.PublicKey, error) {
	var out, errOut bytes.Buffer
	exit, err := s.engine.Exec(ctx, containerPrefix+machine, ExecOpts{Cmd: []string{"cat", hostKeyFile}, Stdout: &out, Stderr: &errOut})
	if err != nil {
		return nil, err
	}
	if exit != 0 {
		return nil, fmt.Errorf("cat %s failed (exit %d): %s", hostKeyFile, exit, lastLine(errOut.String()))
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey(out.Bytes())
	return key, err
}
