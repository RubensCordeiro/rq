package main

import (
	_ "embed"
	"fmt"
	"os"
	"strings"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/rqseed"
)

//go:embed challenge.yml
var manifest []byte

var tester = rqkit.Tester{
	Manifest: manifest,
	Stages: []rqkit.Stage{{
		ID:    "S1",
		Title: "Seed",
		Requirements: []rqkit.Requirement{
			{ID: "S1.R1", Title: "draws data from the run seed", Check: func(t *rqkit.T) {
				t.Detail("token=%s words=%s", rqseed.Token(t, 8), strings.Join(rqseed.Words(t, 3), ","))
			}},
		},
	}},
}

func main() {
	code, err := run()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(code)
}

func run() (int, error) {
	out, err := os.MkdirTemp("", "seeddemo-")
	if err != nil {
		return 0, err
	}
	defer func() { _ = os.RemoveAll(out) }()
	env := map[string]string{"RQ_STAGES": "S1", "RQ_SEED": os.Getenv("RQ_SEED"), "RQ_NONCE": "demo", "RQ_OUT": out}
	code := rqkit.Run(tester, env, nil)
	p, err := results.ReadPart(out)
	if err != nil {
		return 0, err
	}
	for _, st := range p.Stages {
		for _, r := range st.Requirements {
			if r.Status != results.Pass {
				fmt.Println(r.ID, r.Status, r.Message)
			}
			for _, line := range r.Detail {
				fmt.Println(line)
			}
		}
	}
	return code, nil
}
