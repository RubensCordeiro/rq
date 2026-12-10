package practice

import (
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

func (r Repo) Outbox() []string {
	files, _ := filepath.Glob(filepath.Join(r.outboxDir(), "*.json"))
	return files
}

func (r Repo) Enqueue(nonce string, data []byte) (string, error) {
	if nonce == "" || nonce != filepath.Base(nonce) {
		return "", fmt.Errorf("no usable nonce %q", nonce)
	}
	dest := r.OutboxFile(nonce)
	if err := os.MkdirAll(r.outboxDir(), 0o755); err != nil {
		return "", fmt.Errorf("cannot create the outbox: %v", err)
	}
	if err := fsx.WriteAtomic(dest, data, 0o644); err != nil {
		return "", fmt.Errorf("cannot write the outbox: %v", err)
	}
	return dest, nil
}
