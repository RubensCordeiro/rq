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

var msgSettingChanged = rqkit.Msg("setting_changed", "the setting {name:id} was changed")

// A Tester prints no results itself, so this one reads its own part file as rq would.
func main() {
	dir, err := os.MkdirTemp("", "integritydemo")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	code := rqkit.Run(rqkit.Tester{
		Manifest: manifest,
		Messages: []rqkit.Message{msgSettingChanged},
		Integrity: []rqkit.Requirement{{ID: "I1", Title: "the settings are unchanged", Check: func(t *rqkit.T) {
			t.Fail(msgSettingChanged, rqkit.P{"name": "work_mem"})
		}}},
		Stages: []rqkit.Stage{{ID: "S1", Title: "Never reached", Requirements: []rqkit.Requirement{
			{ID: "S1.R1", Title: "never runs", Check: func(*rqkit.T) {}},
		}}},
	}, map[string]string{"RQ_STAGES": "S1", "RQ_OUT": dir}, nil)
	part, err := results.ReadPart(dir)
	_ = os.RemoveAll(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	for _, s := range slices.Concat(part.IntegrityChecks, part.Stages) {
		for _, r := range s.Requirements {
			if r.Status == results.NotRun {
				fmt.Printf("%s %s\n", r.ID, r.Message)
				continue
			}
			fmt.Printf("%s %s: %s\n", r.ID, r.Status, r.Message)
		}
	}
	os.Exit(code)
}
