package stack

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/RubensCordeiro/rq/internal/practice"
	rqmanifest "github.com/RubensCordeiro/rq/rqkit/manifest"
)

const boxMachine = "box"

func HasDoor(m practice.Machine) bool { return m.Name == boxMachine || m.Testable }

func doorMachines(machines []practice.Machine) []practice.Machine {
	var out []practice.Machine
	for _, m := range machines {
		if HasDoor(m) {
			out = append(out, m)
		}
	}
	return out
}

func (s Stack) machinesAndChallenge() ([]practice.Machine, rqmanifest.Manifest, error) {
	machines, err := s.quest.Machines()
	if err != nil {
		return nil, rqmanifest.Manifest{}, err
	}
	challenge, err := s.quest.Challenge()
	// A lab made only for Lessons has no challenge.yml.
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, rqmanifest.Manifest{}, err
	}
	return machines, challenge, nil
}

func (s Stack) checkExecAs() error {
	machines, challenge, err := s.machinesAndChallenge()
	if err != nil {
		return err
	}
	return CheckExecAs(machines, challenge)
}

func (s Stack) doors() ([]practice.Machine, rqmanifest.Manifest, error) {
	machines, challenge, err := s.machinesAndChallenge()
	if err != nil {
		return nil, rqmanifest.Manifest{}, err
	}
	if err := CheckExecAs(machines, challenge); err != nil {
		return nil, rqmanifest.Manifest{}, err
	}
	return doorMachines(machines), challenge, nil
}

// A Player can edit challenge.yml, so the run checks exec_as again.
func CheckExecAs(machines []practice.Machine, challenge rqmanifest.Manifest) error {
	for _, name := range slices.Sorted(maps.Keys(challenge.ExecAs)) {
		i := slices.IndexFunc(machines, func(m practice.Machine) bool { return m.Name == name })
		if i < 0 || !HasDoor(machines[i]) {
			return fmt.Errorf("challenge.yml: exec_as names %s, which is not a testable machine in quest.yml", name)
		}
		for _, as := range challenge.ExecAs[name] {
			switch {
			case as != "player" && as != "root":
				return fmt.Errorf("challenge.yml: exec_as lists %q for %s, but only player and root are allowed", as, name)
			case as == "root" && name == boxMachine:
				return fmt.Errorf("challenge.yml: exec_as lists root for box, but the Tester never runs as root on the box")
			}
		}
	}
	return nil
}

func execAsFor(m practice.Machine, challenge rqmanifest.Manifest) []string {
	if m.Name != boxMachine && m.Testable && slices.Contains(challenge.ExecAs[m.Name], "root") {
		return []string{"player", "root"}
	}
	return []string{"player"}
}
