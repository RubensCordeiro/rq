//go:build e2e

package e2e_test

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/RubensCordeiro/rq/rqkit/results"
)

const (
	questDir = "../testdata/fixture-quest"
	image    = "rq-fixture-hello-counter-tester:local"
)

func docker(t *testing.T, dir string, env []string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command("docker", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if ee, ok := err.(*exec.ExitError); ok {
		return out.String(), ee.ExitCode()
	}
	if err != nil {
		t.Fatalf("docker %v: %v", args, err)
	}
	return out.String(), 0
}

func randomName(t *testing.T) string {
	t.Helper()
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "rq-test-" + hex.EncodeToString(b)
}

func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return fmt.Sprint(l.Addr().(*net.TCPAddr).Port)
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	b, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func expected(t *testing.T) map[string]map[string]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(questDir, "expected.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]map[string]string
	if err := yaml.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func runAgainst(t *testing.T, which, sourceDir string) {
	t.Helper()
	kit := t.TempDir()
	copyFile(t, filepath.Join(questDir, "compose.yml"), filepath.Join(kit, "compose.yml"))
	copyFile(t, filepath.Join(sourceDir, "app.py"), filepath.Join(kit, "challenge", "starter", "app.py"))
	project := randomName(t)
	out := filepath.Join(kit, "out")
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	env := []string{"RQ_APP_PORT=" + freePort(t), "RQ_OUT_DIR=" + out}
	t.Cleanup(func() {
		docker(t, kit, env, "compose", "-p", project, "--profile", "app", "--profile", "test", "down", "-v", "--remove-orphans")
	})
	if o, code := docker(t, kit, env, "compose", "-p", project, "--profile", "app", "up", "-d", "--wait"); code != 0 {
		t.Fatalf("app did not start:\n%s", o)
	}
	want := expected(t)[which]
	got := map[string]string{}
	for _, stage := range []string{"S1", "S2"} {
		stageEnv := append(append([]string{}, env...), "RQ_STAGES="+stage)
		o, code := docker(t, kit, stageEnv, "compose", "-p", project, "--profile", "test", "run", "--rm", "--no-deps", "-T", "--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()), "test")
		p, err := results.ReadPart(out)
		if err != nil {
			t.Fatalf("stage %s: no part.json (%v); compose run exited %d:\n%s", stage, err, code, o)
		}
		for _, s := range p.Stages {
			for _, r := range s.Requirements {
				got[r.ID] = string(r.Status)
			}
		}
	}
	for id, status := range want {
		if got[id] != status {
			t.Errorf("%s: %s is %q, want %q", which, id, got[id], status)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%s: ran %v, expected.yml lists %v", which, got, want)
	}
}

func TestStarterFailsAndReferenceSolutionPassesRealContainers(t *testing.T) {
	for _, c := range []struct{ which, dir string }{
		{"starter", filepath.Join(questDir, "challenge", "starters", "python-fastapi")},
		{"solution", filepath.Join(questDir, "challenge", "solutions", "python-fastapi")},
	} {
		t.Run(c.which, func(t *testing.T) { runAgainst(t, c.which, c.dir) })
	}
}

func TestTesterImageHoldsOnlyTheTesterBinary(t *testing.T) {
	holdsOnlyTheTester(t, image)
}

func holdsOnlyTheTester(t *testing.T, image string) {
	t.Helper()
	name := randomName(t)
	if o, code := docker(t, ".", nil, "create", "--name", name, image); code != 0 {
		t.Fatalf("create: %s", o)
	}
	t.Cleanup(func() { docker(t, ".", nil, "rm", "-f", name) })
	cmd := exec.Command("sh", "-c", "docker export "+name+" | tar -t")
	b, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if strings.HasSuffix(line, "/") || line == ".dockerenv" {
			continue
		}
		if strings.HasPrefix(line, "dev/") || strings.HasPrefix(line, "etc/") {
			continue
		}
		files = append(files, line)
	}
	if len(files) != 1 || files[0] != "tester" {
		t.Fatalf("image files: %v", files)
	}
}
