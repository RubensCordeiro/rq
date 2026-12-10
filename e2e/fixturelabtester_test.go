//go:build e2e

package e2e_test

import (
	"encoding/json"
	"slices"
	"testing"
)

const labTesterImage = "rq-fixture-lab-tester:local"

func TestFixtureLabTesterImageHoldsOnlyTheTesterBinary(t *testing.T) {
	holdsOnlyTheTester(t, labTesterImage)
}

func TestFixtureLabTesterImageDescribesItsStagesAntiCheatAndExtension(t *testing.T) {
	out, code := docker(t, ".", nil, "run", "--rm", "--name", randomName(t), labTesterImage, "describe")
	if code != 0 {
		t.Fatalf("describe: exit %d: %s", code, out)
	}
	type stages []struct {
		ID string `json:"id"`
	}
	var d struct {
		Stages     stages `json:"stages"`
		AntiCheat  stages `json:"anti_cheat"`
		Extensions stages `json:"extensions"`
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, c := range []struct {
		got  stages
		want []string
	}{
		{d.Stages, []string{"S1", "S2", "S3", "S4", "S5"}},
		{d.AntiCheat, []string{"AC1"}},
		{d.Extensions, []string{"X1"}},
	} {
		var ids []string
		for _, s := range c.got {
			ids = append(ids, s.ID)
		}
		if !slices.Equal(ids, c.want) {
			t.Errorf("got %v, want %v", ids, c.want)
		}
	}
}
