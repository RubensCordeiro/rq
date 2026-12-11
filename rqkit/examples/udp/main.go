package main

import (
	_ "embed"
	"os"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/rqnet"
)

//go:embed challenge.yml
var manifest []byte

var msgNoAnswer = rqkit.Msg("no_answer", "the server did not answer HELLO over UDP")

func main() {
	rqkit.Main(rqkit.Tester{
		Manifest: manifest,
		Messages: []rqkit.Message{msgNoAnswer},
		Stages: []rqkit.Stage{{
			ID:    "S1",
			Title: "UDP",
			Requirements: []rqkit.Requirement{
				{ID: "S1.R1", Title: "the server answers HELLO to hello", Check: func(t *rqkit.T) {
					reply, ok := rqnet.Exchange(t, os.Getenv("RQ_NET_ADDR"), []byte("hello"), time.Second)
					t.Check(ok && string(reply) == "HELLO", msgNoAnswer, nil)
				}},
			},
		}},
	})
}
