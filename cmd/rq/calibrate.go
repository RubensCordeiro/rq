package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

type description struct {
	Stages     []describedStage `json:"stages"`
	AntiCheat  []describedStage `json:"anti_cheat"`
	Extensions []describedStage `json:"extensions"`
}

type describedStage struct {
	ID           string `json:"id"`
	Requirements []struct {
		ID     string `json:"id"`
		Timing bool   `json:"timing"`
	} `json:"requirements"`
}

func (d description) hasTiming(ids []string) bool {
	for _, s := range slices.Concat(d.Stages, d.AntiCheat, d.Extensions) {
		if !slices.Contains(ids, s.ID) {
			continue
		}
		for _, r := range s.Requirements {
			if r.Timing {
				return true
			}
		}
	}
	return false
}

func (d description) gateStages() []results.Stage {
	var out []results.Stage
	for _, s := range d.Stages {
		stage := results.Stage{ID: s.ID}
		for _, r := range s.Requirements {
			stage.Requirements = append(stage.Requirements, results.Requirement{ID: r.ID})
		}
		out = append(out, stage)
	}
	return out
}

func describeTester(ctx context.Context, eng stack.Engine, q questStack) (description, error) {
	ctx, cancel := context.WithTimeout(ctx, hardStopGrace)
	defer cancel()
	var d description
	var stdout bytes.Buffer
	exit, err := eng.Run(ctx, q.profiles("test"), stack.RunOpts{Service: "test", Args: []string{"describe"}, Stdout: &stdout})
	if err != nil {
		return d, err
	}
	if exit != 0 {
		return d, fmt.Errorf("describe exited %d", exit)
	}
	err = json.Unmarshal(stdout.Bytes(), &d)
	return d, err
}

func speedValue(factor float64) string {
	s := strconv.FormatFloat(factor, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

func calibrate(ctx context.Context, env Env, eng stack.Engine, q questStack, ri runInfo) (float64, error) {
	var stderr bytes.Buffer
	failed := func(format string, args ...any) (float64, error) {
		return 0, &ExitError{Code: exitFault, Msg: "error: cannot measure the speed of this machine: " + fmt.Sprintf(format, args...) + logTail(stderr.String())}
	}
	hardStop := ri.man.StageBudget() + hardStopGrace
	exit, overTime, err := runTester(ctx, env, eng, q.profiles("test"), stack.RunOpts{
		Service: "test",
		Args:    []string{"calibrate"},
		Name:    testerPrefix + ri.nonce,
		Env:     map[string]string{"RQ_OUT": "/out"},
		Mounts:  []string{ri.dir + ":/out"},
		User:    strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid()),
		Stderr:  &stderr,
	}, hardStop)
	switch {
	case err != nil:
		return 0, err
	case overTime:
		return failed("the Tester was killed after %s", hardStop)
	case exit != 0:
		return failed("calibrate exited %d", exit)
	}
	b, err := os.ReadFile(filepath.Join(ri.dir, "calibration.json"))
	if errors.Is(err, os.ErrNotExist) {
		return failed("no calibration.json was written")
	}
	var c struct {
		MachineSpeedFactor float64 `json:"machine_speed_factor"`
	}
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	if err == nil && c.MachineSpeedFactor <= 0 {
		err = errors.New("no machine_speed_factor above 0")
	}
	if err != nil {
		return failed("calibration.json cannot be read: %v", err)
	}
	return c.MachineSpeedFactor, nil
}
