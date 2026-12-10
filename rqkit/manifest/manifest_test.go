package manifest_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit/manifest"
)

const full = `id: demo/quest
title: Demo Quest
size: S
challenge_version: 1.2.0
kind: challenge
channels: [http, exec]
brief_template: guided
budgets: {stage_s: 90, run_s: 240}
exec_as:
  box: [player, root]
probe_budget_s: 200
stages:
  - id: S1
    title: It starts
    ask: The service says when it is ready.
    decision_points:
      - id: S1.DP1
        part: what
        ask: What is built?
      - {id: S1.DP2, part: settings, ask: "Which port?"}
      - {id: S1.DP3, part: behaviour, ask: "What does it keep?"}
      - {id: S1.DP4, part: reach, ask: "Who calls it?"}
      - {id: S1.DP5, part: failure, ask: "What if it is down?"}
    facts: [inspect, history]
    probes: [cache_hit]
  - id: S2
    name: It remembers
anti_cheat: [AC1, AC2]
extensions:
  - {id: X1, title: Faster, xp: 10}
`

func TestManifestWithAsksAndDecisionPointsReadsIntoTheType(t *testing.T) {
	got, err := manifest.Read([]byte(full))
	if err != nil {
		t.Fatal(err)
	}
	want := manifest.Manifest{
		ID:               "demo/quest",
		Title:            "Demo Quest",
		ChallengeVersion: "1.2.0",
		Kind:             "challenge",
		Channels:         []string{"http", "exec"},
		BriefTemplate:    "guided",
		Stages: []manifest.Stage{
			{
				ID:    "S1",
				Title: "It starts",
				Ask:   "The service says when it is ready.",
				DecisionPoints: []manifest.DecisionPoint{
					{ID: "S1.DP1", Part: "what", Ask: "What is built?"},
					{ID: "S1.DP2", Part: "settings", Ask: "Which port?"},
					{ID: "S1.DP3", Part: "behaviour", Ask: "What does it keep?"},
					{ID: "S1.DP4", Part: "reach", Ask: "Who calls it?"},
					{ID: "S1.DP5", Part: "failure", Ask: "What if it is down?"},
				},
				Facts:  []string{"inspect", "history"},
				Probes: []any{"cache_hit"},
			},
			{ID: "S2", Title: "It remembers"},
		},
		AntiCheat:    []string{"AC1", "AC2"},
		Extensions:   []manifest.Extension{{ID: "X1", Title: "Faster"}},
		Budgets:      manifest.Budgets{StageS: 90, RunS: 240},
		ExecAs:       map[string][]string{"box": {"player", "root"}},
		ProbeBudgetS: 200,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func refused(t *testing.T, yml, want string) {
	t.Helper()
	_, err := manifest.Read([]byte(yml))
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error = %v, want it to mention %q", err, want)
	}
}

func accepted(t *testing.T, yml string) {
	t.Helper()
	if _, err := manifest.Read([]byte(yml)); err != nil {
		t.Errorf("refused:\n%s\n%v", yml, err)
	}
}

func TestManifestBriefTemplate(t *testing.T) {
	for _, level := range []string{"guided", "parts", "blank"} {
		accepted(t, "brief_template: "+level+"\n")
	}
	accepted(t, "id: demo\n")
	refused(t, "brief_template: freeform\n", `brief_template "freeform"`)
}

func TestManifestDecisionPointPartOutsideTheFiveIsRefused(t *testing.T) {
	for _, part := range []string{"why", "When it fails", `""`} {
		refused(t, "stages:\n  - id: S1\n    decision_points:\n      - {id: S1.DP1, part: "+part+"}\n", "S1.DP1")
	}
}

func TestManifestDecisionPointIDOfAnotherStageIsRefused(t *testing.T) {
	for _, id := range []string{"S2.DP1", "S10.DP1", "DP1"} {
		refused(t, "stages:\n  - id: S1\n    decision_points:\n      - {id: "+id+", part: what}\n", "must start with S1.")
	}
}

func TestManifestDuplicateIDsAreRefused(t *testing.T) {
	for name, c := range map[string]struct{ yml, want string }{
		"Stage":          {"stages: [{id: S1}, {id: S1}]\n", "Stage S1 twice"},
		"Decision Point": {"stages:\n  - id: S1\n    decision_points:\n      - {id: S1.DP1, part: what}\n      - {id: S1.DP1, part: reach}\n", "S1.DP1 twice"},
		"anti-cheat":     {"anti_cheat: [AC1, AC1]\n", "AC1 twice"},
		"Extension":      {"extensions: [{id: X1}, {id: X1}]\n", "X1 twice"},
	} {
		t.Run(name, func(t *testing.T) { refused(t, c.yml, c.want) })
	}
}

func TestManifestAntiCheatIDMustBeACAndANumber(t *testing.T) {
	accepted(t, "anti_cheat: [AC1, AC12]\n")
	for _, id := range []string{"AC", "A1", "AC1.R1", "ac1", "X1"} {
		refused(t, "anti_cheat: ["+id+"]\n", "AC<n>")
	}
}

func TestManifestExtensionIDMustBeXAndANumber(t *testing.T) {
	accepted(t, "extensions: [{id: X1}, {id: X12}]\n")
	for _, id := range []string{"X", "E1", "X1.R1", "x1", "AC1"} {
		refused(t, "extensions: [{id: "+id+"}]\n", "X<n>")
	}
}
