//go:build e2e

package e2e_test

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"testing"
)

const labNetTesterImage = "rq-fixture-lab-net-tester:local"

func TestFixtureLabNetTesterImageHoldsOnlyTheTesterBinary(t *testing.T) {
	holdsOnlyTheTester(t, labNetTesterImage)
}

func TestFixtureLabNetTesterImageDescribesItsStagesAntiCheatAndExtension(t *testing.T) {
	out, code := docker(t, ".", nil, "run", "--rm", "--name", randomName(t), labNetTesterImage, "describe")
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
		{d.Stages, []string{"S1", "S2", "S3"}},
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

func TestFixtureLabNetTesterImageCatalogEqualsTheCommittedMessages(t *testing.T) {
	out, code := docker(t, ".", nil, "run", "--rm", "--name", randomName(t), labNetTesterImage, "catalog")
	if code != 0 {
		t.Fatalf("catalog: exit %d: %s", code, out)
	}
	committed, err := os.ReadFile(fixtureLabNetDir + "/challenge/tester/messages.en.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.TrimSpace([]byte(out)), bytes.TrimSpace(committed)) {
		t.Errorf("catalog from the image differs from messages.en.json:\n%s", out)
	}
}
