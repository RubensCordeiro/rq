//go:build e2e

package e2e_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/internal/stack"
)

type doctorLine struct{ Status, Detail string }

func (r practiceRepo) doctor(t *testing.T) map[string]doctorLine {
	t.Helper()
	cmd := exec.Command(r.rqPath, "--quest", "fixture/lab", "doctor", "--json")
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), "RQ_CONFIG_DIR="+t.TempDir())
	// The exit code is not 0 here: no site is running for the catalog check.
	out, _ := cmd.Output()
	var report struct {
		Checks []struct{ ID, Status, Detail string }
	}
	if err := json.Unmarshal(out, &report); err != nil {
		t.Fatalf("rq doctor --json: %v: %s", err, out)
	}
	lines := map[string]doctorLine{}
	for _, c := range report.Checks {
		lines[c.ID] = doctorLine{c.Status, c.Detail}
	}
	return lines
}

func wantStatus(t *testing.T, lines map[string]doctorLine, want map[string]string) {
	t.Helper()
	for id, status := range want {
		if lines[id].Status != status {
			t.Errorf("%s: %+v, want %s", id, lines[id], status)
		}
	}
}

func TestDoctorSeesTheFolderAndAClashingNetworkOfTheFixtureLab(t *testing.T) {
	r := labRepo(t)
	clash := randomName(t)
	if out, code := docker(t, ".", nil, "network", "create", "--subnet", "10.77.0.0/24", clash); code != 0 {
		t.Fatalf("network create: %s", out)
	}
	removed := false
	remove := func() {
		if removed {
			return
		}
		removed = true
		if out, code := docker(t, ".", nil, "network", "rm", clash); code != 0 {
			t.Errorf("network rm: %s", out)
		}
	}
	t.Cleanup(remove)

	lines := r.doctor(t)
	wantStatus(t, lines, map[string]string{"bind_mount": "ok", "lab_subnet": "fail", "lab_exec": "info"})
	if !strings.Contains(lines["lab_subnet"].Detail, clash) {
		t.Errorf("lab_subnet does not name %s: %q", clash, lines["lab_subnet"].Detail)
	}

	remove()
	r.up(t)
	wantStatus(t, r.doctor(t), map[string]string{"bind_mount": "ok", "lab_subnet": "ok", "lab_exec": "ok"})

	if out, _ := docker(t, ".", nil, "ps", "-aq", "--filter", "name=^rq-doctor-"); strings.TrimSpace(out) != "" {
		t.Errorf("probe containers left: %s", out)
	}
}

func TestAnImageTheEngineDoesNotHaveIsNotPulled(t *testing.T) {
	has, err := stack.NewCLI(os.Environ(), nil).HasImage(context.Background(), randomName(t)+":none")
	if has || err != nil {
		t.Fatalf("has %v, %v", has, err)
	}
}
