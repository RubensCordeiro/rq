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

var requirementID = regexp.MustCompile(`^S[0-9]+\.R[0-9]+$`)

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
	var problems []string
	inManifest := map[string]bool{}
	for _, s := range m.Stages {
		inManifest[s.ID] = true
	}
	inCode := map[string]bool{}
	reqs := map[string]bool{}
	for _, s := range cfg.Stages {
		if inCode[s.ID] {
			problems = append(problems, fmt.Sprintf("Stage %s is in the code twice", s.ID))
		}
		inCode[s.ID] = true
		if !inManifest[s.ID] {
			problems = append(problems, fmt.Sprintf("Stage %s is in the code but not in the manifest", s.ID))
		}
		for _, r := range s.Requirements {
			if !requirementID.MatchString(r.ID) {
				problems = append(problems, fmt.Sprintf("Requirement id %q must look like S1.R1", r.ID))
			}
			if reqs[r.ID] {
				problems = append(problems, fmt.Sprintf("Requirement %s is in the code twice", r.ID))
			}
			reqs[r.ID] = true
			if r.Timeout < 0 || r.Timeout > MaxTimeout {
				problems = append(problems, fmt.Sprintf("Requirement %s has timeout %s, the limit is %s", r.ID, r.Timeout, MaxTimeout))
			}
		}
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
	codes := map[string]bool{}
	for _, msg := range cfg.Messages {
		if codes[msg.Code()] {
			problems = append(problems, fmt.Sprintf("two messages use the code %q", msg.Code()))
		}
		codes[msg.Code()] = true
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
