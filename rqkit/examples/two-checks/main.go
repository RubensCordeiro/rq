package main

import (
	_ "embed"

	"github.com/RubensCordeiro/rq/rqkit"
)

//go:embed challenge.yml
var manifest []byte

var msgTooSmall = rqkit.Msg("value_too_small", "got {got:int}, expected at least {want:int}").Tip("raise the value")

func main() {
	rqkit.Main(rqkit.Tester{
		Manifest: manifest,
		Messages: []rqkit.Message{msgTooSmall},
		Stages: []rqkit.Stage{{
			ID:    "S1",
			Title: "Two checks",
			Requirements: []rqkit.Requirement{
				{ID: "S1.R1", Title: "the value is big enough", Check: func(t *rqkit.T) {
					t.Check(3 >= 10, msgTooSmall, rqkit.P{"got": 3, "want": 10})
				}},
				{ID: "S1.R2", Title: "the value is not negative", Check: func(t *rqkit.T) {
					t.Check(3 >= 0, msgTooSmall, rqkit.P{"got": 3, "want": 0})
				}},
			},
		}},
	})
}
