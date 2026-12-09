package main

import (
	_ "embed"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/rqhttp"
)

//go:embed challenge.yml
var manifest []byte

func main() {
	rqkit.Main(rqkit.Tester{
		Manifest: manifest,
		Stages: []rqkit.Stage{{
			ID:    "S1",
			Title: "Ping",
			Requirements: []rqkit.Requirement{
				{ID: "S1.R1", Title: "GET /health answers 200", Check: func(t *rqkit.T) {
					rqhttp.App(t).Get("/health").Expect(200)
				}},
				{ID: "S1.R2", Title: "GET /count returns JSON", Check: func(t *rqkit.T) {
					var v struct{ Count int }
					rqhttp.App(t).Get("/count").Expect(200).JSON(&v)
				}},
			},
		}},
	})
}
