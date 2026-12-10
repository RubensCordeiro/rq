package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/RubensCordeiro/rq/internal/facts"
	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/rqkit/manifest"
	"github.com/RubensCordeiro/rq/rqkit/rqfacts"
)

const testerFactsPath = "/run/rq/facts.json"

func stageIndex(m manifest.Manifest, id string) int {
	return slices.IndexFunc(m.Stages, func(s manifest.Stage) bool { return s.ID == id })
}

func needsFacts(m manifest.Manifest, id string) bool {
	i := stageIndex(m, id)
	return i >= 0 && len(m.Stages[i].Facts)+len(m.Stages[i].Probes) > 0
}

func addFacts(ctx context.Context, env Env, eng stack.Engine, q questStack, stage string, ri runInfo, testerEnv map[string]string, o *stack.RunOpts) error {
	if !needsFacts(ri.man, stage) {
		return nil
	}
	i := stageIndex(ri.man, stage)
	path := filepath.Join(ri.dir, "facts.json")
	sum, err := facts.Write(ctx, facts.Stage{
		Manifest: ri.man.Stages[i],
		Run: rqfacts.RunInfo{
			Challenge:        ri.man.ID,
			ChallengeVersion: ri.man.ChallengeVersion,
			Stage:            stage,
			Nonce:            ri.nonce,
			Seed:             ri.seed,
			RQVersion:        env.Build.Version,
		},
		Engine:      eng,
		Project:     q.profiles("app"),
		Now:         env.Now,
		Probes:      env.Probes,
		ProbeBudget: ri.man.ProbeBudget(),
		QuestDir:    q.quest.Dir,
		Progress:    env.Progress(),
	}, path)
	if err != nil {
		return fault(fmt.Errorf("cannot collect the facts of Stage %s: %w", stage, err))
	}
	testerEnv["RQ_FACTS"] = testerFactsPath
	testerEnv["RQ_FACTS_SHA256"] = sum
	o.Mounts = append(o.Mounts, path+":"+testerFactsPath+":ro")
	return nil
}
