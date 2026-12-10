package core

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/RubensCordeiro/rq/rqkit/internal/probe"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

type calibration struct {
	MachineSpeedFactor float64 `json:"machine_speed_factor"`
	ProbeMs            float64 `json:"probe_ms"`
	ReferenceMs        float64 `json:"reference_ms"`
}

func calibrate(env runEnv) int {
	ms := float64(probe.Run()) / float64(time.Millisecond)
	b, err := results.Marshal(calibration{MachineSpeedFactor: ms / probe.ReferenceMs, ProbeMs: ms, ReferenceMs: probe.ReferenceMs})
	if err == nil && env.out == "" {
		err = fmt.Errorf("RQ_OUT is not set")
	}
	if err == nil {
		err = os.MkdirAll(env.out, 0o755)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(env.out, "calibration.json"), b, 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "calibrate:", err)
		return 2
	}
	return 0
}
