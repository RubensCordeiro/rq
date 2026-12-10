package main

import (
	_ "embed"
	"fmt"
	"os"
	"slices"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

//go:embed challenge.yml
var manifest []byte

var msgFixedData = rqkit.Msg("answers_fixed_data", "the service answered like fixed data")

// A Tester prints no results itself, so this one reads its own part file as rq would.
func main() {
	dir, err := os.MkdirTemp("", "acdemo")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	code := rqkit.Run(rqkit.Tester{
		Manifest: manifest,
		Messages: []rqkit.Message{msgFixedData},
		AntiCheat: []rqkit.Stage{{ID: "AC1", Requirements: []rqkit.Requirement{
			{ID: "AC1", Check: func(t *rqkit.T) { t.Fail(msgFixedData, nil) }},
		}}},
		Extensions: []rqkit.Stage{{ID: "X1", Title: "A little more", Requirements: []rqkit.Requirement{
			{ID: "X1.R1", Title: "always passes", Check: func(*rqkit.T) {}},
		}}},
	}, map[string]string{"RQ_STAGES": os.Getenv("RQ_STAGES"), "RQ_OUT": dir}, nil)
	part, err := results.ReadPart(dir)
	_ = os.RemoveAll(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	for _, s := range slices.Concat(part.AntiCheat, part.Extensions) {
		for _, r := range s.Requirements {
			if r.Code == "" {
				fmt.Printf("%s %s\n", r.ID, r.Status)
				continue
			}
			fmt.Printf("%s %s: %s\n", r.ID, r.Status, r.Code)
		}
	}
	os.Exit(code)
}
