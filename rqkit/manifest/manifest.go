package manifest

import (
	"cmp"
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

var (
	antiCheatID = regexp.MustCompile(`^AC[0-9]+$`)
	extensionID = regexp.MustCompile(`^X[0-9]+$`)
)

type Manifest struct {
	ID               string              `yaml:"id"`
	Title            string              `yaml:"title"`
	ChallengeVersion string              `yaml:"challenge_version"`
	Kind             string              `yaml:"kind"`
	Channels         []string            `yaml:"channels"`
	BriefTemplate    string              `yaml:"brief_template"`
	Stages           []Stage             `yaml:"stages"`
	AntiCheat        []string            `yaml:"anti_cheat"`
	Extensions       []Extension         `yaml:"extensions"`
	Budgets          Budgets             `yaml:"budgets"`
	ExecAs           map[string][]string `yaml:"exec_as"`
	ProbeBudgetS     int                 `yaml:"probe_budget_s"`
}

func (m Manifest) StageIDs() []string {
	ids := make([]string, len(m.Stages))
	for i, s := range m.Stages {
		ids[i] = s.ID
	}
	return ids
}

type Stage struct {
	ID             string          `yaml:"id"`
	Title          string          `yaml:"title"`
	Ask            string          `yaml:"ask"`
	DecisionPoints []DecisionPoint `yaml:"decision_points"`
	Facts          []string        `yaml:"facts"`
	FactsParams    FactsParams     `yaml:"facts_params"`
	Probes         []any           `yaml:"probes"`
}

type FactsParams struct {
	ContainerLogs LogsParams `yaml:"container_logs"`
}

type LogsParams struct {
	Services []string `yaml:"services"`
	Tail     int      `yaml:"tail"`
}

// Challenge files call a Stage's title "name".
func (s *Stage) UnmarshalYAML(node *yaml.Node) error {
	type plain Stage
	var raw struct {
		Stage plain  `yaml:",inline"`
		Name  string `yaml:"name"`
	}
	if err := node.Decode(&raw); err != nil {
		return err
	}
	*s = Stage(raw.Stage)
	if s.Title == "" {
		s.Title = raw.Name
	}
	return nil
}

type DecisionPoint struct {
	ID   string `yaml:"id"`
	Part string `yaml:"part"`
	Ask  string `yaml:"ask"`
}

type Extension struct {
	ID    string `yaml:"id"`
	Title string `yaml:"title"`
}

type Budgets struct {
	StageS int `yaml:"stage_s"`
	RunS   int `yaml:"run_s"`
}

func (m Manifest) StageBudget() time.Duration {
	def := 60 * time.Second
	if m.Kind == "boss" {
		def = 90 * time.Second
	}
	return cmp.Or(time.Duration(m.Budgets.StageS)*time.Second, def)
}

func (m Manifest) RunBudget() time.Duration {
	def := 120 * time.Second
	if m.Kind == "boss" {
		def = 300 * time.Second
	}
	return cmp.Or(time.Duration(m.Budgets.RunS)*time.Second, def)
}

// ProbeBudget is the time all probes of one Stage may take together.
func (m Manifest) ProbeBudget() time.Duration {
	return min(cmp.Or(time.Duration(m.ProbeBudgetS)*time.Second, 120*time.Second), 300*time.Second)
}

// Read ignores keys it does not know. On an error it still returns what it could read.
func Read(data []byte) (Manifest, error) {
	var m Manifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return m, fmt.Errorf("not valid YAML: %w", err)
	}
	return m, check(m)
}

func check(m Manifest) error {
	switch m.BriefTemplate {
	case "", "guided", "parts", "blank":
	default:
		return fmt.Errorf("brief_template %q must be guided, parts or blank", m.BriefTemplate)
	}
	seen := map[string]bool{}
	unique := func(kind, id string) error {
		if seen[kind+" "+id] {
			return fmt.Errorf("the manifest lists %s %s twice", kind, id)
		}
		seen[kind+" "+id] = true
		return nil
	}
	for _, s := range m.Stages {
		if err := unique("Stage", s.ID); err != nil {
			return err
		}
		for _, dp := range s.DecisionPoints {
			if !strings.HasPrefix(dp.ID, s.ID+".") {
				return fmt.Errorf("the Decision Point id %q must start with %s. because it is in Stage %s", dp.ID, s.ID, s.ID)
			}
			switch dp.Part {
			case "what", "settings", "behaviour", "reach", "failure":
			default:
				return fmt.Errorf("the Decision Point %s has part %q, it must be what, settings, behaviour, reach or failure", dp.ID, dp.Part)
			}
			if err := unique("Decision Point", dp.ID); err != nil {
				return err
			}
		}
	}
	for _, id := range m.AntiCheat {
		if !antiCheatID.MatchString(id) {
			return fmt.Errorf("anti_cheat id %q must look like AC<n>", id)
		}
		if err := unique("anti-cheat check", id); err != nil {
			return err
		}
	}
	for _, x := range m.Extensions {
		if !extensionID.MatchString(x.ID) {
			return fmt.Errorf("extension id %q must look like X<n>", x.ID)
		}
		if err := unique("Extension", x.ID); err != nil {
			return err
		}
	}
	return nil
}
