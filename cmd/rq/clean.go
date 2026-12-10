package main

import (
	"context"
	"flag"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack"
)

const cleanUsage = "usage: rq clean [<quest>|--all] [--yes]"

var cleanCommand = command{
	name:      "clean",
	summary:   "remove a Quest's containers, volumes and lab keys (--all, --yes)",
	needsRepo: true,
	needsLock: true,
	flags: func(fs *flag.FlagSet, a *Args) {
		fs.BoolVar(&a.All, "all", false, "")
		yesFlag(fs, a)
	},
	run: runClean,
}

func runClean(ctx context.Context, env Env, args Args) (Report, error) {
	quests, err := questsToClean(env, args)
	if err != nil {
		return Report{}, err
	}
	if len(quests) == 0 {
		return Report{Text: "Nothing to remove.", Fields: cleanFields([]string{}, 0)}, nil
	}
	eng, err := readyEngine(ctx, env)
	if err != nil {
		return Report{}, err
	}
	if !args.Yes {
		var names []string
		for _, q := range quests {
			names = append(names, q.quest.Folder)
		}
		if err := confirmClean(ctx, env, strings.Join(names, ", ")); err != nil {
			return Report{}, err
		}
	}
	sizes, err := eng.DiskUsage(ctx)
	if err != nil {
		return Report{}, err
	}
	removed := []string{}
	var freed int64
	for _, q := range quests {
		p := q.profiles()
		if q.hasApp {
			p = q.profiles("app", "test")
		}
		names, size, err := stack.NewStack(eng, env.Repo, q.quest).Clean(ctx, p, sizes)
		if err != nil {
			return Report{}, err
		}
		removed = append(removed, names...)
		freed += size
	}
	return Report{Text: "Freed about " + dockerSize(freed) + ".", Fields: cleanFields(removed, freed)}, nil
}

func cleanFields(removed []string, freed int64) map[string]any {
	return map[string]any{"removed": removed, "freed_bytes": freed}
}

func questsToClean(env Env, args Args) ([]questStack, error) {
	named := len(args.Pos) == 1 || env.Quest != ""
	if len(args.Pos) > 1 || (len(args.Pos) == 1 && env.Quest != "") || (args.All && named) {
		return nil, playerError(cleanUsage)
	}
	if len(args.Pos) == 1 {
		env.Quest = args.Pos[0]
	}
	if !args.All {
		q, err := loadQuestStack(env, args)
		if err == nil && isTestProject(q.project.Name) {
			err = playerError("rq clean leaves %s alone: rq-test- projects belong to rq's own tests", q.project.Name)
		}
		return []questStack{q}, err
	}
	state, err := env.Repo.State()
	if err != nil {
		return nil, err
	}
	var quests []questStack
	started := env.Repo.Started()
	for _, id := range slices.Sorted(maps.Keys(state.Quests)) {
		folder := practice.FolderName(id)
		project := composeProject(folder)
		if isTestProject(project) {
			continue
		}
		if !slices.Contains(started, folder) {
			fmt.Fprintf(env.Stderr, "Skipped %s: its folder is gone. If it left containers, run: docker compose -p %s down -v --remove-orphans\n", folder, project)
			continue
		}
		env.Quest = id
		q, err := loadQuestStack(env, args)
		if err != nil {
			return nil, err
		}
		quests = append(quests, q)
	}
	return quests, nil
}

func isTestProject(name string) bool { return strings.HasPrefix(name, "rq-test-") }

func confirmClean(ctx context.Context, env Env, quests string) error {
	if !env.StdinTTY {
		return playerError("rq clean deletes data and cannot ask here. Run it again with --yes.")
	}
	answer, err := ask(ctx, env, "Remove containers and data of "+quests+"? [y/N] ")
	if err != nil {
		return err
	}
	if answer != "y" {
		return playerError("nothing was removed")
	}
	return nil
}
