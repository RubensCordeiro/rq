package stack_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
)

const labComposeYml = `services: {}
networks:
  lab:
    internal: true
  egress: {}
`

func resetLab(t *testing.T, fake *stacktest.Fake, compose string) (stack.Stack, stack.Project, string) {
	t.Helper()
	s, keys := questWith(t, fake, map[string]string{"quest.yml": labQuestYml, "compose.yml": compose})
	s.UID, s.GID = os.Getuid(), os.Getgid()
	return s, stack.Project{Name: "rq-fixture-lab", Files: []string{"/quest/compose.yml"}}, keys
}

func TestResetRecreatesThenRewritesKnownHostsThenDisconnectsEgress(t *testing.T) {
	fake := hostKeys(map[string]string{"quest-box": boxHostKey})
	s, p, keys := resetLab(t, fake, labComposeYml)

	if err := s.Reset(context.Background(), p); err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, c := range fake.Calls() {
		switch c.Method {
		case "Up":
			got = append(got, "Up "+strings.Join(c.Up.Services, ","))
			if c.Up.WaitTimeout != 60*time.Second {
				t.Errorf("budget %v, want 60 s", c.Up.WaitTimeout)
			}
			if !c.Up.ForceRecreate {
				t.Error("up without --force-recreate")
			}
		case "Exec":
			got = append(got, "Exec "+c.Container)
		case "Network":
			got = append(got, "Network "+string(c.NetOp)+" "+c.Network+" "+c.Container)
		}
	}
	want := []string{"Up box,datasrv", "Exec quest-box", "Network disconnect rq-fixture-lab_egress quest-box"}
	if !slices.Equal(got, want) {
		t.Errorf("calls\n got %q\nwant %q", got, want)
	}
	if known := read(t, filepath.Join(keys, "known_hosts")); !strings.Contains(known, boxHostKey) {
		t.Errorf("known_hosts %q", known)
	}
}

func TestResetTakesTheEgressNetworkNameFromTheComposeFile(t *testing.T) {
	fake := hostKeys(map[string]string{"quest-box": boxHostKey})
	s, p, _ := resetLab(t, fake, "services: {}\nnetworks:\n  egress: {name: outside}\n")

	if err := s.Reset(context.Background(), p); err != nil {
		t.Fatal(err)
	}

	calls := fake.Calls()
	if last := calls[len(calls)-1]; last.Method != "Network" || last.Network != "outside" {
		t.Errorf("last call %+v, want a disconnect from outside", last)
	}
}
