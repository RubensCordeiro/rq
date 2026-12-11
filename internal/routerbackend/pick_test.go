package routerbackend

import (
	"os"
	"strings"
	"testing"
)

func TestPickIsNftWhenNftPassesOnEveryEngine(t *testing.T) {
	got, err := Pick([]EngineResult{
		{Engine: "orbstack", Nft: true, Legacy: true},
		{Engine: "ubuntu-24.04", Nft: true, Legacy: false},
	})
	if err != nil || got != "nft" {
		t.Fatalf("Pick = %q, %v; want nft", got, err)
	}
}

func TestPickIsLegacyWhenNftFailsOnOneEngine(t *testing.T) {
	got, err := Pick([]EngineResult{
		{Engine: "orbstack", Nft: true, Legacy: true},
		{Engine: "ubuntu-24.04-arm", Nft: false, Legacy: true},
	})
	if err != nil || got != "legacy" {
		t.Fatalf("Pick = %q, %v; want legacy", got, err)
	}
}

func TestPickIsAnErrorNamingTheEngineWhenNeitherBackendPasses(t *testing.T) {
	_, err := Pick([]EngineResult{
		{Engine: "orbstack", Nft: true, Legacy: true},
		{Engine: "colima", Nft: false, Legacy: false},
	})
	if err == nil || !strings.Contains(err.Error(), "colima") {
		t.Fatalf("err = %v; want one naming colima", err)
	}
}

func TestPickIsAnErrorWithoutEngines(t *testing.T) {
	if _, err := Pick(nil); err == nil {
		t.Fatal("want an error")
	}
}

func TestCommittedBackendIsNftOrLegacyAndNothingElse(t *testing.T) {
	b, err := os.ReadFile("../../lab/router/backend")
	if err != nil {
		t.Fatal(err)
	}
	if s := string(b); s != "nft\n" && s != "legacy\n" {
		t.Fatalf("lab/router/backend = %q; want nft or legacy and a newline", s)
	}
}
