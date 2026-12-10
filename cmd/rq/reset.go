package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
)

const resetWarning = "Reset recreates the lab machines: everything inside them is lost and open rq box shells will close."

var resetCommand = command{
	name:      "reset",
	summary:   "put the lab back to its starting state (--yes)",
	needsRepo: true,
	needsLock: true,
	flags: func(fs *flag.FlagSet, a *Args) {
		yesFlag(fs, a)
		unsafeFlag(fs, a)
	},
	run: runReset,
}

func yesFlag(fs *flag.FlagSet, a *Args) { fs.BoolVar(&a.Yes, "yes", false, "") }

func runReset(ctx context.Context, env Env, args Args) (Report, error) {
	if len(args.Pos) != 0 {
		return Report{}, playerError("usage: rq reset [--yes]")
	}
	if _, err := checkIntegrity(env, args); err != nil {
		return Report{}, err
	}
	q, err := loadQuestStack(env, args)
	if err != nil {
		return Report{}, err
	}
	return labReset(ctx, env, q, args)
}

func labReset(ctx context.Context, env Env, q questStack, args Args) (Report, error) {
	if len(q.machines) == 0 {
		return Report{}, playerError("reset is not built for this Quest kind yet")
	}
	if !args.Yes {
		if err := confirmReset(ctx, env); err != nil {
			return Report{}, err
		}
	}
	eng, err := readyEngine(ctx, env)
	if err != nil {
		return Report{}, err
	}
	warnLowMemory(ctx, env, eng, q.quest)
	s := newStack(env, eng, q)
	if err := s.MakeRoom(ctx, q.project.Name); err != nil {
		return Report{}, err
	}
	if err := s.Reset(ctx, q.profiles()); err != nil {
		return Report{}, err
	}
	return Report{Text: "The lab is reset. The box has no internet until the next rq sandbox up.\n" +
		"That up recreates the box, so work done in it after this reset is lost.", Fields: map[string]any{"project": q.project.Name}}, nil
}

func confirmReset(ctx context.Context, env Env) error {
	if !env.StdinTTY {
		return playerError("%s\nRun it again with --yes.", resetWarning)
	}
	answer, err := ask(ctx, env, resetWarning+"\nReset the lab? [y/N] ")
	if err != nil {
		return err
	}
	switch strings.ToLower(answer) {
	case "y", "yes":
		return nil
	}
	return playerError("nothing was reset")
}

func ask(ctx context.Context, env Env, question string) (string, error) {
	fmt.Fprint(env.Stderr, question)
	answer, err := readLine(ctx, env.Stdin)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("cannot read your answer: %w", err)
	}
	if answer == "" {
		return "", playerError("no answer; run it again with --yes")
	}
	return strings.TrimSpace(answer), nil
}

// A read from a terminal cannot be cancelled, so on Ctrl-C it is left behind.
func readLine(ctx context.Context, r io.Reader) (string, error) {
	type line struct {
		text string
		err  error
	}
	read := make(chan line, 1)
	go func() {
		text, err := bufio.NewReader(r).ReadString('\n')
		read <- line{text, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case l := <-read:
		return l.text, l.err
	}
}
