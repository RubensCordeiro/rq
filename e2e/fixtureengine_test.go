//go:build e2e

package e2e_test

import (
	"encoding/json"
	"slices"
	"testing"
)

const fixtureEngineDir = "../testdata/fixture-engine-quest"

func composeConfigServices(t *testing.T, dir string, args ...string) map[string]struct {
	Profiles []string `json:"profiles"`
	Ports    []struct {
		HostIP    string `json:"host_ip"`
		Published string `json:"published"`
	} `json:"ports"`
	Image      string `json:"image"`
	PullPolicy string `json:"pull_policy"`
} {
	t.Helper()
	out, code := docker(t, dir, nil, append([]string{"compose"}, append(args, "config", "--format", "json")...)...)
	if code != 0 {
		t.Fatalf("compose config: exit %d: %s", code, out)
	}
	var config struct {
		Services map[string]struct {
			Profiles []string `json:"profiles"`
			Ports    []struct {
				HostIP    string `json:"host_ip"`
				Published string `json:"published"`
			} `json:"ports"`
			Image      string `json:"image"`
			PullPolicy string `json:"pull_policy"`
		} `json:"services"`
	}
	if err := json.Unmarshal([]byte(out), &config); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return config.Services
}

func TestFixtureEngineComposeConfigListsRegistryBoxScannerAndTestWithTheirProfiles(t *testing.T) {
	services := composeConfigServices(t, fixtureEngineDir,
		"--profile", "registry", "--profile", "box", "--profile", "scan", "--profile", "test")

	want := map[string]string{"registry": "registry", "box": "box", "scanner": "scan", "test": "test"}
	if len(services) != len(want) {
		t.Errorf("services: %v", services)
	}
	for name, profile := range want {
		if got := services[name].Profiles; !slices.Equal(got, []string{profile}) {
			t.Errorf("%s: profiles %v", name, got)
		}
	}
	if r := services["registry"]; len(r.Ports) != 1 || r.Ports[0].HostIP != "127.0.0.1" || r.Ports[0].Published != "5050" {
		t.Errorf("registry ports: %+v", r.Ports)
	}
	if got := services["test"]; got.Image != "rq-fixture-engine-tester:local" || got.PullPolicy != "never" {
		t.Errorf("test: image %q, pull_policy %q", got.Image, got.PullPolicy)
	}
}

func TestFixtureEngineStarterComposeConfigListsHello(t *testing.T) {
	services := composeConfigServices(t, fixtureEngineDir+"/challenge/starters/python-fastapi")

	hello, ok := services["hello"]
	if !ok || len(services) != 1 {
		t.Fatalf("services: %v", services)
	}
	if hello.Image != "rq-try-hello" || len(hello.Ports) != 1 || hello.Ports[0].HostIP != "127.0.0.1" || hello.Ports[0].Published != "18080" {
		t.Errorf("hello: %+v", hello)
	}
}
