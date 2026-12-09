package main

import (
	_ "embed"
	"math"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/rqhttp"
)

//go:embed challenge.yml
var manifest []byte

var (
	msgNotInteger = rqkit.Msg("count_not_integer", "{path:id} did not return an integer count").Tip("answer with JSON like {\"count\": 0}")
	msgBadDelta   = rqkit.Msg("count_delta", "count rose by {got:int}, expected {want:int}").Tip("each POST /hit adds exactly 1")
)

func readCount(t *rqkit.T) int {
	var v struct{ Count any }
	rqhttp.App(t).Get("/count").Expect(200).JSON(&v)
	f, ok := v.Count.(float64)
	t.Check(ok && f == math.Trunc(f), msgNotInteger, rqkit.P{"path": "/count"})
	return int(f)
}

func main() {
	rqkit.Main(rqkit.Tester{
		Manifest: manifest,
		Messages: []rqkit.Message{msgNotInteger, msgBadDelta},
		Stages: []rqkit.Stage{
			{
				ID:    "S1",
				Title: "It runs",
				Requirements: []rqkit.Requirement{
					{ID: "S1.R1", Title: "GET /health answers 200", Check: func(t *rqkit.T) {
						rqhttp.App(t).Get("/health").Expect(200)
					}},
					{ID: "S1.R2", Title: "GET /count answers 200 with an integer count", Check: func(t *rqkit.T) {
						readCount(t)
					}},
				},
			},
			{
				ID:    "S2",
				Title: "It counts",
				Requirements: []rqkit.Requirement{
					{ID: "S2.R1", Title: "POST /hit answers 200", Check: func(t *rqkit.T) {
						rqhttp.App(t).Post("/hit", nil).Expect(200)
					}},
					{ID: "S2.R2", Title: "three more hits raise count by exactly 3", Check: func(t *rqkit.T) {
						before := readCount(t)
						for range 3 {
							rqhttp.App(t).Post("/hit", nil).Expect(200)
						}
						got := readCount(t) - before
						t.Check(got == 3, msgBadDelta, rqkit.P{"got": got, "want": 3})
					}},
				},
			},
		},
	})
}
