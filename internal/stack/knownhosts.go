package stack

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/RubensCordeiro/rq/internal/fsx"
)

const (
	doorPort        = 2222
	hostKeyFile     = "/opt/rq/ssh_host_ed25519_key.pub"
	containerPrefix = "quest-"
)

func (s Stack) KnownHosts(ctx context.Context) error {
	machines, _, err := s.doors()
	if err != nil {
		return err
	}
	if err := s.ownKeysDir(); err != nil {
		return err
	}
	var file bytes.Buffer
	for _, m := range machines {
		key, err := s.hostKey(ctx, m.Name)
		if err != nil {
			return fmt.Errorf("cannot read the host key of %s: %w", m.Name, err)
		}
		hosts := []string{m.Name}
		if m.IP != "" {
			hosts = append(hosts, m.IP)
		}
		for _, network := range slices.Sorted(maps.Keys(m.Also)) {
			hosts = append(hosts, m.Also[network])
		}
		for i, h := range hosts {
			hosts[i] = fmt.Sprintf("[%s]:%d", h, doorPort)
		}
		fmt.Fprintf(&file, "%s %s", strings.Join(hosts, ","), ssh.MarshalAuthorizedKey(key))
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
