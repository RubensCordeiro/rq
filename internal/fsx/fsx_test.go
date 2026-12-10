package fsx

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteAtomicWritesTheBytesWithTheModeAndLeavesNoTempFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.json")
	if err := WriteAtomic(file, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteAtomic(file, []byte("two"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(file)
	info, _ := os.Stat(file)
	entries, _ := os.ReadDir(dir)
	if string(got) != "two" || info.Mode().Perm() != 0o600 || len(entries) != 1 {
		t.Fatalf("got %q mode %v entries %d", got, info.Mode(), len(entries))
	}
}
