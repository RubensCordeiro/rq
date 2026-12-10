package main

import (
	"context"
	"flag"
	"slices"

	"github.com/RubensCordeiro/rq/internal/stack"
)

var boxCommand = command{
	name:      "box",
	summary:   "open a shell in the lab box (rq box [--as root])",
	needsRepo: true,
	flags:     func(fs *flag.FlagSet, a *Args) { fs.StringVar(&a.As, "as", "player", "") },
	run:       runBox,
}

func runBox(ctx context.Context, env Env, args Args) (Report, error) {
	if len(args.Pos) != 0 {
		return Report{}, playerError("usage: rq box [--as root]")
	}
	if args.As != "player" && args.As != "root" {
		return Report{}, playerError("--as %q: only player and root are allowed", args.As)
	}
	eng, err := checkBox(ctx, env, args)
	if err != nil {
		return Report{}, err
	}
	exit, err := eng.Exec(ctx, "quest-box", stack.ExecOpts{
		User:    args.As,
		Workdir: "/work",
		Cmd:     []string{"bash", "-l"},
		Stdin:   env.Stdin,
		TTY:     env.StdinTTY,
		Stdout:  env.Stdout,
		Stderr:  env.Stderr,
	})
	return Report{Exit: exit}, err
}

// The lock covers only the checks: held for the whole shell, it would block rq test in a second terminal.
func checkBox(ctx context.Context, env Env, args Args) (stack.Engine, error) {
	release, err := env.Repo.Lock(env.Pid)
	if err != nil {
		return nil, err
	}
	defer release()
	q, err := loadQuestStack(env, args)
	if err != nil {
		return nil, err
	}
	if len(q.machines) == 0 {
		return nil, playerError("This Quest has no box.")
	}
	eng, err := readyEngine(ctx, env)
	if err != nil {
		return nil, err
	}
	containers, err := eng.Ps(ctx, q.profiles())
	if err != nil {
		return nil, err
	}
	running := func(c stack.Container) bool { return c.Service == "box" && c.State == "running" }
	if !slices.ContainsFunc(containers, running) {
		return nil, playerError("The box is not running. Run rq sandbox up.")
	}
	return eng, nil
}
