//go:build e2e

package e2e_test

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type netRepo struct {
	practiceRepo
	folder, project string
}

func (r netRepo) rq(t *testing.T, args ...string) (string, int) {
	t.Helper()
	return r.runRQ(t, append([]string{"--quest", r.folder}, args...)...)
}

func waitForFreeNetNames(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Minute)
	for {
		out, _ := docker(t, ".", nil, "ps", "-aq", "--filter", "name=^quest-box$", "--filter", "name=^quest-router$", "--filter", "name=^quest-server$")
		if strings.TrimSpace(out) == "" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("quest-box, quest-router or quest-server is still taken by another run")
		}
		time.Sleep(5 * time.Second)
	}
}

func newNetRepo(t *testing.T, prefix string) netRepo {
	t.Helper()
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	folder := prefix + hex.EncodeToString(b)
	r := netRepo{practiceRepo: practiceRepo{dir: t.TempDir(), rqPath: buildRQ(t)}, folder: folder, project: "rq-" + folder}
	if err := os.WriteFile(filepath.Join(r.dir, "rq.yml"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	addManifest(t, r.dir)
	if err := os.CopyFS(filepath.Join(r.dir, "quests", folder), os.DirFS(fixtureLabNetDir)); err != nil {
		t.Fatal(err)
	}
	waitForFreeNetNames(t)
	t.Cleanup(func() {
		if out, code := r.rq(t, "sandbox", "down"); code != 0 {
			t.Errorf("rq sandbox down: %s", out)
		}
	})
	return r
}

func (r netRepo) networks(t *testing.T) []string {
	t.Helper()
	out, code := docker(t, ".", nil, "network", "ls", "--filter", "label=com.docker.compose.project="+r.project, "--format", "{{.Name}}")
	if code != 0 {
		t.Fatalf("docker network ls: %s", out)
	}
	return strings.Fields(out)
}

func (r netRepo) containersOn(t *testing.T, network string) string {
	t.Helper()
	out, code := docker(t, ".", nil, "network", "inspect", r.project+"_"+network, "--format", "{{range .Containers}}{{.Name}}={{.IPv4Address}} {{end}}")
	if code != 0 {
		t.Fatalf("docker network inspect %s: %s", network, out)
	}
	return out
}

func TestLabTwoNetworks(t *testing.T) {
	r := newNetRepo(t, "test-")

	t.Run("up_prints_addresses", func(t *testing.T) {
		out, code := r.rq(t, "sandbox", "up")
		t.Logf("rq sandbox up:\n%s", out)
		want := "box up 10.77.0.10\nrouter up 10.77.0.12 10.77.1.12\nserver up 10.77.1.11\n"
		if code != 0 || !strings.Contains(out, want) {
			t.Fatalf("exit %d, want %q in\n%s", code, want, out)
		}
	})

	t.Run("crosses_the_router", func(t *testing.T) {
		if out, code := inQuestBox(t, "player", askServerCmd); code != 0 || out != "HI" {
			t.Errorf("%s: exit %d, %q", askServerCmd, code, out)
		}
	})

	t.Run("stops_when_router_stops", func(t *testing.T) {
		t.Cleanup(func() {
			if out, code := docker(t, ".", nil, "start", "quest-router"); code != 0 {
				t.Errorf("docker start: %s", out)
			}
		})
		if out, code := docker(t, ".", nil, "stop", "-t", "1", "quest-router"); code != 0 {
			t.Fatalf("docker stop: %s", out)
		}
		start := time.Now()
		out, _ := inQuestBox(t, "player", "printf 'hi\\n' | nc -w 2 server 9000")
		if took := time.Since(start); out != "" || took >= 3*time.Second {
			t.Errorf("without the router: %q after %v, want nothing within 3 s", out, took)
		}
	})

	t.Run("reset_keeps_networks", func(t *testing.T) {
		before := r.networks(t)
		if len(before) != 3 {
			t.Fatalf("networks before the reset: %v", before)
		}
		if out, code := r.rq(t, "sandbox", "reset", "--yes"); code != 0 {
			t.Fatalf("rq sandbox reset: exit %d: %s", code, out)
		}
		if after := r.networks(t); len(after) != 3 {
			t.Errorf("networks after the reset: %v, before %v", after, before)
		}
		if on := r.containersOn(t, "lab"); !strings.Contains(on, "quest-box=10.77.0.10/24") || !strings.Contains(on, "quest-router=10.77.0.12/24") {
			t.Errorf("on lab: %s", on)
		}
		if on := r.containersOn(t, "lab2"); !strings.Contains(on, "quest-router=10.77.1.12/24") || !strings.Contains(on, "quest-server=10.77.1.11/24") {
			t.Errorf("on lab2: %s", on)
		}
		if on := r.containersOn(t, "egress"); strings.Contains(on, "quest-box") {
			t.Errorf("the box is still on egress: %s", on)
		}
		if out, code := inQuestBox(t, "player", askServerCmd); code != 0 || out != "HI" {
			t.Errorf("after the reset %s: exit %d, %q", askServerCmd, code, out)
		}
	})

	t.Run("routes_come_back", func(t *testing.T) {
		mustInBox(t, "quest-box", "ip route replace 10.99.0.0/24 via 10.77.0.12 && ip route del 10.77.1.0/24")
		if out := mustInBox(t, "quest-box", "ip route"); !strings.Contains(out, "10.99.0.0/24") || strings.Contains(out, "10.77.1.0/24") {
			t.Fatalf("cannot set up the routes:\n%s", out)
		}
		if out, code := r.rq(t, "sandbox", "reset", "--yes"); code != 0 {
			t.Fatalf("rq sandbox reset: exit %d: %s", code, out)
		}
		out := mustInBox(t, "quest-box", "ip route")
		if !strings.Contains(out, "10.77.1.0/24 via 10.77.0.12") || strings.Contains(out, "10.99.0.0/24") {
			t.Errorf("after the reset ip route is:\n%s", out)
		}
	})

	t.Run("down_removes_networks", func(t *testing.T) {
		if out, code := r.rq(t, "sandbox", "down"); code != 0 {
			t.Fatalf("rq sandbox down: exit %d: %s", code, out)
		}
		if left := r.networks(t); len(left) != 0 {
			t.Errorf("networks left after down: %v", left)
		}
		out, _ := docker(t, ".", nil, "ps", "-a", "--filter", "label=com.docker.compose.project="+r.project, "-q")
		if strings.TrimSpace(out) != "" {
			t.Errorf("containers left after down: %s", out)
		}
	})
}

func TestLabTwoNetworksCleanRemovesEveryNetwork(t *testing.T) {
	r := newNetRepo(t, "netclean-")
	if out, code := r.rq(t, "sandbox", "up"); code != 0 {
		t.Fatalf("rq sandbox up: exit %d: %s", code, out)
	}
	if got := r.networks(t); len(got) != 3 {
		t.Fatalf("networks after up: %v", got)
	}

	if out, code := r.rq(t, "clean", "--yes"); code != 0 {
		t.Fatalf("rq clean: exit %d: %s", code, out)
	}

	if left := r.networks(t); len(left) != 0 {
		t.Errorf("networks left after clean: %v", left)
	}
}
