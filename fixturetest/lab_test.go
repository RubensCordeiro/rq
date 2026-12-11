package fixturetest_test

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const labDir = "../testdata/fixture-lab-quest"

type decisionPoint struct {
	ID   string `yaml:"id"`
	Part string `yaml:"part"`
	Ask  string `yaml:"ask"`
}

type labStage struct {
	ID             string          `yaml:"id"`
	Title          string          `yaml:"title"`
	Ask            string          `yaml:"ask"`
	DecisionPoints []decisionPoint `yaml:"decision_points"`
}

type labChallenge struct {
	ID               string              `yaml:"id"`
	ChallengeVersion string              `yaml:"challenge_version"`
	Size             string              `yaml:"size"`
	Channels         []string            `yaml:"channels"`
	BriefTemplate    string              `yaml:"brief_template"`
	Stages           []labStage          `yaml:"stages"`
	ExecAs           map[string][]string `yaml:"exec_as"`
	AntiCheat        []string            `yaml:"anti_cheat"`
	Extensions       []struct {
		ID    string `yaml:"id"`
		Title string `yaml:"title"`
	} `yaml:"extensions"`
}

func labFile(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func labManifest(t *testing.T, dir string) labChallenge {
	t.Helper()
	var c labChallenge
	if err := yaml.Unmarshal([]byte(labFile(t, dir, "challenge/challenge.yml")), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestFixtureLabManifestNamesTheChallengeItsAntiCheatAndItsExtension(t *testing.T) {
	c := labManifest(t, labDir)

	if c.ID != "fixture/lab" || c.ChallengeVersion != "1.0.0" || c.Size != "S" || c.BriefTemplate != "guided" {
		t.Errorf("id %q, version %q, size %q, brief_template %q", c.ID, c.ChallengeVersion, c.Size, c.BriefTemplate)
	}
	if !slices.Equal(c.Channels, []string{"exec", "files"}) {
		t.Errorf("channels: %v", c.Channels)
	}
	if !slices.Equal(c.AntiCheat, []string{"AC1"}) {
		t.Errorf("anti_cheat: %v", c.AntiCheat)
	}
	if len(c.Extensions) != 1 || c.Extensions[0].ID != "X1" || c.Extensions[0].Title != "It filters by level" {
		t.Errorf("extensions: %v", c.Extensions)
	}
}

func stageParts(t *testing.T, dir string) []string {
	t.Helper()
	var got []string
	for _, s := range labManifest(t, dir).Stages {
		parts := []string{s.ID}
		if s.Title == "" || s.Ask == "" {
			t.Errorf("%s: title %q, ask %q", s.ID, s.Title, s.Ask)
		}
		for _, dp := range s.DecisionPoints {
			if !strings.HasPrefix(dp.ID, s.ID+".") || dp.Ask == "" {
				t.Errorf("%s: decision point %q asks %q", s.ID, dp.ID, dp.Ask)
			}
			parts = append(parts, strings.TrimPrefix(dp.ID, s.ID+".")+"="+dp.Part)
		}
		got = append(got, strings.Join(parts, " "))
	}
	return got
}

func TestFixtureLabEveryStageHasAnAskAndThreeDecisionPointsWithKnownParts(t *testing.T) {
	want := []string{
		"S1 DP1=what DP2=settings DP3=behaviour",
		"S2 DP1=what DP2=behaviour DP3=failure",
		"S3 DP1=settings DP2=reach DP3=failure",
		"S4 DP1=failure DP2=failure DP3=behaviour",
		"S5 DP1=settings DP2=what DP3=behaviour",
	}
	if got := stageParts(t, labDir); !slices.Equal(got, want) {
		t.Errorf("stages:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestFixtureLabEverySpecSectionStartsWithItsAsk(t *testing.T) {
	specSectionsStartWithTheirAsk(t, labDir)
}

func specSectionsStartWithTheirAsk(t *testing.T, dir string) {
	t.Helper()
	spec := labFile(t, dir, "challenge/SPEC.md")
	stages := labManifest(t, dir).Stages

	if got := strings.Count(spec, "\n## Stage "); got != len(stages) {
		t.Errorf("SPEC.md has %d Stage sections, the manifest %d Stages", got, len(stages))
	}
	for i, s := range stages {
		heading := fmt.Sprintf("\n## Stage %d: %s\n\n", i+1, s.Title)
		_, body, found := strings.Cut(spec, heading)
		if !found || !strings.HasPrefix(body, s.Ask+"\n") {
			t.Errorf("%s: the section %q does not start with the Ask", s.ID, strings.TrimSpace(heading))
		}
	}
}

func TestFixtureLabEveryBriefHasTheFiveHeadingsWithTheStageQuestionsUnderTheirPart(t *testing.T) {
	briefsHoldTheStageQuestionsUnderTheirPart(t, labDir)
}

func briefsHoldTheStageQuestionsUnderTheirPart(t *testing.T, dir string) {
	t.Helper()
	headings := []string{"What", "Settings", "Behaviour", "Reached by", "When it fails"}
	headingOf := map[string]string{
		"what": "What", "settings": "Settings", "behaviour": "Behaviour", "reach": "Reached by", "failure": "When it fails",
	}
	for _, s := range labManifest(t, dir).Stages {
		var found []string
		questions := map[string][]string{}
		for _, line := range strings.Split(labFile(t, dir, "challenge/briefs/"+s.ID+".md"), "\n") {
			if heading, ok := strings.CutPrefix(line, "## "); ok {
				found = append(found, heading)
			} else if len(found) > 0 && line != "" {
				last := found[len(found)-1]
				questions[last] = append(questions[last], line)
			}
		}
		if !slices.Equal(found, headings) {
			t.Errorf("%s: headings %v", s.ID, found)
		}
		want := map[string][]string{}
		for _, dp := range s.DecisionPoints {
			want[headingOf[dp.Part]] = append(want[headingOf[dp.Part]], "- "+dp.Ask)
		}
		if !maps.EqualFunc(questions, want, slices.Equal) {
			t.Errorf("%s: questions %q, want %q", s.ID, questions, want)
		}
	}
}
