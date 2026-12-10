package main

import (
	_ "embed"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/internal/sshtest"
	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/rqexec"
)

//go:embed challenge.yml
var manifest []byte

var msgNoHi = rqkit.Msg("no_hi", "echo hi printed {got:id}")

var tester = rqkit.Tester{
	Manifest: manifest,
	Messages: []rqkit.Message{msgNoHi},
	Stages: []rqkit.Stage{{
		ID:    "S1",
		Title: "Exec",
		Requirements: []rqkit.Requirement{
			{ID: "S1.R1", Title: "echo hi runs on the box", Check: func(t *rqkit.T) {
				r := rqexec.On(t, "box").Run(rqexec.Cmd{Argv: []string{"echo", "hi"}})
				t.Check(r.ExitCode == 0 && string(r.Stdout) == "hi\n", msgNoHi, rqkit.P{"got": fmt.Sprintf("%q", r.Stdout)})
			}},
		},
	}},
}

func echo(cmd string, stdout, stderr io.Writer, _ <-chan struct{}) int {
	if cmd == "'echo' 'hi'" {
		_, _ = io.WriteString(stdout, "hi\n")
		return 0
	}
	_, _ = fmt.Fprintf(stderr, "unknown command %s\n", cmd)
	return 127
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
	dir, err := os.MkdirTemp("", "execdemo-")
	if err != nil {
		return 0, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	lab, err := sshtest.NewLab(dir)
	if err != nil {
		return 0, err
	}
	s, err := sshtest.Start(lab.Key.PublicKey(), echo)
	if err != nil {
		return 0, err
	}
	defer s.Close()
	if os.Getenv("RQDEMO_BAD_HOSTKEY") == "1" {
		other, err := sshtest.NewSigner()
		if err != nil {
			return 0, err
		}
		lab.Machines["box"] = s.Machine()
		err = lab.Trust(s.Host, s.Port, other.PublicKey())
		if err != nil {
			return 0, err
		}
	} else if err := lab.Add("box", s); err != nil {
		return 0, err
	}
	out := filepath.Join(dir, "out")
	env := map[string]string{"RQ_STAGES": "S1", "RQ_SEED": "demo", "RQ_NONCE": "demo", "RQ_OUT": out, "RQ_EXEC": lab.Env()}
	code := rqkit.Run(tester, env, nil)
	p, err := results.ReadPart(out)
	if err != nil {
		return 0, err
	}
	fmt.Println("run", p.Status)
	for _, st := range p.Stages {
		for _, r := range st.Requirements {
			if r.Code == "" {
				fmt.Println(r.ID, r.Status)
				continue
			}
			fmt.Printf("%s %s %s: %s\n", r.ID, r.Status, r.Code, r.Message)
		}
	}
	return code, nil
}
