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

var msgExit = rqkit.Msg("bad_exit", "the command exited with code {code:int}")

var (
	as     = flag.String("as", "player", "who runs the script: player, tester or root")
	script = flag.String("script", "echo hi", "the script to run")
)

var tester = rqkit.Tester{
	Manifest: manifest,
	Messages: []rqkit.Message{msgExit},
	Stages: []rqkit.Stage{{
		ID:    "S1",
		Title: "Exec",
		Requirements: []rqkit.Requirement{
			{ID: "S1.R1", Title: "the script runs on the box", Check: func(t *rqkit.T) {
				r := rqexec.On(t, "box").Run(rqexec.Cmd{Script: *script, As: *as})
				t.Logf("%s%s", r.Stdout, r.Stderr)
				t.Check(r.ExitCode == 0, msgExit, rqkit.P{"code": r.ExitCode})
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
	dir, err := os.MkdirTemp("", "execdemo-")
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
