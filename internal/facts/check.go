package facts

import (
	"fmt"
	"slices"

	"github.com/RubensCordeiro/rq/rqkit/manifest"
)

// Check refuses what rq cannot collect for the given Stages, so a run fails before it starts.
func Check(m manifest.Manifest, stages []string, probes Registry) error {
	for _, s := range m.Stages {
		if !slices.Contains(stages, s.ID) {
			continue
		}
		for _, id := range s.Facts {
			if id != containerLogs {
				return fmt.Errorf("Stage %s lists the facts collector %q, which this rq does not know", s.ID, id)
			}
			if p := s.FactsParams.ContainerLogs; len(p.Services) == 0 || p.Tail <= 0 {
				return fmt.Errorf("Stage %s lists the facts collector %q without services and a tail in facts_params.%s", s.ID, id, id)
			}
		}
		for _, entry := range s.Probes {
			if id := recipeOf(entry).id; probes[id] == nil {
				return fmt.Errorf("Stage %s lists the probe %q, which this rq does not know", s.ID, id)
			}
		}
	}
	return nil
}
