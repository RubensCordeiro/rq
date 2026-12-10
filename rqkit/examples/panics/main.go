package main

import (
	_ "embed"

	"github.com/RubensCordeiro/rq/rqkit"
)

//go:embed challenge.yml
var manifest []byte

func main() {
	rqkit.Main(rqkit.Tester{
		Manifest: manifest,
		Stages: []rqkit.Stage{{
			ID:    "S1",
			Title: "A check that crashes",
			Requirements: []rqkit.Requirement{
				{ID: "S1.R1", Title: "the check crashes", Check: func(t *rqkit.T) {
					var m map[string]int
					m["boom"] = 1 //nolint:staticcheck // the nil map write is the crash this example shows
				}},
			},
		}},
	})
}
