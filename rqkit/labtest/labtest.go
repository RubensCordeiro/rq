// Package labtest lets a Tester's own tests run its exec checks without Docker.
package labtest

import "github.com/RubensCordeiro/rq/rqkit/internal/sshtest"

// Start serves a machine called box that runs commands on this computer, as the current user.
// It returns the value to put in RQ_EXEC. dir holds the keys and is the commands' HOME.
func Start(dir string) (rqExec string, stop func(), err error) {
	lab, err := sshtest.NewLab(dir)
	if err != nil {
		return "", nil, err
	}
	shell, err := sshtest.Shell(dir)
	if err != nil {
		return "", nil, err
	}
	s, err := sshtest.Start(lab.Key.PublicKey(), shell)
	if err != nil {
		return "", nil, err
	}
	if err := lab.Add("box", s); err != nil {
		s.Close()
		return "", nil, err
	}
	return lab.Env(), s.Close, nil
}
