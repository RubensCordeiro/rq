//go:build e2e

package e2e_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const fixtureLabDir = "../testdata/fixture-lab-quest"

func TestFixtureLabComposeConfigListsTheMachinesAndTheTestServiceAtTheQuestAddresses(t *testing.T) {
	out, code := docker(t, fixtureLabDir, nil, "compose", "--profile", "test", "config", "--format", "json")
	if code != 0 {
		t.Fatalf("compose config: exit %d: %s", code, out)
	}
	var config struct {
		Services map[string]struct {
			Networks map[string]*struct {
				Address string `json:"ipv4_address"`
			} `json:"networks"`
		} `json:"services"`
	}
	if err := json.Unmarshal([]byte(out), &config); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	addresses := map[string]string{}
	for name, s := range config.Services {
		if lab := s.Networks["lab"]; lab != nil {
			addresses[name] = lab.Address
		} else {
			addresses[name] = ""
		}
	}

	raw, err := os.ReadFile(filepath.Join(fixtureLabDir, "quest.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var quest struct {
		Lab struct {
			Machines map[string]struct {
				IP string `yaml:"ip"`
			} `yaml:"machines"`
		} `yaml:"lab"`
	}
	if err := yaml.Unmarshal(raw, &quest); err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]string{"box": "10.77.0.10", "datasrv": "10.77.0.11"} {
		if got := quest.Lab.Machines[name].IP; got != want {
			t.Errorf("quest.yml: %s is at %q, want %q", name, got, want)
		}
		if got := addresses[name]; got != want {
			t.Errorf("compose.yml: %s is at %q, want %q", name, got, want)
		}
	}
	if got := addresses["test"]; got != "10.77.0.250" {
		t.Errorf("compose.yml: test is at %q, want 10.77.0.250", got)
	}
	if len(addresses) != 3 || len(quest.Lab.Machines) != 2 {
		t.Errorf("services %v, machines %v", addresses, quest.Lab.Machines)
	}
}

func startFixtureLab(t *testing.T) (project string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(fixtureLabDir)); err != nil {
		t.Fatal(err)
	}
	// On Linux a mount keeps the host owner, which need not be the uid of player.
	if err := os.Chmod(filepath.Join(dir, "challenge", "starters", "python-fastapi"), 0o777); err != nil {
		t.Fatal(err)
	}
	project = randomName(t)
	t.Cleanup(func() {
		if out, code := docker(t, dir, nil, "compose", "-p", project, "down", "-v", "--remove-orphans"); code != 0 {
			t.Errorf("compose down: %s", out)
		}
	})
	if out, code := docker(t, dir, nil, "compose", "-p", project, "up", "-d", "--wait"); code != 0 {
		logs, _ := docker(t, dir, nil, "compose", "-p", project, "logs")
		t.Fatalf("the lab did not turn healthy: %s\n%s", out, logs)
	}
	return project
}

func asPlayerInTheBox(t *testing.T, script string) (string, int) {
	t.Helper()
	out, code := docker(t, ".", nil, "exec", "-u", "player", "quest-box", "bash", "-c", script)
	return strings.TrimSpace(out), code
}

func TestFixtureLabMachinesTurnHealthyAndDatasrvResolvesFromTheBox(t *testing.T) {
	startFixtureLab(t)

	for _, name := range []string{"quest-box", "quest-datasrv"} {
		out, _ := docker(t, ".", nil, "inspect", "-f", "{{.State.Health.Status}}", name)
		if got := strings.TrimSpace(out); got != "healthy" {
			t.Errorf("%s is %q", name, got)
		}
	}
	out, code := asPlayerInTheBox(t, "getent hosts datasrv")
	if fields := strings.Fields(out); code != 0 || len(fields) == 0 || fields[0] != "10.77.0.11" {
		t.Errorf("getent hosts datasrv: exit %d, %q", code, out)
	}
}

func TestFixtureLabPeerServesTheSeedLogOverHTTPOnPort8080(t *testing.T) {
	startFixtureLab(t)

	seed, err := os.ReadFile(filepath.Join(fixtureLabDir, "sandbox", "seed", "app.log"))
	if err != nil {
		t.Fatal(err)
	}
	first, _, _ := strings.Cut(string(seed), "\n")
	out, code := asPlayerInTheBox(t, "curl -sf --max-time 5 http://datasrv:8080/app.log")
	if got, _, _ := strings.Cut(out, "\n"); code != 0 || got != first {
		t.Errorf("curl: exit %d, first line %q, want %q", code, got, first)
	}
}

func TestFixtureLabWorkIsTheStarterWritableByPlayerAndSeedIsReadOnly(t *testing.T) {
	startFixtureLab(t)

	starter, err := os.ReadFile(filepath.Join(fixtureLabDir, "challenge", "starters", "python-fastapi", "logsum"))
	if err != nil {
		t.Fatal(err)
	}
	if out, code := asPlayerInTheBox(t, "cat /work/logsum"); code != 0 || out != strings.TrimSpace(string(starter)) {
		t.Errorf("/work/logsum: exit %d, %q", code, out)
	}
	if out, code := asPlayerInTheBox(t, "test ! -x /work/logsum"); code != 0 {
		t.Errorf("/work/logsum is executable: %s", out)
	}
	if out, code := asPlayerInTheBox(t, "bash /work/logsum 2>&1 >/dev/null"); code != 1 || out != "TODO" {
		t.Errorf("the Starter: exit %d, stderr %q", code, out)
	}
	if out, code := asPlayerInTheBox(t, "echo hello > /work/new && cat /work/new"); code != 0 || out != "hello" {
		t.Errorf("player cannot write /work: exit %d, %q", code, out)
	}
	out, code := docker(t, ".", nil, "exec", "-u", "root", "quest-box", "touch", "/seed/new")
	if code == 0 || !strings.Contains(out, "Read-only file system") {
		t.Errorf("/seed is writable: exit %d, %q", code, out)
	}
}

func TestFixtureLabBoxCannotResolveAPublicNameWithEgressDisconnected(t *testing.T) {
	project := startFixtureLab(t)

	if out, code := asPlayerInTheBox(t, "getent hosts example.com"); code != 0 {
		t.Fatalf("with egress the box cannot resolve example.com: exit %d, %q", code, out)
	}
	if out, code := docker(t, ".", nil, "network", "disconnect", project+"_egress", "quest-box"); code != 0 {
		t.Fatalf("disconnect: %s", out)
	}
	if out, code := asPlayerInTheBox(t, "getent hosts example.com"); code == 0 {
		t.Errorf("without egress the box resolved example.com: %q", out)
	}
	if out, code := asPlayerInTheBox(t, "curl -sf --max-time 5 -o /dev/null http://datasrv:8080/app.log"); code != 0 {
		t.Errorf("without egress the box lost its peer: exit %d, %q", code, out)
	}
}
