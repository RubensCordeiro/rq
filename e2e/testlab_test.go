//go:build e2e

package e2e_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRqTestOneLogsInToTheBoxAndReportsTheStarterAsNotExecutable(t *testing.T) {
	r := labRepo(t)
	if err := os.WriteFile(filepath.Join(r.dir, "rq.yml"), []byte("schema: 1\nplay_language: python-fastapi\nui_language: en\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, code := r.rq(t, "test", "1", "--no-submit")
	if code != 1 || !strings.Contains(out, "S1.R1 fail: /work/logsum is not executable\n") || !strings.Contains(out, "S1.R2 fail:") ||
		!strings.Contains(out, "fail: 0 of 5 Stages") {
		t.Fatalf("first run: exit %d:\n%s", code, out)
	}

	if err := os.Chmod(filepath.Join(r.dir, "quests", "fixture-lab", "challenge", "starter", "logsum"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, code = r.rq(t, "test", "1", "--no-submit")
	if code != 1 || !strings.Contains(out, "S1.R1 pass\n") || !strings.Contains(out, "S1.R2 fail:") {
		t.Fatalf("after chmod: exit %d:\n%s", code, out)
	}
}
