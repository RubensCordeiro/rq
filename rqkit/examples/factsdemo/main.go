package main

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"os"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/rqfacts"
)

//go:embed challenge.yml
var manifest []byte

var msgNoLogs = rqkit.Msg("no_logs", "the box wrote no log lines")

var tester = rqkit.Tester{
	Manifest: manifest,
	Messages: []rqkit.Message{msgNoLogs},
	Stages: []rqkit.Stage{{
		ID:    "S1",
		Title: "Logs",
		Requirements: []rqkit.Requirement{
			{ID: "S1.R1", Title: "The box wrote logs", Check: func(t *rqkit.T) {
				logs := rqfacts.Collector[rqfacts.ContainerLogs](t, "container_logs")
				t.Check(logs["box"].Lines > 0, msgNoLogs, nil)
			}},
		},
	}},
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: [RQ_FACTS_SHA256=<hash>] factsdemo <facts.json>")
		os.Exit(2)
	}
	os.Exit(run(os.Args[1]))
}

func run(facts string) int {
	sum := os.Getenv("RQ_FACTS_SHA256")
	if sum == "" {
		raw, err := os.ReadFile(facts)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		h := sha256.Sum256(raw)
		sum = hex.EncodeToString(h[:])
	}
	out, err := os.MkdirTemp("", "factsdemo")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	defer func() { _ = os.RemoveAll(out) }()
	code := rqkit.Run(tester, map[string]string{"RQ_STAGES": "S1", "RQ_OUT": out, "RQ_FACTS": facts, "RQ_FACTS_SHA256": sum}, nil)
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
				fmt.Printf("%s %s %s: %s\n", r.ID, r.Status, r.Code, r.Message)
			}
		}
	}
	return code
}
