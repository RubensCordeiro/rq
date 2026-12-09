package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/RubensCordeiro/rq/internal/kits"
)

type repoState struct {
	ActiveQuest string `json:"active_quest"`
}

func readRepoState(repo string) (repoState, error) {
	data, err := os.ReadFile(filepath.Join(repo, ".rq", "state.json"))
	if errors.Is(err, os.ErrNotExist) {
		return repoState{}, nil
	}
	if err != nil {
		return repoState{}, &ExitError{Code: exitFault, Msg: fmt.Sprintf("cannot read .rq/state.json: %v", err), Err: err}
	}
	var st repoState
	if err := json.Unmarshal(data, &st); err != nil {
		return repoState{}, &ExitError{Code: exitFault, Msg: fmt.Sprintf("cannot read .rq/state.json: %v", err), Err: err}
	}
	return st, nil
}

func resolveQuestFolder(env Env) (string, error) {
	quests := filepath.Join(env.RepoDir, "quests")
	started := startedQuests(quests)
	pick := func(name string) (string, error) {
		folder := kits.FolderName(name)
		if !slices.Contains(started, folder) {
			return "", playerError("quest %q is not started. %s", name, startedList(started))
		}
		return folder, nil
	}
	if env.Quest != "" {
		return pick(env.Quest)
	}
	if rel, err := filepath.Rel(quests, env.Cwd); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
		return pick(strings.SplitN(filepath.ToSlash(rel), "/", 2)[0])
	}
	st, err := readRepoState(env.RepoDir)
	if err != nil {
		return "", err
	}
	if st.ActiveQuest != "" {
		return pick(st.ActiveQuest)
	}
	return "", playerError("no Quest chosen, use --quest <id>. %s", startedList(started))
}

func startedQuests(quests string) []string {
	entries, _ := os.ReadDir(quests)
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out
}

func startedList(started []string) string {
	if len(started) == 0 {
		return "No Quest is started, run rq quest start <quest>."
	}
	return "Started Quests:\n  " + strings.Join(started, "\n  ")
}
