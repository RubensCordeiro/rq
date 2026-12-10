package rqfiles

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/internal/core"
)

const (
	channel = "files"
	maxSize = 4 << 20
)

func Read(t *rqkit.T, path string) []byte {
	defer core.Enter(t, channel, core.Player)()
	file := open(t, path)
	defer func() { _ = file.Close() }()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		t.Fail(rqkit.MsgFilesNotAFile, rqkit.P{"file": short(path)})
	}
	b, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if err != nil {
		failMissing(t, path)
	}
	if len(b) > maxSize {
		t.Fail(rqkit.MsgFilesTooLarge, rqkit.P{"file": short(path), "limit": maxSize})
	}
	return b
}

func open(t *rqkit.T, path string) *os.File {
	dir, rel, err := resolve(t, path)
	if err != nil {
		failMissing(t, path)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		failMissing(t, path)
	}
	defer func() { _ = root.Close() }()
	// O_NONBLOCK: opening a FIFO that has no writer would otherwise hang.
	file, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		failMissing(t, path)
	}
	return file
}

func failMissing(t *rqkit.T, path string) {
	t.Fail(rqkit.MsgFilesMissing, rqkit.P{"file": short(path)})
}

func Exists(t *rqkit.T, path string) bool {
	defer core.Enter(t, channel, core.Player)()
	_, _, err := resolve(t, path)
	return err == nil
}

func Glob(t *rqkit.T, pattern string) []string {
	defer core.Enter(t, channel, core.Player)()
	checkRelative(t, pattern)
	matches, err := fs.Glob(os.DirFS(repoDir(t)), pattern)
	if err != nil {
		misuse(t, "bad pattern %q: %v", pattern, err)
	}
	for _, m := range matches {
		_, _, _ = resolve(t, m)
	}
	slices.Sort(matches)
	return matches
}

func WriteData(t *rqkit.T, name string, data []byte) {
	defer core.Enter(t, channel, core.Player)()
	if strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		misuse(t, "the data file name %q must be a plain file name", name)
	}
	dir := core.Env(t, "RQ_DATA")
	if dir == "" {
		misuse(t, "RQ_DATA is not set")
	}
	// os.Root: the app shares this folder and could plant a symlink that leads out of it.
	root, err := os.OpenRoot(dir)
	if err == nil {
		err = root.WriteFile(name, data, 0o644)
		_ = root.Close()
	}
	if err != nil {
		misuse(t, "cannot write %q: %v", name, err)
	}
}

func resolve(t *rqkit.T, path string) (root, rel string, err error) {
	checkRelative(t, path)
	root, err = filepath.EvalSymlinks(repoDir(t))
	if err != nil {
		return "", "", err
	}
	target, err := filepath.EvalSymlinks(filepath.Join(root, path))
	if err != nil {
		return "", "", err
	}
	rel, err = filepath.Rel(root, target)
	if err != nil || !filepath.IsLocal(rel) {
		failOutside(t, path)
	}
	return root, rel, nil
}

func checkRelative(t *rqkit.T, path string) {
	if filepath.IsAbs(path) || slices.Contains(strings.Split(filepath.ToSlash(path), "/"), "..") {
		failOutside(t, path)
	}
}

func failOutside(t *rqkit.T, path string) {
	t.Fail(rqkit.MsgFilesOutsideRepo, rqkit.P{"file": short(path)})
}

func repoDir(t *rqkit.T) string {
	dir := core.Env(t, "RQ_REPO")
	if dir == "" {
		misuse(t, "RQ_REPO is not set")
	}
	return dir
}

// A longer id parameter would not render, and the Player's failure would become our error.
func short(s string) string {
	const limit, cut = 64, "..."
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	if len(s) <= limit {
		return s
	}
	from := len(s) - (limit - len(cut))
	for from < len(s) && !utf8.RuneStart(s[from]) {
		from++
	}
	return cut + s[from:]
}

func misuse(t *rqkit.T, format string, args ...any) {
	fmt.Fprintf(os.Stderr, "rqfiles: "+format+"\n", args...)
	core.ErrorPanic(t)
}
