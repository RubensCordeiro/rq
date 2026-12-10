package core

import (
	"fmt"
	"os"

	"github.com/RubensCordeiro/rq/rqkit/results"
)

type describedRequirement struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	TimeoutMs int64  `json:"timeout_ms"`
}

type describedStage struct {
	ID           string                 `json:"id"`
	Title        string                 `json:"title"`
	Requirements []describedRequirement `json:"requirements"`
}

type description struct {
	Stages []describedStage `json:"stages"`
}

func describe(cfg Config) description {
	d := description{Stages: []describedStage{}}
	for _, s := range cfg.Stages {
		ds := describedStage{ID: s.ID, Title: s.Title, Requirements: []describedRequirement{}}
		for _, r := range s.Requirements {
			ds.Requirements = append(ds.Requirements, describedRequirement{ID: r.ID, Title: r.Title, TimeoutMs: timeoutOf(r).Milliseconds()})
		}
		d.Stages = append(d.Stages, ds)
	}
	return d
}

func catalogOf(cfg Config, m Manifest) results.Catalog {
	c := results.Catalog{Challenge: m.ID, Messages: map[string]results.CatalogEntry{}, Titles: map[string]string{}}
	for _, msg := range cfg.Messages {
		c.Messages[msg.Code()] = msg.Entry()
	}
	for _, s := range cfg.Stages {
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
