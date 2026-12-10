package core

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/RubensCordeiro/rq/rqkit/manifest"
)

const (
	DefaultTimeout = 10 * time.Second
	MaxTimeout     = 30 * time.Second
)

var (
	requirementID          = regexp.MustCompile(`^S[0-9]+\.R[0-9]+$`)
	antiCheatRequirementID = regexp.MustCompile(`^AC[0-9]+$`)
	extensionRequirementID = regexp.MustCompile(`^X[0-9]+\.R[0-9]+$`)
	integrityRequirementID = regexp.MustCompile(`^I[0-9]+$`)
)

type Manifest = manifest.Manifest

func parseManifest(raw []byte) (Manifest, error) {
	if strings.TrimSpace(string(raw)) == "" {
		return Manifest{}, fmt.Errorf("the Tester has no embedded manifest")
	}
	m, err := manifest.Read(raw)
	if err != nil {
		return m, fmt.Errorf("the embedded manifest is not valid: %w", err)
	}
	return m, nil
}

func timeoutOf(r Requirement) time.Duration {
	if r.Timeout == 0 {
		return DefaultTimeout
	}
	return r.Timeout
}

func checkTester(cfg Config, m Manifest) []string {
	var extensions []string
	for _, x := range m.Extensions {
		extensions = append(extensions, x.ID)
	}
	reqs := map[string]bool{}
	problems := checkStages(cfg.Stages, m.StageIDs(), requirementID, "S1.R1", reqs)
	problems = append(problems, checkStages(cfg.AntiCheat, m.AntiCheat, antiCheatRequirementID, "AC1", reqs)...)
	problems = append(problems, checkStages(cfg.Extensions, extensions, extensionRequirementID, "X1.R1", reqs)...)
	problems = append(problems, checkRequirements(cfg.Integrity, integrityRequirementID, "I1", reqs)...)
	codes := map[string]bool{}
	for _, msg := range cfg.Messages {
		if codes[msg.Code()] {
			problems = append(problems, fmt.Sprintf("two messages use the code %q", msg.Code()))
		}
		codes[msg.Code()] = true
	}
	return problems
}

func checkStages(stages []Stage, listed []string, requirementID *regexp.Regexp, example string, reqs map[string]bool) []string {
	var problems []string
	inManifest := map[string]bool{}
	for _, id := range listed {
		inManifest[id] = true
	}
	inCode := map[string]bool{}
	for _, s := range stages {
		if inCode[s.ID] {
			problems = append(problems, fmt.Sprintf("Stage %s is in the code twice", s.ID))
		}
		inCode[s.ID] = true
		if !inManifest[s.ID] {
			problems = append(problems, fmt.Sprintf("Stage %s is in the code but not in the manifest", s.ID))
		}
		problems = append(problems, checkRequirements(s.Requirements, requirementID, example, reqs)...)
	}
	var missing []string
	for id := range inManifest {
		if !inCode[id] {
			missing = append(missing, id)
		}
	}
	sort.Strings(missing)
	for _, id := range missing {
		problems = append(problems, fmt.Sprintf("Stage %s is in the manifest but not in the code", id))
	}
	return problems
}

func checkRequirements(requirements []Requirement, id *regexp.Regexp, example string, reqs map[string]bool) []string {
	var problems []string
	for _, r := range requirements {
		if !id.MatchString(r.ID) {
			problems = append(problems, fmt.Sprintf("Requirement id %q must look like %s", r.ID, example))
		}
		if reqs[r.ID] {
			problems = append(problems, fmt.Sprintf("Requirement %s is in the code twice", r.ID))
		}
		reqs[r.ID] = true
		if r.Timeout < 0 || r.Timeout > MaxTimeout {
			problems = append(problems, fmt.Sprintf("Requirement %s has timeout %s, the limit is %s", r.ID, r.Timeout, MaxTimeout))
		}
	}
	return problems
}

func declared(m Manifest, channel string) bool {
	for _, c := range m.Channels {
		if c == channel {
			return true
		}
	}
	return false
}
