//go:build e2e

package e2e_test

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

const fixtureLabNetDir = "../testdata/fixture-lab-net-quest"

var labNetContainers = []string{"quest-box", "quest-router", "quest-server"}

func TestFixtureLabNetComposeConfigListsTheMachinesAndTheTestServiceOnBothNetworks(t *testing.T) {
	out, code := docker(t, fixtureLabNetDir, nil, "compose", "--profile", "test", "config", "--format", "json")
	if code != 0 {
		t.Fatalf("compose config: exit %d: %s", code, out)
	}
	var config struct {
		Services map[string]struct {
			Networks map[string]*struct {
				Address string `json:"ipv4_address"`
			} `json:"networks"`
			Sysctls map[string]string `json:"sysctls"`
		} `json:"services"`
	}
	if err := json.Unmarshal([]byte(out), &config); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	addresses := map[string]map[string]string{}
	for name, s := range config.Services {
		addresses[name] = map[string]string{}
		for network, settings := range s.Networks {
			if settings != nil {
				addresses[name][network] = settings.Address
			} else {
				addresses[name][network] = ""
			}
		}
	}

	raw, err := os.ReadFile(filepath.Join(fixtureLabNetDir, "quest.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var quest struct {
		Lab struct {
			Machines map[string]struct {
				IP   string            `yaml:"ip"`
				Also map[string]string `yaml:"also"`
			} `yaml:"machines"`
		} `yaml:"lab"`
	}
	if err := yaml.Unmarshal(raw, &quest); err != nil {
		t.Fatal(err)
	}
	inQuest := map[string]map[string]string{}
	for name, m := range quest.Lab.Machines {
		inQuest[name] = maps.Clone(m.Also)
		if inQuest[name] == nil {
			inQuest[name] = map[string]string{}
		}
		if m.IP != "" {
			inQuest[name]["lab"] = m.IP
		}
	}

	want := map[string]map[string]string{
		"box":    {"lab": "10.77.0.10", "egress": ""},
		"router": {"lab": "10.77.0.12", "lab2": "10.77.1.12"},
		"server": {"lab2": "10.77.1.11"},
		"test":   {"lab": "10.77.0.250", "lab2": "10.77.1.250"},
	}
	if !maps.EqualFunc(addresses, want, maps.Equal) {
		t.Errorf("compose.yml addresses:\n%v\nwant:\n%v", addresses, want)
	}
	for name, networks := range inQuest {
		lab := maps.Clone(addresses[name])
		delete(lab, "egress")
		if !maps.Equal(networks, lab) {
			t.Errorf("%s: quest.yml has %v, compose.yml %v", name, networks, lab)
		}
	}
	if len(inQuest) != 3 {
		t.Errorf("quest.yml machines: %v", inQuest)
	}
	if got := config.Services["router"].Sysctls["net.ipv4.ip_forward"]; got != "1" {
		t.Errorf("router sysctl net.ipv4.ip_forward: %q", got)
	}
}

func TestFixtureLabNetMachinesTurnHealthyAndEachSideRoutesThroughTheRouter(t *testing.T) {
	startFixtureLab(t, fixtureLabNetDir)

	requireHealthy(t, labNetContainers...)
	for name, want := range map[string]string{
		"quest-box":    "10.77.1.0/24 via 10.77.0.12",
		"quest-server": "10.77.0.0/24 via 10.77.1.12",
	} {
		if out := mustInBox(t, name, "ip route"); !strings.Contains(out, want) {
			t.Errorf("%s: ip route has no %q:\n%s", name, want, out)
		}
	}
}

const askServerCmd = "printf 'hi\\n' | nc -w 3 server 9000"

func TestFixtureLabNetBoxGetsHIFromTheServerThroughTheRouter(t *testing.T) {
	startFixtureLab(t, fixtureLabNetDir)

	if out, code := inQuestBox(t, "player", askServerCmd); code != 0 || out != "HI" {
		t.Errorf("%s: exit %d, %q", askServerCmd, code, out)
	}
	out, code := docker(t, ".", nil, "exec", "-u", "player", "quest-server", "getent", "hosts", "box")
	if fields := strings.Fields(out); code != 0 || len(fields) == 0 || fields[0] != "10.77.0.10" {
		t.Errorf("getent hosts box on the server: exit %d, %q", code, out)
	}
}

func TestFixtureLabNetBoxGetsNothingWithinThreeSecondsWithTheRouterStopped(t *testing.T) {
	startFixtureLab(t, fixtureLabNetDir)

	if out, code := docker(t, ".", nil, "stop", "-t", "1", "quest-router"); code != 0 {
		t.Fatalf("docker stop: %s", out)
	}
	timed := `s=$(date +%s%N); out=$(` + askServerCmd + `); e=$(date +%s%N); printf '%s\n%d\n' "$out" $(((e-s)/1000000))`
	out, code := inQuestBox(t, "player", timed)
	reply, ms := "", out
	if i := strings.LastIndex(out, "\n"); i >= 0 {
		reply, ms = strings.TrimSpace(out[:i]), out[i+1:]
	}
	took, err := strconv.Atoi(ms)
	if code != 0 || err != nil {
		t.Fatalf("timing nc: exit %d, %q", code, out)
	}
	if reply != "" || time.Duration(took)*time.Millisecond >= 3500*time.Millisecond {
		t.Errorf("without the router: %q after %dms, want nothing once nc gives up at 3 s", reply, took)
	}
}

func TestFixtureLabNetAllThreeMachinesAcceptALoginWithAKeyMounted(t *testing.T) {
	private, public := newKey(t)
	startFixtureLab(t, fixtureLabNetDir, "RQ_KEYS_DIR="+filepath.Dir(public))

	for _, name := range labNetContainers {
		giveKey(t, name, private)
		if out, code := inBox(t, name, login+"whoami"); code != 0 || strings.TrimSpace(out) != "tester" {
			t.Errorf("%s: login: exit %d, %q", name, code, out)
		}
	}
}

func TestFixtureLabNetNoMachineListensOn2222WithAnEmptyKey(t *testing.T) {
	startFixtureLab(t, fixtureLabNetDir)

	for _, name := range labNetContainers {
		if listening(t, name, "2222") {
			t.Errorf("%s listens on 2222 with an empty key", name)
		}
	}
}

func TestFixtureLabNetServerCountsOneConnectionAfterOneRequestAndAPlayerCannotReadIt(t *testing.T) {
	startFixtureLab(t, fixtureLabNetDir)

	if out, code := inQuestBox(t, "player", askServerCmd); code != 0 || out != "HI" {
		t.Fatalf("%s: exit %d, %q", askServerCmd, code, out)
	}
	if out, code := inBox(t, "quest-server", "cat /run/echo/count"); code != 0 || strings.TrimSpace(out) != "1" {
		t.Errorf("count as root: exit %d, %q, want 1", code, out)
	}
	out, code := docker(t, ".", nil, "exec", "-u", "player", "quest-server", "cat", "/run/echo/count")
	if code == 0 || !strings.Contains(out, "Permission denied") {
		t.Errorf("a player read the count: exit %d, %q", code, out)
	}
}

func TestFixtureLabNetWorkHoldsTheStarterRelayThatIsNotExecutableAndSaysTODO(t *testing.T) {
	startFixtureLab(t, fixtureLabNetDir)

	if out, code := inQuestBox(t, "player", "test -f /work/relay.py && test ! -x /work/relay.py"); code != 0 {
		t.Errorf("/work/relay.py is missing or executable: %s", out)
	}
	if out, code := inQuestBox(t, "player", "python3 /work/relay.py 2>&1 >/dev/null"); code != 1 || out != "TODO" {
		t.Errorf("the Starter: exit %d, stderr %q", code, out)
	}
}
