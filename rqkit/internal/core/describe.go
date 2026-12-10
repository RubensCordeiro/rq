package core

import (
	"fmt"
	"os"
	"slices"

	"github.com/RubensCordeiro/rq/rqkit/results"
)

type describedRequirement struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	TimeoutMs int64  `json:"timeout_ms"`
	Timing    bool   `json:"timing"`
	Soft      bool   `json:"soft"`
}

type describedStage struct {
	ID           string                 `json:"id"`
	Title        string                 `json:"title"`
	BudgetMs     int64                  `json:"budget_ms"`
	Requirements []describedRequirement `json:"requirements"`
}

type description struct {
	RunBudgetMs int64            `json:"run_budget_ms"`
	Stages      []describedStage `json:"stages"`
	AntiCheat   []describedStage `json:"anti_cheat"`
	Extensions  []describedStage `json:"extensions"`
}

func describe(cfg Config, m Manifest) description {
	return description{
		RunBudgetMs: m.RunBudget().Milliseconds(),
		Stages:      describeStages(m, cfg.Stages),
		AntiCheat:   describeStages(m, cfg.AntiCheat),
		Extensions:  describeStages(m, cfg.Extensions),
	}
}

func describeStages(m Manifest, stages []Stage) []describedStage {
	out := []describedStage{}
	for _, s := range stages {
		ds := describedStage{ID: s.ID, Title: s.Title, BudgetMs: stageBudget(m, s).Milliseconds(), Requirements: []describedRequirement{}}
		for _, r := range s.Requirements {
			ds.Requirements = append(ds.Requirements, describedRequirement{ID: r.ID, Title: r.Title, TimeoutMs: timeoutOf(r).Milliseconds(), Timing: r.Timing, Soft: r.Soft})
		}
		out = append(out, ds)
	}
	return out
}

func catalogOf(cfg Config, m Manifest) results.Catalog {
	c := results.Catalog{Challenge: m.ID, Messages: map[string]results.CatalogEntry{}, Titles: map[string]string{}}
	for _, msg := range cfg.Messages {
		c.Messages[msg.Code()] = msg.Entry()
	}
	for _, s := range slices.Concat(cfg.Stages, cfg.Extensions) {
		c.Titles[s.ID] = s.Title
		for _, r := range s.Requirements {
			c.Titles[r.ID] = r.Title
		}
	}
	return c
}

func printJSON(v any) int {
	b, err := results.Marshal(v)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if _, err := os.Stdout.Write(b); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	return 0
}
