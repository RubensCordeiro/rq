package main

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
)

const labNetQuestYML = `id: fixture/lab
sandbox:
  kind: lab
lab:
  subnet: 10.77.0.0/24
  networks: {lab2: 10.77.1.0/24}
  machines:
    box: {ip: 10.77.0.10, mem: 512m}
    router: {ip: 10.77.0.12, also: {lab2: 10.77.1.12}, mem: 128m}
    server: {also: {lab2: 10.77.1.11}, mem: 128m}
`

func TestUpPrintsEveryAddressOfAMachineOnSeveralNetworks(t *testing.T) {
	for _, args := range [][]string{{"sandbox", "up"}, {"start"}} {
		t.Run(args[0], func(t *testing.T) {
			h, _, _ := labQuestWith(t, labNetQuestYML)

			if code := h.run(args...); code != 0 {
				t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
			}

			want := "box up 10.77.0.10\nrouter up 10.77.0.12 10.77.1.12\nserver up 10.77.1.11\n"
			if got := h.stdout.String(); !strings.HasPrefix(got, want) {
				t.Errorf("stdout %q, want it to start with %q", got, want)
			}
		})
	}
}

func TestUpJSONListsTheNetworksAndTheAddressesOfEachMachineByNetworkName(t *testing.T) {
	for _, args := range [][]string{{"sandbox", "up"}, {"start"}} {
		t.Run(args[0], func(t *testing.T) {
			h, _, _ := labQuestWith(t, labNetQuestYML)

			if code := h.run(append(args, "--json")...); code != 0 {
				t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
			}

			out := h.json()
			networks := []any{
				map[string]any{"name": "lab", "subnet": "10.77.0.0/24"},
				map[string]any{"name": "lab2", "subnet": "10.77.1.0/24"},
			}
			if !reflect.DeepEqual(out["networks"], networks) {
				t.Errorf("networks %v, want %v", out["networks"], networks)
			}
			machines := []any{
				map[string]any{"name": "box", "address": "10.77.0.10", "addresses": map[string]any{"lab": "10.77.0.10"}, "status": "up", "door": true},
				map[string]any{"name": "router", "address": "10.77.0.12", "addresses": map[string]any{"lab": "10.77.0.12", "lab2": "10.77.1.12"}, "status": "up", "door": false},
				map[string]any{"name": "server", "address": "10.77.1.11", "addresses": map[string]any{"lab2": "10.77.1.11"}, "status": "up", "door": false},
			}
			if !reflect.DeepEqual(out["machines"], machines) {
				t.Errorf("machines %v, want %v", out["machines"], machines)
			}
		})
	}
}

func TestASubnetClashOnTheSecondNetworkNamesThatSubnetAndTheOtherNetwork(t *testing.T) {
	h, _, eng := labQuestWith(t, labNetQuestYML)
	eng.UpErr = &stack.CommandError{Op: "up", Exit: 1, Tail: "failed to create network rq-fixture-lab_lab2: Error response from daemon: " +
		"invalid pool request: Pool overlaps with other one on this address space"}
	eng.NetworkList = []stack.NetworkInfo{
		{Name: "bridge", Subnets: []string{"172.17.0.0/16"}},
		{Name: "vpn-net", Subnets: []string{"10.77.1.0/25"}},
	}

	if code := h.run("sandbox", "up"); code != 2 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	got := h.stderr.String()
	if !strings.Contains(got, "10.77.1.0/24") || !strings.Contains(got, "vpn-net") || !strings.Contains(got, "VPN may use it too") || strings.Contains(got, "10.77.0.0/24") {
		t.Errorf("stderr %q", got)
	}
}

func TestASubnetClashNamesTheSecondSubnetFromComposesErrorWhenDockerListsNoOtherNetwork(t *testing.T) {
	h, _, eng := labQuestWith(t, labNetQuestYML)
	eng.UpErr = &stack.CommandError{Op: "up", Exit: 1, Tail: "failed to create network rq-fixture-lab_lab2: Pool overlaps with other one on this address space"}

	if code := h.run("start"); code != 2 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if got := h.stderr.String(); !strings.Contains(got, "10.77.1.0/24") || !strings.Contains(got, "VPN") {
		t.Errorf("stderr %q", got)
	}
}

func TestDoctorFailsAndNamesTheExtraSubnetThatAnotherNetworkUses(t *testing.T) {
	h, _, eng := labNetDoctor(t)
	eng.NetworkList = []stack.NetworkInfo{
		{Name: "bridge", Subnets: []string{"172.17.0.0/16"}},
		{Name: "rq-clash", Subnets: []string{"10.77.1.64/26"}},
	}
	wantCheck(t, h, "lab_subnet", "fail",
		"The Docker network rq-clash uses 10.77.1.64/26, which overlaps the subnet 10.77.1.0/24 of the lab network lab2. A VPN may use this subnet too.")
}

func TestDoctorSaysEveryLabSubnetIsFreeWhenNoNetworkOverlaps(t *testing.T) {
	h, _, eng := labNetDoctor(t)
	eng.NetworkList = []stack.NetworkInfo{{Name: "bridge", Subnets: []string{"172.17.0.0/16"}}}
	wantCheck(t, h, "lab_subnet", "ok", "10.77.0.0/24, 10.77.1.0/24 are free")
}

func TestResetKeepsTheExtraNetworksAndCutsOnlyTheBoxFromEgress(t *testing.T) {
	h, _, eng := labQuestWith(t, labNetQuestYML)

	if code := h.run("sandbox", "reset", "--yes"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if got, want := resetCalls(eng), []string{"recreate", "disconnect rq-fixture-lab_egress"}; !slices.Equal(got, want) {
		t.Errorf("calls %v, want %v", got, want)
	}
	for _, c := range eng.Calls() {
		if c.Method == "Network" && (c.Container != "quest-box" || c.Network != "rq-fixture-lab_egress") {
			t.Errorf("network call %+v", c)
		}
	}
	for _, c := range upCalls(eng) {
		if c.Up.ForceRecreate && !slices.Equal(c.Up.Services, []string{"box", "router", "server"}) {
			t.Errorf("recreated %v", c.Up.Services)
		}
	}
}

func TestDownRemovesTheProjectSoComposeTakesEveryNetworkOfTheLabWithIt(t *testing.T) {
	h, _, eng := labQuestWith(t, labNetQuestYML)

	if code := h.run("sandbox", "down"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	var downs []stacktest.Call
	for _, c := range eng.Calls() {
		if c.Method == "Down" {
			downs = append(downs, c)
		}
	}
	if len(downs) != 1 || downs[0].Project.Name != labProject {
		t.Errorf("downs %+v", downs)
	}
}
