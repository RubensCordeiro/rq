package stack

import (
	"encoding/json"
	"path"
)

const testerKeysDir = "/run/rq/keys"

type execMachine struct {
	Host string   `json:"host"`
	Port int      `json:"port"`
	User string   `json:"user"`
	As   []string `json:"as"`
}

type execEnv struct {
	KeyFile        string                 `json:"key_file"`
	KnownHostsFile string                 `json:"known_hosts_file"`
	Machines       map[string]execMachine `json:"machines"`
}

func (s Stack) ExecEnv() (string, error) {
	machines, err := s.quest.Machines()
	if err != nil {
		return "", err
	}
	challenge, err := s.quest.Challenge()
	if err != nil {
		return "", err
	}
	env := execEnv{
		KeyFile:        path.Join(testerKeysDir, "tester"),
		KnownHostsFile: path.Join(testerKeysDir, "known_hosts"),
		Machines:       map[string]execMachine{},
	}
	for _, m := range keyMounted(machines) {
		as := challenge.ExecAs[m.Name]
		if len(as) == 0 {
			as = []string{"player"}
		}
		env.Machines[m.Name] = execMachine{Host: m.Name, Port: doorPort, User: "tester", As: as}
	}
	b, err := json.Marshal(env)
	return string(b), err
}
