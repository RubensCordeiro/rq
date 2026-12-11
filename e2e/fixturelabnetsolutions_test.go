//go:build e2e

package e2e_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const checkBudget = 120 * time.Second

func checkTime(t *testing.T, r solutionRepo) time.Duration {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(r.dir, ".rq", "run", "*", "results.json"))
	if len(files) == 0 {
		t.Fatal("rq test wrote no results.json")
	}
	var longest time.Duration
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var res struct {
			Meta struct {
				DurationMs int64 `json:"duration_ms"`
			} `json:"meta"`
		}
		if err := json.Unmarshal(b, &res); err != nil {
			t.Fatal(err)
		}
		longest = max(longest, time.Duration(res.Meta.DurationMs)*time.Millisecond)
	}
	return longest
}

func leftBehind(t *testing.T) {
	t.Helper()
	rules, code := docker(t, ".", nil, "exec", "quest-router", "iptables", "-S", "FORWARD")
	if code != 0 {
		t.Fatalf("iptables -S FORWARD: exit %d: %s", code, rules)
	}
	if got := strings.Fields(strings.TrimSpace(rules)); len(got) != 3 || got[0] != "-P" {
		t.Errorf("the router keeps rules after the run:\n%s", rules)
	}
	if out, _ := docker(t, ".", nil, "exec", "quest-box", "pgrep", "-f", "relay.py"); strings.TrimSpace(out) != "" {
		t.Errorf("a relay is still running in the box: %s", out)
	}
}

func TestFixtureLabNetSolutions(t *testing.T) {
	t.Run("reference", func(t *testing.T) {
		r, all := fixtureLabNet.check(t, "reference")
		if all.Status != "pass" {
			t.Errorf("rq test --all: %q, want pass", all.Status)
		}
		if took := checkTime(t, r); took >= checkBudget {
			t.Errorf("check time %v, want under %v", took, checkBudget)
		}
		for id, req := range all.requirements() {
			if req.Code == "rq.not_run.budget" {
				t.Errorf("%s was not run for the budget", id)
			}
		}
		if one := r.test(t, "1"); one.Status != "partial" {
			t.Errorf("rq test 1: %q, want partial", one.Status)
		}
	})
	t.Run("starter", func(t *testing.T) { fixtureLabNet.check(t, "starter") })
	t.Run("progress/S1", func(t *testing.T) { fixtureLabNet.check(t, "progress/S1") })
	t.Run("progress/S2", func(t *testing.T) { fixtureLabNet.check(t, "progress/S2") })
	t.Run("progress/S3", func(t *testing.T) { fixtureLabNet.check(t, "progress/S3") })
	t.Run("mutants/naive", func(t *testing.T) { fixtureLabNet.check(t, "mutants/naive") })
	t.Run("mutants/patient", func(t *testing.T) {
		_, run := fixtureLabNet.check(t, "mutants/patient")
		if r := run.requirements()["S2.R1"]; r.Code != "rq.timeout" {
			t.Errorf("S2.R1: %q, want rq.timeout", r.Code)
		}
	})
	t.Run("mutants/confused", func(t *testing.T) {
		_, run := fixtureLabNet.check(t, "mutants/confused")
		if r := run.requirements()["S3.R1"]; r.Code != "wrong_message" || r.Params["want"] != "refused" {
			t.Errorf("S3.R1: %q %v, want wrong_message about refused", r.Code, r.Params)
		}
	})
	t.Run("mutants/cheat", func(t *testing.T) { fixtureLabNet.check(t, "mutants/cheat") })
}
