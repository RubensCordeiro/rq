package fixturetest_test

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

const labNetDir = "../testdata/fixture-lab-net-quest"

func TestFixtureLabNetEveryStageHasAnAskAndThreeDecisionPointsWithKnownParts(t *testing.T) {
	want := []string{
		"S1 DP1=what DP2=settings DP3=behaviour",
		"S2 DP1=settings DP2=behaviour DP3=failure",
		"S3 DP1=behaviour DP2=failure DP3=behaviour",
	}
	if got := stageParts(t, labNetDir); !slices.Equal(got, want) {
		t.Errorf("stages:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestFixtureLabNetManifestNamesTheChallengeItsChannelsAndWhoTheTesterRunsAs(t *testing.T) {
	c := labManifest(t, labNetDir)

	if c.ID != "fixture/lab-net" || c.ChallengeVersion != "1.0.0" || c.Size != "S" || c.BriefTemplate != "guided" {
		t.Errorf("id %q, version %q, size %q, brief_template %q", c.ID, c.ChallengeVersion, c.Size, c.BriefTemplate)
	}
	if !slices.Equal(c.Channels, []string{"exec", "net"}) {
		t.Errorf("channels: %v", c.Channels)
	}
	if want := map[string][]string{"router": {"root"}, "server": {"root"}}; !maps.EqualFunc(c.ExecAs, want, slices.Equal) {
		t.Errorf("exec_as: %v", c.ExecAs)
	}
	if !slices.Equal(c.AntiCheat, []string{"AC1"}) {
		t.Errorf("anti_cheat: %v", c.AntiCheat)
	}
	if len(c.Extensions) != 1 || c.Extensions[0].ID != "X1" || c.Extensions[0].Title != "It relays UDP too" {
		t.Errorf("extensions: %v", c.Extensions)
	}
}

func TestFixtureLabNetEverySpecSectionStartsWithItsAsk(t *testing.T) {
	specSectionsStartWithTheirAsk(t, labNetDir)
}

func TestFixtureLabNetEveryBriefHasTheFiveHeadingsWithTheStageQuestionsUnderTheirPart(t *testing.T) {
	briefsHoldTheStageQuestionsUnderTheirPart(t, labNetDir)
}

func TestFixtureLabNetKitListsNoSolutionTesterSourceOrExpectedFile(t *testing.T) {
	want := []string{
		"challenge/SPEC.md",
		"challenge/briefs/S1.md",
		"challenge/briefs/S2.md",
		"challenge/briefs/S3.md",
		"challenge/challenge.yml",
		"challenge/starter/relay.py",
		"challenge/tester/messages.en.json",
		"compose.yml",
		"lab/peers/server/Dockerfile",
		"lab/peers/server/echo.py",
		"quest.yml",
		"sandbox/no-key/tester.pub",
		"sandbox/seed/setup.sh",
		"versions.yml",
	}
	if got := kitFilesOf(t, labNetDir, "python-fastapi"); !slices.Equal(got, want) {
		t.Errorf("the kit:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestFixtureLabNetEverySolutionIsExecutableAndHasNoCommentButTheShebang(t *testing.T) {
	solutionsAreExecutableWithoutComments(t, labNetDir, 8)
}
