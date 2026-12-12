package core

import (
	"context"
	"sync"

	"github.com/RubensCordeiro/rq/rqkit/results"
)

type Fault struct {
	Msg    Message
	Params P
	Detail []string
}

type StartupFunc func(ctx context.Context, env map[string]string) ([]results.Fake, *Fault)

var (
	startupMu    sync.Mutex
	startupFuncs []StartupFunc
)

func RegisterStartup(f StartupFunc) {
	startupMu.Lock()
	defer startupMu.Unlock()
	startupFuncs = append(startupFuncs, f)
}

func runStartup(cfg Config, m Manifest, sc *scope) *Fault {
	startupMu.Lock()
	funcs := append([]StartupFunc(nil), startupFuncs...)
	startupMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), min(DefaultTimeout, runBudgetLeft(m, cfg.Env)))
	defer cancel()
	for _, f := range funcs {
		fakes, fault := f(ctx, cfg.Env)
		sc.fakes = append(sc.fakes, fakes...)
		if fault != nil {
			return fault
		}
	}
	return nil
}

func startupStages(cfg Config, head Stage, rest []string, byID map[string]Stage, fault *Fault) []results.PartStage {
	if len(head.Requirements) == 0 {
		return nil
	}
	ps := results.PartStage{ID: head.ID, Title: head.Title, Status: results.Error, Requirements: []results.PartRequirement{}}
	for i, r := range head.Requirements {
		if i > 0 {
			pr := results.PartRequirement{Requirement: results.Requirement{ID: r.ID, Status: results.NotRun}, Title: r.Title}
			apply(&pr, cfg, cfg.Builtins.NotRunEarlier, nil)
			ps.Requirements = append(ps.Requirements, pr)
			continue
		}
		msg, params := fault.Msg, fault.Params
		if msg == nil {
			msg, params = cfg.Builtins.TesterPanic, P{"req": r.ID}
		}
		pr := results.PartRequirement{Requirement: results.Requirement{ID: r.ID, Status: results.Error}, Title: r.Title, Detail: fault.Detail}
		apply(&pr, cfg, msg, params)
		ps.Requirements = append(ps.Requirements, pr)
	}
	stages := []results.PartStage{ps}
	for _, id := range rest {
		stages = append(stages, skipped(cfg, byID[id], cfg.Builtins.NotRunEarlier))
	}
	return stages
}
