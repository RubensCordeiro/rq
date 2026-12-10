package main

import (
	"context"
	"strings"
	"time"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

const (
	codeStageKilled = "rq.error.stage_killed"
	killWait        = 30 * time.Second
	testerPrefix    = "rq-run-"
)

func removeStaleTesters(ctx context.Context, eng stack.Engine, p stack.Project) error {
	containers, err := eng.Ps(ctx, p)
	if err != nil {
		return err
	}
	for _, c := range containers {
		if strings.HasPrefix(c.Name, testerPrefix) {
			if err := eng.Kill(ctx, c.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

// Killing the docker client leaves its container running, so a Tester is stopped by name.
func runTester(ctx context.Context, env Env, eng stack.Engine, p stack.Project, o stack.RunOpts, hardStop time.Duration) (exit int, overTime bool, err error) {
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		exit, err = eng.Run(runCtx, p, o)
	}()
	select {
	case <-done:
		if ctx.Err() == nil {
			return exit, false, err
		}
	case <-env.after(hardStop):
	case <-ctx.Done():
	}
	killErr := killTester(ctx, eng, o.Name)
	cancel()
	<-done
	if ctx.Err() != nil {
		return 0, false, ctx.Err()
	}
	return 0, true, killErr
}

func killTester(ctx context.Context, eng stack.Engine, name string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), killWait)
	defer cancel()
	return eng.Kill(ctx, name)
}

func killedMessage() string {
	msg, err := results.Render(results.Catalog{}, codeStageKilled, nil, "en")
	if err != nil {
		return codeStageKilled
	}
	return msg
}

func addKilledRequirement(stages []results.PartStage) {
	for i, s := range stages {
		if stageID.MatchString(s.ID) {
			stages[i].Requirements = []results.PartRequirement{{Requirement: results.Requirement{
				ID: s.ID + ".R0", Status: results.Error, Code: codeStageKilled, Message: killedMessage(),
			}}}
		}
	}
}
