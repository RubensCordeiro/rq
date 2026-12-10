package probe_test

import (
	"slices"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/rqkit/internal/probe"
)

// Other tests share the CPU, so one noisy set of runs must not fail the build.
func TestProbeStaysWithin20PercentOfItselfIn5Runs(t *testing.T) {
	var runs []time.Duration
	for range 5 {
		runs = nil
		for range 5 {
			runs = append(runs, probe.Run())
		}
		slices.Sort(runs)
		if median := runs[2]; runs[0] >= median*8/10 && runs[4] <= median*12/10 {
			return
		}
	}
	t.Fatalf("five sets of runs all spread more than 20%% around their median, the last: %v", runs)
}
