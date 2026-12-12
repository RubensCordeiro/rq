package fixturetest_test

import (
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const engineDir = "../testdata/fixture-engine-quest"

func TestFixtureEngineManifestNamesTheChallengeAndItsChannels(t *testing.T) {
	c := labManifest(t, engineDir)

	if c.ID != "tiny-image" || c.ChallengeVersion != "1.0.0" || c.Size != "S" || c.BriefTemplate != "guided" {
		t.Errorf("id %q, version %q, size %q, brief_template %q", c.ID, c.ChallengeVersion, c.Size, c.BriefTemplate)
	}
	if !slices.Equal(c.Channels, []string{"http", "facts"}) {
		t.Errorf("channels: %v", c.Channels)
	}
}

func TestFixtureEngineQuestIsAnEngineQuestWithARegistryATofuAndAnApp(t *testing.T) {
	var q struct {
		ID       string   `yaml:"id"`
		Required bool     `yaml:"required"`
		Fixture  bool     `yaml:"fixture"`
		Services []string `yaml:"services"`
		Tools    []string `yaml:"tools"`
		Sandbox  struct {
			Kind string `yaml:"kind"`
		} `yaml:"sandbox"`
		App struct {
			Service string `yaml:"service"`
			Port    int    `yaml:"port"`
		} `yaml:"app"`
	}
	if err := yaml.Unmarshal([]byte(labFile(t, engineDir, "quest.yml")), &q); err != nil {
		t.Fatal(err)
	}

	if q.ID != "fixture/engine" || !q.Required || !q.Fixture || q.Sandbox.Kind != "engine" {
		t.Errorf("quest: %+v", q)
	}
	if !slices.Equal(q.Services, []string{"registry"}) || !slices.Equal(q.Tools, []string{"tofu"}) {
		t.Errorf("services %v, tools %v", q.Services, q.Tools)
	}
	if q.App.Service != "hello" || q.App.Port != 8080 {
		t.Errorf("app: %+v", q.App)
	}
}

func TestFixtureEngineEveryStageHasAnAskAndThreeDecisionPointsWithKnownParts(t *testing.T) {
	want := []string{
		"S1 DP1=what DP2=settings DP3=reach",
		"S2 DP1=settings DP2=behaviour DP3=what",
		"S3 DP1=settings DP2=behaviour DP3=what",
		"S4 DP1=what DP2=failure DP3=settings",
	}
	if got := stageParts(t, engineDir); !slices.Equal(got, want) {
		t.Errorf("stages:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestFixtureEngineEverySpecSectionStartsWithItsAsk(t *testing.T) {
	specSectionsStartWithTheirAsk(t, engineDir)
}

func TestFixtureEngineEveryBriefHasTheFiveHeadingsWithTheStageQuestionsUnderTheirPart(t *testing.T) {
	briefsHoldTheStageQuestionsUnderTheirPart(t, engineDir)
}

func TestFixtureEngineStagesNameTheirFactsAndProbes(t *testing.T) {
	var c struct {
		Stages []struct {
			ID     string   `yaml:"id"`
			Facts  []string `yaml:"facts"`
			Probes []struct {
				ID string `yaml:"id"`
			} `yaml:"probes"`
		} `yaml:"stages"`
	}
	if err := yaml.Unmarshal([]byte(labFile(t, engineDir, "challenge/challenge.yml")), &c); err != nil {
		t.Fatal(err)
	}

	facts := map[string][]string{"S1": nil, "S2": {"inspect"}, "S3": nil, "S4": nil}
	probes := map[string]string{"S1": "header_check", "S2": "", "S3": "cache_hit_after_edit", "S4": "image_scan"}
	for _, s := range c.Stages {
		if !slices.Equal(s.Facts, facts[s.ID]) {
			t.Errorf("%s: facts %v", s.ID, s.Facts)
		}
		var got string
		if len(s.Probes) > 0 {
			got = s.Probes[0].ID
		}
		if len(s.Probes) > 1 || got != probes[s.ID] {
			t.Errorf("%s: probes %v", s.ID, s.Probes)
		}
	}
}

func TestFixtureEngineStarterHoldsOnlyAFailingDockerfileAComposeFileAndTheDepsList(t *testing.T) {
	dockerfile := strings.TrimSpace(labFile(t, engineDir, "challenge/starters/python-fastapi/Dockerfile"))
	if dockerfile != "FROM scratch" {
		t.Errorf("Dockerfile: %q", dockerfile)
	}
	if got := kitFilesOf(t, engineDir, "python-fastapi"); !slices.Contains(got, "challenge/starter/deps.txt") ||
		!slices.Contains(got, "challenge/starter/compose.yml") || !slices.Contains(got, "challenge/starter/Dockerfile") {
		t.Errorf("kit: %v", got)
	}
}

func TestFixtureEngineQuestHoldsNoRoadmapShText(t *testing.T) {
	for _, name := range []string{"challenge/SPEC.md", "challenge/challenge.yml", "quest.yml"} {
		if strings.Contains(strings.ToLower(labFile(t, engineDir, name)), "roadmap.sh") {
			t.Errorf("%s names roadmap.sh", name)
		}
	}
}
