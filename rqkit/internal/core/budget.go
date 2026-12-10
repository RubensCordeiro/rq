package core

import (
	"cmp"
	"strconv"
	"time"

	"github.com/RubensCordeiro/rq/rqkit/results"
)

func stageBudget(m Manifest, s Stage) time.Duration {
	def := 60 * time.Second
	if m.Kind == "boss" {
		def = 90 * time.Second
	}
	return cmp.Or(s.Budget, time.Duration(m.Budgets.StageS)*time.Second, def)
}

func runBudget(m Manifest) time.Duration {
	def := 120 * time.Second
	if m.Kind == "boss" {
		def = 300 * time.Second
	}
	return cmp.Or(time.Duration(m.Budgets.RunS)*time.Second, def)
}

func runBudgetLeft(m Manifest, env map[string]string) time.Duration {
	if ms, err := strconv.ParseInt(env["RQ_BUDGET_MS"], 10, 64); err == nil {
		return time.Duration(ms) * time.Millisecond
	}
	return runBudget(m)
}

func notRun(cfg Config, r Requirement) results.PartRequirement {
	pr := results.PartRequirement{Requirement: results.Requirement{ID: r.ID, Status: results.NotRun}, Title: r.Title}
	apply(&pr, cfg, cfg.Builtins.NotRunBudget, nil)
	return pr
}

func checkTime(stages []results.PartStage) int64 {
	var ms int64
	for _, s := range stages {
		for _, r := range s.Requirements {
			ms += r.DurationMs
		}
	}
	return ms
}
