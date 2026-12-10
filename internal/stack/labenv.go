package stack

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

func (s Stack) ComposeEnv() ([]string, error) {
	machines, err := s.quest.Machines()
	if err != nil || len(machines) == 0 {
		return nil, err
	}
	challenge, err := s.quest.Challenge()
	// A lab made only for Lessons has no challenge.yml.
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	env := []string{
		"RQ_KEYS_DIR=" + s.keysDir(),
		fmt.Sprintf("RQ_UID=%d", s.UID),
		fmt.Sprintf("RQ_GID=%d", s.GID),
	}
	for _, m := range machines {
		sudo := "player"
		if as := challenge.ExecAs[m.Name]; len(as) > 0 {
			sudo = strings.Join(as, ",")
		}
		env = append(env, "RQ_TESTER_SUDO_"+strings.ToUpper(m.Name)+"="+sudo)
	}
	return env, nil
}
