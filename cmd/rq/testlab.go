package main

import (
	"context"
	"fmt"
	"slices"

	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack"
)

type labRun struct {
	stack  stack.Stack
	justUp bool
	keep   bool
	oom    []oomJSON
}

type oomJSON struct {
	Service string `json:"service"`
	Limit   string `json:"limit"`
}

// A memory check that cannot be made says nothing: it must never change how a run ends.
func (l *labRun) reportOOM(ctx context.Context, env Env, eng stack.Engine, q questStack) {
	containers, err := eng.Ps(ctx, q.profiles())
	if err != nil {
		return
	}
	for _, m := range q.machines {
		if slices.ContainsFunc(l.oom, func(o oomJSON) bool { return o.Service == m.Name }) {
			continue
		}
		for _, c := range containers {
			if c.Service != m.Name {
				continue
			}
			if info, err := eng.Inspect(ctx, c.Name); err == nil && info.OOMKilled {
				fmt.Fprintf(env.Progress(), "%s ran out of memory (limit %s). Your program used more than it may.\n", m.Name, m.Mem)
				l.oom = append(l.oom, oomJSON{Service: m.Name, Limit: m.Mem})
			}
		}
	}
}

func startLab(ctx context.Context, env Env, eng stack.Engine, q questStack, keep bool) (*labRun, error) {
	l := &labRun{stack: newStack(env, eng, q), keep: keep}
	// The reset recreates the machines, which forgets a kill from the Player's own shell.
	l.reportOOM(ctx, env, eng, q)
	ready, none, err := l.stack.Running(ctx, q.profiles())
	if err != nil || ready {
		return l, err
	}
	fmt.Fprintln(env.Progress(), "Starting the lab...")
	if err := l.stack.UpLab(ctx, q.profiles(), 0); err != nil {
		return nil, err
	}
	// A plain up keeps what is left in stopped or unhealthy machines, so only a fresh lab may skip the reset.
	l.justUp = none || keep
	return l, nil
}

func (l *labRun) prepare(ctx context.Context, env Env, q questStack, stage string) (testerSetup, error) {
	switch {
	case l.justUp:
		l.justUp = false
		if err := l.stack.Offline(ctx, q.profiles()); err != nil {
			return testerSetup{}, err
		}
	case l.keep:
	default:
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
