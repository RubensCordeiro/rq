package main

import (
	"context"
	"flag"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/RubensCordeiro/rq/internal/practice"
)

const defaultLang = "python-fastapi"

var initCommand = command{
	name:    "init",
	summary: "make a Practice repo (rq init [dir], --lang python-fastapi)",
	flags: func(fs *flag.FlagSet, a *Args) {
		fs.StringVar(&a.Lang, "lang", defaultLang, "")
	},
	run: runInit,
}

func fault(err error) error {
	return &ExitError{Code: exitFault, Msg: err.Error(), Err: err}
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
	git := env.Git
	if git == nil {
		git = runGit
	}
	_, files, err := practice.Init(dir, lang, func(dir string) error { return git(ctx, dir, "init") })
	if err != nil {
		return Report{}, err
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
