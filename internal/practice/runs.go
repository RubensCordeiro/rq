package practice

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/RubensCordeiro/rq/internal/fsx"
)

func (r Repo) RunDir(nonce string) string { return filepath.Join(r.Dir, ".rq", "run", nonce) }

func (r Repo) NewRunDir(nonce string) (string, error) {
	dir := r.RunDir(nonce)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("cannot create %s: %v", dir, err)
	}
	return dir, nil
}

func (r Repo) RunResults(nonce string) string { return filepath.Join(r.RunDir(nonce), "results.json") }

func (r Repo) outboxDir() string { return filepath.Join(r.Dir, ".rq", "outbox") }

func (r Repo) OutboxFile(nonce string) string { return filepath.Join(r.outboxDir(), nonce+".json") }

func (r Repo) rejectedDir() string { return filepath.Join(r.outboxDir(), "rejected") }

func (r Repo) RejectedFile(nonce string) string {
	return filepath.Join(r.rejectedDir(), nonce+".json")
}

func (r Repo) rejectedReason(nonce string) string {
	return filepath.Join(r.rejectedDir(), nonce+".reason.txt")
}

func (r Repo) Reject(nonce, reason string) error {
	if err := os.MkdirAll(r.rejectedDir(), 0o755); err != nil {
		return fmt.Errorf("cannot create %s: %v", r.rejectedDir(), err)
	}
	if err := fsx.WriteAtomic(r.rejectedReason(nonce), []byte(reason), 0o644); err != nil {
		return fmt.Errorf("cannot write the reason: %v", err)
	}
	if err := os.Rename(r.OutboxFile(nonce), r.RejectedFile(nonce)); err != nil {
		return fmt.Errorf("cannot move the refused result: %v", err)
	}
	return nil
}

func (r Repo) DropRejected(nonce string) error {
	for _, p := range []string{r.RejectedFile(nonce), r.rejectedReason(nonce)} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (r Repo) Outbox() []string {
	files, _ := filepath.Glob(filepath.Join(r.outboxDir(), "*.json"))
	return files
}

const OutboxLimit = 50

var ErrOutboxFull = errors.New("the outbox is full")

func (r Repo) Enqueue(nonce string, data []byte) (string, error) {
	if nonce == "" || nonce != filepath.Base(nonce) {
		return "", fmt.Errorf("no usable nonce %q", nonce)
	}
	dest := r.OutboxFile(nonce)
	if _, err := os.Stat(dest); errors.Is(err, os.ErrNotExist) && len(r.Outbox()) >= OutboxLimit {
		return "", ErrOutboxFull
	}
	if err := os.MkdirAll(r.outboxDir(), 0o755); err != nil {
		return "", fmt.Errorf("cannot create the outbox: %v", err)
	}
	if err := fsx.WriteAtomic(dest, data, 0o644); err != nil {
		return "", fmt.Errorf("cannot write the outbox: %v", err)
	}
	return dest, nil
}
