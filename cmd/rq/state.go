package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/RubensCordeiro/rq/internal/kits"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

type repoState struct {
	ActiveQuest string `json:"active_quest"`
}

func readStateFile(repo string) (map[string]json.RawMessage, error) {
	data, err := os.ReadFile(filepath.Join(repo, ".rq", "state.json"))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]json.RawMessage{}, nil
	}
	if err == nil {
		raw := map[string]json.RawMessage{}
		if err = json.Unmarshal(data, &raw); err == nil {
			return raw, nil
		}
	}
	return nil, &ExitError{Code: exitFault, Msg: fmt.Sprintf("cannot read .rq/state.json: %v", err), Err: err}
}

func readRepoState(repo string) (repoState, error) {
	raw, err := readStateFile(repo)
	if err != nil {
		return repoState{}, err
	}
	var st repoState
	if v, ok := raw["active_quest"]; ok {
		if err := json.Unmarshal(v, &st.ActiveQuest); err != nil {
			return repoState{}, &ExitError{Code: exitFault, Msg: fmt.Sprintf("cannot read .rq/state.json: %v", err), Err: err}
		}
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

type questEntry map[string]json.RawMessage

func (e questEntry) get(key string, into any) error {
	if v, ok := e[key]; ok {
		return json.Unmarshal(v, into)
	}
	return nil
}

func (e questEntry) set(key string, v any) error {
	b, err := json.Marshal(v)
	e[key] = b
	return err
}

type lastRun struct {
	Nonce  string `json:"nonce"`
	Status string `json:"status"`
	At     string `json:"at"`
}

func recordRun(repo string, ri runInfo, outcomes []stageOutcome, status results.Status) error {
	state, err := readStateFile(repo)
	if err != nil {
		return err
	}
	quests := map[string]questEntry{}
	if v, ok := state["quests"]; ok {
		if err := json.Unmarshal(v, &quests); err != nil {
			return fault(fmt.Errorf("cannot read .rq/state.json: %w", err))
		}
	}
	entry := quests[ri.man.ID]
	if entry == nil {
		entry = questEntry{}
	}
	var version string
	var old []string
	if err := errors.Join(entry.get("challenge_version", &version), entry.get("stages_passed", &old)); err != nil {
		return fault(fmt.Errorf("cannot read .rq/state.json: %w", err))
	}
	passed := map[string]bool{}
	if version == ri.man.ChallengeVersion {
		for _, id := range old {
			passed[id] = true
		}
	}
	for _, o := range outcomes {
		passed[o.id] = o.passed()
	}
	list := []string{}
	for _, id := range ri.gate {
		if passed[id] {
			list = append(list, id)
		}
	}
	err = errors.Join(
		entry.set("challenge_version", ri.man.ChallengeVersion),
		entry.set("stages_passed", list),
		entry.set("last_run", lastRun{Nonce: ri.nonce, Status: string(status), At: ri.started.UTC().Format(time.RFC3339)}),
	)
	quests[ri.man.ID] = entry
	if err != nil {
		return fault(err)
	}
	qb, err := json.Marshal(quests)
	if err != nil {
		return fault(err)
	}
	state["quests"] = qb
	out, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fault(err)
	}
	file := filepath.Join(repo, ".rq", "state.json")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return fault(err)
	}
	if err := os.WriteFile(file, append(out, '\n'), 0o644); err != nil {
		return &ExitError{Code: exitFault, Msg: fmt.Sprintf("cannot write .rq/state.json: %v", err), Err: err}
	}
	return nil
}
