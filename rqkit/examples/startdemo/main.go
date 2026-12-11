package main

import (
	_ "embed"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/internal/sshtest"
	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/rqexec"
)

//go:embed challenge.yml
var manifest []byte

const listener = `exec python3 -u -c 'import socket, time
s = socket.socket()
s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(("127.0.0.1", %d))
s.listen()
time.sleep(300)'`

var port = flag.Int("port", 8080, "the port the listener opens")

var tester = rqkit.Tester{
	Manifest: manifest,
	Stages: []rqkit.Stage{{
		ID:    "S1",
		Title: "Start",
		Requirements: []rqkit.Requirement{
			{ID: "S1.R1", Title: "the program listens and stops", Check: func(t *rqkit.T) {
				box := rqexec.On(t, "box")
				p := box.Start(rqexec.Cmd{Script: fmt.Sprintf(listener, *port)}, rqexec.Ready{Port: *port})
				fmt.Printf("listening on %d\n", *port)
				p.Stop()
				fmt.Println("stopped")
			}},
		},
	}},
}

func main() {
	flag.Parse()
	code, err := run()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(code)
}

func run() (int, error) {
	dir, err := os.MkdirTemp("", "startdemo-")
	if err != nil {
		return 0, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	lab, err := sshtest.NewLab(dir)
	if err != nil {
		return 0, err
	}
	shell, err := sshtest.Shell(dir)
	if err != nil {
		return 0, err
	}
	s, err := sshtest.Start(lab.Key.PublicKey(), shell)
	if err != nil {
		return 0, err
	}
	defer s.Close()
	if err := lab.Add("box", s); err != nil {
		return 0, err
	}
	out := filepath.Join(dir, "out")
	env := map[string]string{"RQ_STAGES": "S1", "RQ_SEED": "demo", "RQ_NONCE": "demo", "RQ_OUT": out, "RQ_EXEC": lab.Env()}
	code := rqkit.Run(tester, env, nil)
	p, err := results.ReadPart(out)
	if err != nil {
		return 0, err
	}
	for _, st := range p.Stages {
		for _, r := range st.Requirements {
			if r.Code != "" {
				fmt.Printf("%s %s %s: %s\n", r.ID, r.Status, r.Code, r.Message)
			}
		}
	}
	return code, nil
}
