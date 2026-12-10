//go:build e2e

package stack_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/internal/stack"
)

const sleeperCompose = `
services:
  app:
    image: debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0
    command: ["sleep", "300"]
    init: true
    stop_grace_period: 1s
    labels:
      rq.e2e: sleeper
    healthcheck:
      test: ["CMD", "true"]
      interval: 1s
    networks: [default, spare]

networks:
  spare:
    internal: true
`

func sleeper(t *testing.T) (*stack.CLI, stack.Project, string) {
	t.Helper()
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	compose := filepath.Join(t.TempDir(), "compose.yml")
	if err := os.WriteFile(compose, []byte(sleeperCompose), 0o644); err != nil {
		t.Fatal(err)
	}
	p := stack.Project{Name: "rq-test-" + hex.EncodeToString(b), Files: []string{compose}}
	engine := stack.NewCLI(os.Environ(), nil)
	t.Cleanup(func() {
		if err := engine.Down(context.Background(), p, true); err != nil {
			t.Error(err)
		}
	})
	if err := engine.Up(context.Background(), p, stack.UpOpts{WaitTimeout: 60 * time.Second}); err != nil {
		t.Fatal(err)
	}
	return engine, p, p.Name + "-app-1"
}

func TestRealNetwork(t *testing.T) {
	engine, p, container := sleeper(t)
	ctx := context.Background()
	spare := p.Name + "_spare"

	for _, op := range []stack.NetOp{stack.NetDisconnect, stack.NetDisconnect, stack.NetConnect} {
		if err := engine.Network(ctx, op, spare, container); err != nil {
			t.Fatalf("%s: %v", op, err)
		}
	}
	if err := engine.Network(ctx, stack.NetDisconnect, p.Name+"_nosuch", container); err == nil {
		t.Error("a missing network must be an error")
	}
	if err := engine.Network(ctx, stack.NetDisconnect, spare, p.Name+"-nosuch"); err == nil {
		t.Error("a missing container must be an error")
	}
}

func TestRealInspect(t *testing.T) {
	engine, p, container := sleeper(t)
	ctx := context.Background()

	got, err := engine.Inspect(ctx, container)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got.Image, "sha256:") || got.State != "running" || got.OOMKilled || got.Health != "healthy" || got.Labels["rq.e2e"] != "sleeper" {
		t.Fatalf("running container: %+v", got)
	}

	if err := engine.Stop(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got, err := engine.Inspect(ctx, container); err != nil || got.State != "exited" {
		t.Fatalf("after stop the container must still exist: %+v, %v", got, err)
	}
	if _, err := engine.Inspect(ctx, p.Name+"-nosuch"); err == nil {
		t.Error("a missing container must be an error")
	}
}

func TestRealProjects(t *testing.T) {
	engine, p, _ := sleeper(t)
	ctx := context.Background()
	find := func() stack.ProjectInfo {
		t.Helper()
		projects, err := engine.Projects(ctx)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(projects, func(x stack.ProjectInfo) bool { return x.Name == p.Name })
		if i < 0 {
			t.Fatalf("%s is not listed", p.Name)
		}
		return projects[i]
	}
	sameFile := func(files []string) bool {
		if len(files) != 1 {
			return false
		}
		got, errGot := os.Stat(files[0])
		want, errWant := os.Stat(p.Files[0])
		return errGot == nil && errWant == nil && os.SameFile(got, want)
	}

	if got := find(); got.Status != "running(1)" || !sameFile(got.Files) {
		t.Fatalf("running project: %+v", got)
	}
	if err := engine.Stop(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got := find(); got.Status != "exited(1)" {
		t.Fatalf("a stopped project must still be listed: %+v", got)
	}
}
