//go:build e2e

package stack_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/internal/stack"
)

func TestRealVersion(t *testing.T) {
	info, err := stack.NewCLI(os.Environ(), nil).Version(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("docker %s, compose %s", info.Docker, info.Compose)
}

func TestRealStackLifecycle(t *testing.T) {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	compose, err := filepath.Abs("../../testdata/fixture-quest/compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("RQ_OUT_DIR", t.TempDir())
	p := stack.Project{Name: "rq-e2e-" + hex.EncodeToString(b), Files: []string{compose}, Profiles: []string{"test"}}
	engine := stack.NewCLI(os.Environ(), nil)
	ctx := context.Background()
	t.Cleanup(func() { _ = engine.Down(ctx, p, true) })

	err = engine.Up(ctx, p, stack.UpOpts{Services: []string{"test"}, WaitTimeout: 30 * time.Second})
	if err == nil || !strings.Contains(err.Error(), "docker compose -p "+p.Name+" logs test") {
		t.Fatalf("the fixture tester exits at once, so up must fail with the logs line, got %v", err)
	}

	got, err := engine.Ps(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Service != "test" || got[0].State != "exited" || got[0].ExitCode != 1 {
		t.Fatalf("ps: %+v", got)
	}

	var out bytes.Buffer
	exit, err := engine.Run(ctx, p, stack.RunOpts{Service: "test", Args: []string{"describe"}, Stdout: &out})
	if err != nil || exit != 0 || !strings.Contains(out.String(), `"stages"`) {
		t.Fatalf("describe: exit %d, err %v, out %q", exit, err, out.String())
	}
	exit, err = engine.Run(ctx, p, stack.RunOpts{Service: "test", Args: []string{"nosuchcmd"}})
	if err != nil || exit != 2 {
		t.Fatalf("a bad tester command must exit 2, got %d, %v", exit, err)
	}

	if err := engine.Down(ctx, p, true); err != nil {
		t.Fatal(err)
	}
	if got, err := engine.Ps(ctx, p); err != nil || len(got) != 0 {
		t.Fatalf("after down: %v, %v", got, err)
	}
}
