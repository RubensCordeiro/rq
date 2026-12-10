package practice

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/RubensCordeiro/rq/internal/fsx"
)

type State struct {
	ActiveQuest string
	Quests      map[string]*QuestState
	extra       map[string]json.RawMessage
}

type QuestState struct {
	KitSHA256        string
	ChallengeVersion string
	Stages           map[string]string
	LastRun          *LastRun
	BriefsWritten    map[string]string
	extra            map[string]json.RawMessage
}

type LastRun struct {
	Nonce  string `json:"nonce"`
	Status string `json:"status"`
	At     string `json:"at"`
}

func (s *State) Quest(id string) *QuestState {
	if s.Quests == nil {
		s.Quests = map[string]*QuestState{}
	}
	q := s.Quests[id]
	if q == nil {
		q = &QuestState{}
		s.Quests[id] = q
	}
	return q
}

func (q *QuestState) Installed(kitSHA256, challengeVersion string) {
	if q.ChallengeVersion != challengeVersion {
		q.Stages = nil
	}
	q.KitSHA256 = kitSHA256
	q.ChallengeVersion = challengeVersion
}

func (q QuestState) StagesFor(challengeVersion string) map[string]string {
	if q.ChallengeVersion != challengeVersion {
		return nil
	}
	return q.Stages
}

func (q *QuestState) RecordRun(challengeVersion string, ran map[string]string, last LastRun) {
	all := map[string]string{}
	maps.Copy(all, q.StagesFor(challengeVersion))
	maps.Copy(all, ran)
	q.ChallengeVersion = challengeVersion
	q.Stages = all
	q.LastRun = &last
}

func (r Repo) statePath() string { return filepath.Join(r.Dir, ".rq", "state.json") }

func (r Repo) State() (State, error) {
	var s State
	data, err := os.ReadFile(r.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &s)
	}
	if err != nil {
		return State{}, fmt.Errorf("cannot read .rq/state.json: %w", err)
	}
	return s, nil
}

func (r Repo) UpdateState(change func(*State)) error {
	s, err := r.State()
	if err != nil {
		return err
	}
	change(&s)
	out, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.statePath()), 0o755); err != nil {
		return fmt.Errorf("cannot write .rq/state.json: %w", err)
	}
	if err := fsx.WriteAtomic(r.statePath(), append(out, '\n'), 0o644); err != nil {
		return fmt.Errorf("cannot write .rq/state.json: %w", err)
	}
	return nil
}

func (s *State) UnmarshalJSON(data []byte) error {
	extra, err := splitKnown(data, map[string]any{
		"active_quest": &s.ActiveQuest,
		"quests":       &s.Quests,
	})
	s.extra = extra
	return err
}

func (s State) MarshalJSON() ([]byte, error) {
	return joinKnown(s.extra, []field{
		{"active_quest", s.ActiveQuest, s.ActiveQuest != ""},
		{"quests", s.Quests, len(s.Quests) > 0},
	})
}

func (q *QuestState) UnmarshalJSON(data []byte) error {
	extra, err := splitKnown(data, map[string]any{
		"kit_sha256":        &q.KitSHA256,
		"challenge_version": &q.ChallengeVersion,
		"stages":            &q.Stages,
		"last_run":          &q.LastRun,
		"briefs_written":    &q.BriefsWritten,
	})
	q.extra = extra
	return err
}

func (q QuestState) MarshalJSON() ([]byte, error) {
	return joinKnown(q.extra, []field{
		{"kit_sha256", q.KitSHA256, q.KitSHA256 != ""},
		{"challenge_version", q.ChallengeVersion, q.ChallengeVersion != ""},
		{"stages", q.Stages, q.Stages != nil},
		{"last_run", q.LastRun, q.LastRun != nil},
		{"briefs_written", q.BriefsWritten, len(q.BriefsWritten) > 0},
	})
}

type field struct {
	key   string
	value any
	set   bool
}

// Unknown keys are kept so an older rq does not drop what a newer rq wrote.
func splitKnown(data []byte, known map[string]any) (map[string]json.RawMessage, error) {
	raw := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	for _, key := range slices.Sorted(maps.Keys(known)) {
		if v, ok := raw[key]; ok {
			if err := json.Unmarshal(v, known[key]); err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
			delete(raw, key)
		}
	}
	return raw, nil
}

func joinKnown(extra map[string]json.RawMessage, fields []field) ([]byte, error) {
	out := maps.Clone(extra)
	if out == nil {
		out = map[string]json.RawMessage{}
	}
	for _, f := range fields {
		if !f.set {
			continue
		}
		b, err := json.Marshal(f.value)
		if err != nil {
			return nil, err
		}
		out[f.key] = b
	}
	return json.Marshal(out)
}
