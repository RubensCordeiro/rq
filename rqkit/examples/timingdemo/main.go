package main

import (
	_ "embed"
	"flag"
	"fmt"
	"os"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

//go:embed challenge.yml
var manifest []byte

// A Tester prints no results itself, so this one reads its own part file as rq would.
func main() {
	soft := flag.Bool("soft", false, "mark the timing Requirement soft")
	flag.Parse()
	dir, err := os.MkdirTemp("", "timingdemo")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	code := rqkit.Run(rqkit.Tester{
		Manifest: manifest,
		Stages: []rqkit.Stage{{
			ID:    "S1",
			Title: "Timing",
			Requirements: []rqkit.Requirement{
				{ID: "S1.R1", Title: "answers fast enough", Timing: true, Soft: *soft, Check: func(*rqkit.T) {}},
			},
		}},
	}, map[string]string{"RQ_STAGES": "S1", "RQ_OUT": dir, "RQ_SPEED_FACTOR": os.Getenv("RQ_SPEED_FACTOR")}, nil)
	part, err := results.ReadPart(dir)
	_ = os.RemoveAll(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	for _, s := range part.Stages {
		for _, r := range s.Requirements {
			switch r.Status {
			case results.Error:
				fmt.Printf("%s error %s: %s\n", r.ID, r.Code, r.Message)
			case results.NotRun:
				fmt.Printf("%s %s\n", r.ID, r.Message)
			default:
				fmt.Printf("%s %s\n", r.ID, r.Status)
			}
		}
	}
	os.Exit(code)
}
