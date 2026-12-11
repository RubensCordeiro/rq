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

var msgWrongReply = rqkit.Msg("wrong_reply", "the server did not answer HELLO")

func main() {
	rqkit.Main(rqkit.Tester{
		Manifest: manifest,
		Messages: []rqkit.Message{msgWrongReply},
		Stages: []rqkit.Stage{{
			ID:    "S1",
			Title: "Echo",
			Requirements: []rqkit.Requirement{
				{ID: "S1.R1", Title: "the server answers HELLO to hello", Check: func(t *rqkit.T) {
					c := rqnet.Dial(t, "tcp", os.Getenv("RQ_NET_ADDR"), nil)
					c.Write([]byte("hello\n"))
					t.Check(string(c.ReadN(6, 2*time.Second)) == "HELLO\n", msgWrongReply, nil)
				}},
			},
		}},
	})
}
