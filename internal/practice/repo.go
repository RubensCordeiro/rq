package practice

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"go.yaml.in/yaml/v3"
)

//go:embed assets/ruff.toml
var ruffToml []byte

const gitignore = ".rq/*\n!.rq/manifest.json\n!.rq/briefs/\n"

type PlayerError struct{ Msg string }

func (e *PlayerError) Error() string { return e.Msg }

func playerError(format string, args ...any) error {
	return &PlayerError{Msg: fmt.Sprintf(format, args...)}
}

type Repo struct{ Dir string }

func Find(cwd, flagValue string) (Repo, error) {
	if flagValue != "" {
		abs, err := filepath.Abs(flagValue)
		if err != nil {
			return Repo{}, playerError("bad --repo: %v", err)
		}
		return Repo{Dir: abs}, nil
	}
	dir := cwd
	for {
		if info, err := os.Stat(filepath.Join(dir, "rq.yml")); err == nil && !info.IsDir() {
			return Repo{Dir: dir}, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return Repo{}, playerError("not in a Practice repo, run rq init")
		}
		dir = parent
	}
}

type config struct {
	Schema       int    `yaml:"schema"`
	PlayLanguage string `yaml:"play_language"`
	UILanguage   string `yaml:"ui_language"`
}

func Init(dir, lang string, gitInit func(dir string) error) (Repo, []string, error) {
	if _, err := os.Stat(filepath.Join(dir, "rq.yml")); err == nil {
		return Repo{}, nil, playerError("already a Practice repo: %s", filepath.Join(dir, "rq.yml"))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Repo{}, nil, playerError("cannot make %s: %v", dir, err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		if err := gitInit(dir); err != nil {
			return Repo{}, nil, err
		}
	}

	sum := sha256.Sum256(ruffToml)
	man, err := json.MarshalIndent(manifest{Schema: 1, Files: []ManifestFile{
		{Path: "ruff.toml", SHA256: hex.EncodeToString(sum[:]), Owner: OwnerManaged},
	}}, "", "  ")
	if err != nil {
		return Repo{}, nil, err
	}
	cfg, err := yaml.Marshal(config{Schema: 1, PlayLanguage: lang, UILanguage: "en"})
	if err != nil {
		return Repo{}, nil, err
	}
	writes := []struct {
		path    string
		content []byte
		dir     bool
	}{
		{path: ".rq/manifest.json", content: append(man, '\n')},
		{path: ".gitignore", content: []byte(gitignore)},
		{path: "ruff.toml", content: ruffToml},
		{path: "quests/", dir: true},
		{path: "rq.yml", content: cfg},
	}
	files := make([]string, len(writes))
	for i, w := range writes {
		files[i] = w.path
		full := filepath.Join(dir, w.path)
		if w.dir {
			err = os.MkdirAll(full, 0o755)
		} else if err = os.MkdirAll(filepath.Dir(full), 0o755); err == nil {
			err = os.WriteFile(full, w.content, 0o644)
		}
		if err != nil {
			return Repo{}, nil, fmt.Errorf("cannot write %s: %w", w.path, err)
		}
	}
	return Repo{Dir: dir}, files, nil
}

func (r Repo) PlayLanguage() (string, error) {
	data, err := os.ReadFile(filepath.Join(r.Dir, "rq.yml"))
	if err != nil {
		return "", playerError("cannot read rq.yml: %v", err)
	}
	var cfg config
	if err := yaml.Unmarshal(data, &cfg); err != nil || cfg.PlayLanguage == "" {
		return "", playerError("rq.yml has no play_language")
	}
	return cfg.PlayLanguage, nil
}

func (r Repo) StagingDir() string { return filepath.Join(r.Dir, ".rq", "staging") }

func (r Repo) Lock(pid int) (func(), error) {
	path := filepath.Join(r.Dir, ".rq", "lock")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("cannot create %s: %v", filepath.Dir(path), err)
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, fmt.Errorf("cannot open %s: %v", path, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		holder := readPid(f)
		_ = f.Close()
		if holder == "" {
			return nil, playerError("another rq command is running")
		}
		return nil, playerError("another rq command is running (pid %s)", holder)
	}
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(strconv.Itoa(pid)+"\n"), 0)
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

func readPid(f *os.File) string {
	// the holder writes its pid just after taking the lock, so the file can be briefly empty
	for range 20 {
		buf := make([]byte, 32)
		n, _ := f.ReadAt(buf, 0)
		if s := strings.TrimSpace(string(buf[:n])); s != "" {
			return s
		}
		time.Sleep(10 * time.Millisecond)
	}
	return ""
}
