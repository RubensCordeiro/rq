package main

import (
	_ "embed"
	"fmt"
	"os"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

//go:embed challenge.yml
var manifest []byte

func slow(id string) rqkit.Requirement {
	return rqkit.Requirement{ID: id, Title: "takes 2 s", Check: func(*rqkit.T) { time.Sleep(2 * time.Second) }}
}

// A Tester prints no results itself, so this one reads its own part file as rq would.
func main() {
	tester := rqkit.Tester{
		Manifest: manifest,
		Stages: []rqkit.Stage{{
			ID:           "S1",
			Title:        "Slow",
			Budget:       3 * time.Second,
			Requirements: []rqkit.Requirement{slow("S1.R1"), slow("S1.R2"), slow("S1.R3")},
		}},
	}
	if len(os.Args) > 1 {
		rqkit.Main(tester)
	}
	dir, err := os.MkdirTemp("", "slowstage")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	code := rqkit.Run(tester, map[string]string{"RQ_STAGES": "S1", "RQ_OUT": dir}, nil)
	part, err := results.ReadPart(dir)
	_ = os.RemoveAll(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	for _, s := range part.Stages {
		for _, r := range s.Requirements {
			text := string(r.Status)
			if r.Message != "" {
				text = r.Message
			}
			fmt.Printf("%s %s\n", r.ID, text)
		}
	}
	os.Exit(code)
}
