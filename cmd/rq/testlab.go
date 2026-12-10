package main

import (
	"context"
	"fmt"

	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack"
)

type labRun struct {
	stack  stack.Stack
	justUp bool
}

func startLab(ctx context.Context, env Env, eng stack.Engine, q questStack) (*labRun, error) {
	l := &labRun{stack: stack.NewStack(eng, env.Repo, q.quest)}
	if env.ResetBudget > 0 {
		l.stack.ResetBudget = env.ResetBudget
	}
	ready, none, err := l.stack.Running(ctx, q.profiles())
	if err != nil || ready {
		return l, err
	}
	fmt.Fprintln(env.Progress(), "Starting the lab...")
	if err := l.stack.UpLab(ctx, q.profiles(), 0); err != nil {
		return nil, err
	}
	// A plain up keeps what is left in stopped or unhealthy machines, so only a fresh lab may skip the reset.
	l.justUp = none
	return l, nil
}

func (l *labRun) prepare(ctx context.Context, env Env, q questStack, stage string) (testerSetup, error) {
	if l.justUp {
		l.justUp = false
		if err := l.stack.Offline(ctx, q.profiles()); err != nil {
			return testerSetup{}, err
		}
	} else {
		fmt.Fprintf(env.Progress(), "Resetting the lab for Stage %s...\n", stage)
		if err := l.stack.Reset(ctx, q.profiles()); err != nil {
			return testerSetup{}, err
		}
	}
	exec, err := l.stack.ExecEnv()
	if err != nil {
		return testerSetup{}, err
	}
	p := q.profiles("test")
	if p.Env, err = l.stack.ComposeEnv(); err != nil {
		return testerSetup{}, err
	}
	return testerSetup{
		project: p,
		env:     map[string]string{"RQ_SANDBOX": "lab", "RQ_EXEC": exec},
		repo:    q.quest.Dir,
		image:   "fixture-lab-tester-image",
	}, nil
}

func machineFields(machines []practice.Machine) []map[string]any {
	out := []map[string]any{}
	for _, m := range machines {
		out = append(out, map[string]any{"name": m.Name, "address": m.IP})
	}
	return out
}
