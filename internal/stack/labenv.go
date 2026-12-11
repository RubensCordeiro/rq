package stack

import (
	"fmt"
	"strings"
)

func (s Stack) ComposeEnv() ([]string, error) {
	doors, challenge, err := s.doors()
	if err != nil || len(doors) == 0 {
		return nil, err
	}
	env := []string{
		"RQ_KEYS_DIR=" + s.keysDir(),
		fmt.Sprintf("RQ_UID=%d", s.UID),
		fmt.Sprintf("RQ_GID=%d", s.GID),
	}
	for _, m := range doors {
		env = append(env, "RQ_TESTER_SUDO_"+strings.ToUpper(m.Name)+"="+strings.Join(execAsFor(m, challenge), ","))
	}
	return env, nil
}
