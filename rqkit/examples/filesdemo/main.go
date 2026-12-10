package main

import (
	_ "embed"
	"fmt"
	"os"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/rqfiles"
)

//go:embed challenge.yml
var manifest []byte

var tester = rqkit.Tester{
	Manifest: manifest,
	Stages: []rqkit.Stage{{
		ID:    "S1",
		Title: "Report",
		Requirements: []rqkit.Requirement{
			{ID: "S1.R1", Title: "REPORT.md has a Summary section", Check: func(t *rqkit.T) {
				rqfiles.Markdown(t, "REPORT.md").Section("Summary")
			}},
			{ID: "S1.R2", Title: "REPORT.md has a Notes section", Check: func(t *rqkit.T) {
				rqfiles.Markdown(t, "REPORT.md").Section("Notes")
			}},
		},
	}},
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: filesdemo <repo folder>")
		os.Exit(2)
	}
	os.Exit(run(os.Args[1]))
}

func run(repo string) int {
	out, err := os.MkdirTemp("", "filesdemo")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	defer func() { _ = os.RemoveAll(out) }()
	code := rqkit.Run(tester, map[string]string{"RQ_STAGES": "S1", "RQ_OUT": out, "RQ_REPO": repo}, nil)
	part, err := results.ReadPart(out)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	for _, s := range part.Stages {
		for _, r := range s.Requirements {
			if r.Message == "" {
				fmt.Println(r.ID, r.Status)
			} else {
				fmt.Printf("%s %s: %s\n", r.ID, r.Status, r.Message)
			}
		}
	}
	return code
}
