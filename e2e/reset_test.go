//go:build e2e

package e2e_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack"
)

func upFixtureLab(t *testing.T) (s stack.Stack, p stack.Project, quest practice.Quest, keys string) {
	t.Helper()
	repo := practice.Repo{Dir: t.TempDir()}
	quest = repo.QuestFolder("fixture/lab")
	if err := os.CopyFS(quest.Dir, os.DirFS(fixtureLabDir)); err != nil {
		t.Fatal(err)
	}
	p = stack.Project{Name: randomName(t), Files: []string{quest.ComposeFile()}}
	s = stack.NewStack(stack.NewCLI(os.Environ(), nil), repo, quest)
	t.Cleanup(func() {
		if out, code := docker(t, quest.Dir, nil, "compose", "-p", p.Name, "down", "-v", "--remove-orphans"); code != 0 {
			t.Errorf("compose down: %s", out)
		}
	})
	if err := s.UpLab(context.Background(), p, 0); err != nil {
		t.Fatal(err)
	}
	return s, p, quest, filepath.Join(repo.Dir, ".rq", "keys", quest.Folder)
}

func contents(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAFileMadeInTheBoxBeforeResetIsGoneAfterItAndAStarterFileIsNot(t *testing.T) {
	s, p, quest, keys := upFixtureLab(t)
	if out, code := inQuestBox(t, "root", "touch /tmp/x && useradd ghost"); code != 0 {
		t.Fatalf("cannot dirty the box: %s", out)
	}
	starter := filepath.Join(quest.Dir, "challenge", "starter", "logsum")
	kept := []string{starter, filepath.Join(keys, "tester"), filepath.Join(keys, "tester.pub")}
	before := map[string]string{}
	for _, f := range kept {
		before[f] = contents(t, f)
	}
	oldHosts := contents(t, filepath.Join(keys, "known_hosts"))

	if err := s.Reset(context.Background(), p); err != nil {
		t.Fatal(err)
	}

	if out, code := inQuestBox(t, "root", "test ! -e /tmp/x"); code != 0 {
		t.Errorf("/tmp/x survived the reset: %s", out)
	}
	if out, code := inQuestBox(t, "root", "id ghost"); code == 0 {
		t.Errorf("the user survived the reset: %s", out)
	}
	if out, code := inQuestBox(t, "player", "cat /work/logsum"); code != 0 || out != strings.TrimSpace(before[starter]) {
		t.Errorf("/work/logsum: exit %d, %q", code, out)
	}
	for _, f := range kept {
		if got := contents(t, f); got != before[f] {
			t.Errorf("%s changed", f)
		}
	}
	hostKey, _ := inQuestBox(t, "root", "cut -d' ' -f1,2 /opt/rq/ssh_host_ed25519_key.pub")
	if got := contents(t, filepath.Join(keys, "known_hosts")); got == oldHosts || !strings.Contains(got, hostKey) {
		t.Errorf("known_hosts does not hold the new host key %q: %q", hostKey, got)
	}
}

func TestAfterResetTheBoxCannotResolveAPublicNameQuicklyAndStillResolvesThePeer(t *testing.T) {
	s, p, _, _ := upFixtureLab(t)
	if out, code := inQuestBox(t, "player", "getent hosts example.com"); code != 0 {
		t.Fatalf("before the reset the box cannot resolve example.com: exit %d, %q", code, out)
	}

	if err := s.Reset(context.Background(), p); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	out, code := inQuestBox(t, "player", "getent hosts example.com")
	took := time.Since(start)
	t.Logf("getent hosts example.com: exit %d after %v", code, took)
	if code == 0 {
		t.Errorf("the box resolved example.com: %q", out)
	}
	if took >= 3*time.Second {
		t.Errorf("it took %v to fail, want under 3 s", took)
	}
	out, code = inQuestBox(t, "player", "getent hosts datasrv")
	if fields := strings.Fields(out); code != 0 || len(fields) == 0 || fields[0] != "10.77.0.11" {
		t.Errorf("getent hosts datasrv: exit %d, %q", code, out)
	}
}
