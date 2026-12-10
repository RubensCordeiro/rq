package stack

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/RubensCordeiro/rq/internal/fsx"
	"github.com/RubensCordeiro/rq/internal/practice"
)

type Stack struct {
	UID, GID    int
	ResetBudget time.Duration
	Removed     func(project string)

	engine Engine
	repo   practice.Repo
	quest  practice.Quest
}

func NewStack(engine Engine, repo practice.Repo, quest practice.Quest) Stack {
	return Stack{UID: os.Getuid(), GID: os.Getgid(), ResetBudget: resetBudget, Removed: func(string) {}, engine: engine, repo: repo, quest: quest}
}

func (s Stack) keysDir() string { return filepath.Join(s.repo.Dir, ".rq", "keys", s.quest.Folder) }

func (s Stack) Keys() (string, error) {
	dir := s.keysDir()
	if err := s.ownKeysDir(); err != nil {
		return "", err
	}
	signer, err := loadOrMakeKey(filepath.Join(dir, "tester"))
	if err != nil {
		return "", err
	}
	line := ssh.MarshalAuthorizedKey(signer.PublicKey())
	if err := writeIfChanged(filepath.Join(dir, "tester.pub"), line, 0o644); err != nil {
		return "", err
	}
	return string(line), nil
}

func (s Stack) ownKeysDir() error {
	dir := s.keysDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("cannot create %s: %w", dir, err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink, delete it and try again", dir)
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || int(stat.Uid) != s.UID {
		return fmt.Errorf("%s is owned by another user, delete it and try again", dir)
	}
	return os.Chmod(dir, 0o700)
}

func loadOrMakeKey(file string) (ssh.Signer, error) {
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		if data, err = newPrivateKey(); err == nil {
			err = fsx.WriteAtomic(file, data, 0o600)
		}
	} else if err == nil {
		err = os.Chmod(file, 0o600)
	}
	if err != nil {
		return nil, err
	}
	signer, err := ssh.ParsePrivateKey(data)
	if err != nil {
		return nil, fmt.Errorf("%s is not a private key, delete it and try again: %w", file, err)
	}
	return signer, nil
}

func newPrivateKey() ([]byte, error) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(block), nil
}

// A running machine mounts the file itself, so replace it only when the content differs.
func writeIfChanged(file string, data []byte, mode os.FileMode) error {
	if old, err := os.ReadFile(file); err == nil && bytes.Equal(old, data) {
		return os.Chmod(file, mode)
	}
	return fsx.WriteAtomic(file, data, mode)
}
