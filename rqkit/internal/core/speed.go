package core

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/RubensCordeiro/rq/rqkit/results"
)

const (
	minSpeedFactor = 0.8
	maxSpeedFactor = 3.0
)

func speedFactor(env map[string]string) (float64, error) {
	v := env["RQ_SPEED_FACTOR"]
	if v == "" {
		return 1, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || !(f > 0) || math.IsInf(f, 1) {
		return 1, fmt.Errorf("RQ_SPEED_FACTOR is %q, it must be a number above 0", v)
	}
	return f, nil
}

func scaled(d time.Duration, factor float64) time.Duration {
	return time.Duration(float64(d) * min(max(factor, minSpeedFactor), maxSpeedFactor))
}

func (t *T) Limit(d time.Duration) time.Duration { return scaled(d, t.speed) }

func tooSlow(cfg Config, r Requirement) results.PartRequirement {
	status, msg, params := results.Error, cfg.Builtins.MachineTooSlow, P{"req": r.ID}
	if r.Soft {
		status, msg, params = results.NotRun, cfg.Builtins.NotRunMachine, nil
	}
	pr := results.PartRequirement{Requirement: results.Requirement{ID: r.ID, Status: status}, Title: r.Title}
	apply(&pr, cfg, msg, params)
	return pr
}
