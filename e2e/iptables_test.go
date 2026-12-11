//go:build e2e

package e2e_test

import (
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
)

const iptablesGate = "RQ_E2E_IPTABLES"

var (
	checkOnce sync.Once
	checkOut  string
	checkCode int
)

func committedRun(t *testing.T) (string, int) {
	t.Helper()
	if os.Getenv(iptablesGate) == "" {
		t.Skip(iptablesGate + " is not set")
	}
	checkOnce.Do(func() { checkOut, checkCode = runCheckIptables(t) })
	return checkOut, checkCode
}

func committedBackend(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../lab/router/backend")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func runCheckIptables(t *testing.T, env ...string) (string, int) {
	t.Helper()
	cmd := exec.Command("make", "--no-print-directory", "check-iptables")
	cmd.Dir = ".."
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if ee, ok := err.(*exec.ExitError); ok {
		return string(out), ee.ExitCode()
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(out), 0
}

func backendLine(t *testing.T, out, backend string) string {
	t.Helper()
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, backend+": ") {
			return l
		}
	}
	t.Fatalf("no %s: line in:\n%s", backend, out)
	return ""
}

func leftovers(t *testing.T) string {
	t.Helper()
	var left []string
	for _, args := range [][]string{
		{"ps", "-a", "--filter", "name=rq-test-ipt", "--format", "{{.Names}}"},
		{"network", "ls", "--filter", "name=rq-test-ipt", "--format", "{{.Name}}"},
	} {
		out, code := docker(t, ".", nil, args...)
		if code != 0 {
			t.Fatalf("docker %v: %s", args, out)
		}
		left = append(left, strings.Fields(out)...)
	}
	return strings.Join(left, " ")
}

func TestEachBackendEitherPassesEveryStepOrNamesTheFailingOne(t *testing.T) {
	out, _ := committedRun(t)
	if !strings.HasPrefix(out, "engine: ") {
		t.Errorf("first line is not the engine line:\n%s", out)
	}
	const pass = ": rules ok, forward ok, drop ok, reject ok"
	if l := backendLine(t, out, committedBackend(t)); l != committedBackend(t)+pass {
		t.Errorf("the committed backend did not pass every step: %s", l)
	}
	for _, b := range []string{"nft", "legacy"} {
		l := backendLine(t, out, b)
		if l != b+pass && !strings.Contains(l, " fail: ") {
			t.Errorf("%s neither passed every step nor named the failing one: %s", b, l)
		}
	}
}

func TestADropRuleOnTheRouterTimesAConnectionOutAndAFlushBringsItBack(t *testing.T) {
	out, code := committedRun(t)
	l := backendLine(t, out, committedBackend(t))
	if !strings.Contains(l, "forward ok, drop ok, reject ok") {
		t.Errorf("drop did not time the connection out: %s", l)
	}
	if want := "committed backend " + committedBackend(t) + ": ok"; code != 0 || !strings.Contains("\n"+out, "\n"+want+"\n") {
		t.Errorf("exit %d, want 0 and the line %q after the flush:\n%s", code, want, out)
	}
}

func TestARejectRuleOnTheRouterFailsAConnectionAtOnce(t *testing.T) {
	out, _ := committedRun(t)
	if l := backendLine(t, out, committedBackend(t)); !strings.HasSuffix(l, ", reject ok") {
		t.Errorf("reject did not refuse the connection at once: %s", l)
	}
}

func TestNoContainerOrNetworkIsLeftAfterTheCheckAlsoAfterAFailedStep(t *testing.T) {
	committedRun(t)
	if left := leftovers(t); left != "" {
		t.Errorf("left after a passing run: %s", left)
	}
	out, code := runCheckIptables(t, "RQ_CHECK_IPTABLES_FAIL_AFTER_START=1")
	if code == 0 || !strings.Contains(out, "forward fail: stopped on request") {
		t.Errorf("exit %d, want nonzero with a forward failure:\n%s", code, out)
	}
	if left := leftovers(t); left != "" {
		t.Errorf("left after a failed step: %s", left)
	}
}
