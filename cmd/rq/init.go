package main

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

const defaultLang = "python-fastapi"

//go:embed assets/ruff.toml
var ruffToml []byte

const gitignore = ".rq/*\n!.rq/manifest.json\n!.rq/briefs/\n"

var initCommand = command{
	name:    "init",
	summary: "make a Practice repo (rq init [dir], --lang python-fastapi)",
	flags: func(fs *flag.FlagSet, a *Args) {
		fs.StringVar(&a.Lang, "lang", defaultLang, "")
	},
	run: runInit,
}

type manifestFile struct {
	Path   string `json:"path"`
	Sha256 string `json:"sha256"`
	Owner  string `json:"owner"`
}

type practiceConfig struct {
	Schema       int    `yaml:"schema"`
	PlayLanguage string `yaml:"play_language"`
	UILanguage   string `yaml:"ui_language"`
}

type written struct {
	path    string
	content []byte
	dir     bool
}

func fault(err error) error {
	return &ExitError{Code: exitFault, Msg: err.Error(), Err: err}
}

type manifest struct {
	Schema int            `json:"schema"`
	Files  []manifestFile `json:"files"`
}

func runGit(ctx context.Context, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		return &ExitError{Code: exitFault, Msg: fmt.Sprintf("git %s failed: %s", strings.Join(args, " "), strings.TrimSpace(string(out))), Err: err}
	}
	return nil
}

func runInit(ctx context.Context, env Env, args Args) (Report, error) {
	lang := args.Lang
	if lang != defaultLang {
		return Report{}, playerError("unknown play language %q. v1 supports only %s", lang, defaultLang)
	}
	if len(args.Pos) > 1 {
		return Report{}, playerError("rq init takes at most one folder")
	}
	dir := env.Cwd
	if len(args.Pos) == 1 {
		dir = args.Pos[0]
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(env.Cwd, dir)
		}
	}
	dir = filepath.Clean(dir)
	if _, err := os.Stat(filepath.Join(dir, "rq.yml")); err == nil {
		return Report{}, playerError("already a Practice repo: %s", filepath.Join(dir, "rq.yml"))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Report{}, playerError("cannot make %s: %v", dir, err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		git := env.Git
		if git == nil {
			git = runGit
		}
		if err := git(ctx, dir, "init"); err != nil {
			return Report{}, err
		}
	}

	sum := sha256.Sum256(ruffToml)
	man, err := json.MarshalIndent(manifest{Schema: 1, Files: []manifestFile{
		{Path: "ruff.toml", Sha256: hex.EncodeToString(sum[:]), Owner: "managed"},
	}}, "", "  ")
	if err != nil {
		return Report{}, fault(err)
	}
	cfg, err := yaml.Marshal(practiceConfig{Schema: 1, PlayLanguage: lang, UILanguage: "en"})
	if err != nil {
		return Report{}, fault(err)
	}
	writes := []written{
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
			return Report{}, fault(fmt.Errorf("cannot write %s: %w", w.path, err))
		}
	}

	var text strings.Builder
	fmt.Fprintf(&text, "Practice repo ready in %s\n", dir)
	for _, f := range files {
		fmt.Fprintf(&text, "  wrote %s\n", f)
	}
	text.WriteString("\n")

	fields := map[string]any{"dir": dir, "files": files}
	doctor, derr := runDoctor(ctx, env, Args{})
	if derr != nil {
		fields["doctor"] = map[string]any{"error": errorText(derr)}
		fmt.Fprintf(&text, "doctor could not run: %s\n", errorText(derr))
	} else {
		d := map[string]any{"exit": doctor.Exit}
		for k, v := range doctor.Fields {
			d[k] = v
		}
		fields["doctor"] = d
		text.WriteString(doctor.Text)
	}
	return Report{Text: text.String(), Fields: fields}, nil
}
