package results

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

const (
	partFile           = "part.json"
	notRunEarlierStage = "rq.not_run.earlier_stage"
)

type Extra struct {
	PlayLanguage string
	ConfigHash   string
	RepoTreeHash string
	StartedAt    string
	Gate         []string
	Integrity    string
	Describe     []Stage
	Partial      bool
	Quality      map[string]string
}

func Marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func WritePart(dir string, p Part) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return writeJSON(filepath.Join(dir, partFile), p)
}

func ReadPart(dir string) (Part, error) {
	var p Part
	err := readJSON(filepath.Join(dir, partFile), &p)
	return p, err
}

func Write(path string, f File) error {
	return writeJSON(path, f)
}

func Read(path string) (File, error) {
	var f File
	err := readJSON(path, &f)
	return f, err
}

func writeJSON(path string, v any) error {
	b, err := Marshal(v)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func Build(parts []Part, x Extra) (File, error) {
	if len(parts) == 0 {
		return File{}, errors.New("no parts to build from")
	}
	if len(x.Gate) == 0 {
		return File{}, errors.New("the Gate has no Stage ids")
	}
	first := parts[0]
	meta := first.Meta
	meta.DurationMs = 0
	f := File{
		Version:          first.Version,
		Challenge:        first.Challenge,
		ChallengeVersion: first.ChallengeVersion,
		PlayLanguage:     x.PlayLanguage,
		Integrity:        IntegrityOK,
		IntegrityChecks:  []Stage{},
		Stages:           []Stage{},
		AntiCheat:        []Stage{},
		Extensions:       []Stage{},
		Quality:          maps.Clone(x.Quality),
		Meta: Meta{
			PartMeta:     meta,
			ConfigHash:   x.ConfigHash,
			RepoTreeHash: x.RepoTreeHash,
			StartedAt:    x.StartedAt,
		},
	}
	if f.Quality == nil {
		f.Quality = map[string]string{}
	}
	seen := map[string]bool{}
	for i, p := range parts {
		switch {
		case p.Version != first.Version:
			return File{}, fmt.Errorf("part %d has version %d, part 1 has %d", i+1, p.Version, first.Version)
		case p.Challenge != first.Challenge:
			return File{}, fmt.Errorf("part %d is for challenge %q, part 1 is for %q", i+1, p.Challenge, first.Challenge)
		case p.ChallengeVersion != first.ChallengeVersion:
			return File{}, fmt.Errorf("part %d is for challenge version %q, part 1 is for %q", i+1, p.ChallengeVersion, first.ChallengeVersion)
		case p.Meta.Nonce != first.Meta.Nonce:
			return File{}, fmt.Errorf("part %d has nonce %q, part 1 has %q", i+1, p.Meta.Nonce, first.Meta.Nonce)
		}
		for _, dst := range []struct {
			in  []PartStage
			out *[]Stage
		}{
			{p.Stages, &f.Stages},
			{p.AntiCheat, &f.AntiCheat},
			{p.Extensions, &f.Extensions},
		} {
			for _, s := range dst.in {
				if seen[s.ID] {
					return File{}, fmt.Errorf("stage %q appears twice", s.ID)
				}
				seen[s.ID] = true
			}
			*dst.out = append(*dst.out, stripStages(dst.in)...)
		}
		f.IntegrityChecks = joinChecks(f.IntegrityChecks, stripStages(p.IntegrityChecks))
		f.Meta.DurationMs += p.Meta.DurationMs
		if p.Integrity != IntegrityOK {
			f.Integrity = IntegrityModified
		}
	}
	if x.Integrity == IntegrityModified {
		f.Integrity = IntegrityModified
	}
	codeOnly(f.AntiCheat)
	f.Status = topStatus(parts, f, x.Gate)
	if x.Partial && f.Status == Pass {
		f.Status = Partial
	}
	if f.Status == Fail {
		skipped, err := notRun(f.Stages, x)
		if err != nil {
			return File{}, err
		}
		f.Stages = append(f.Stages, skipped...)
	}
	return f, nil
}

func notRun(ran []Stage, x Extra) ([]Stage, error) {
	message, err := Render(Catalog{}, notRunEarlierStage, nil, "en")
	if err != nil {
		return nil, err
	}
	status := map[string]Status{}
	for _, s := range ran {
		status[s.ID] = s.Status
	}
	described := map[string]Stage{}
	for _, s := range x.Describe {
		described[s.ID] = s
	}
	var out []Stage
	failed := false
	for _, id := range x.Gate {
		got, hasPart := status[id]
		failed = failed || got == Fail
		d, ok := described[id]
		if !failed || hasPart || !ok {
			continue
		}
		reqs := make([]Requirement, 0, len(d.Requirements))
		for _, r := range d.Requirements {
			reqs = append(reqs, Requirement{ID: r.ID, Status: NotRun, Code: notRunEarlierStage, Message: message})
		}
		out = append(out, Stage{ID: id, Status: NotRun, Requirements: reqs})
	}
	return out, nil
}

func stripStages(in []PartStage) []Stage {
	out := make([]Stage, 0, len(in))
	for _, s := range in {
		reqs := make([]Requirement, 0, len(s.Requirements))
		for _, r := range s.Requirements {
			reqs = append(reqs, r.Requirement)
		}
		out = append(out, Stage{ID: s.ID, Status: s.Status, Requirements: reqs})
	}
	return out
}

var checkRank = map[Status]int{Pass: 0, NotRun: 1, Fail: 2, Error: 3}

// Every invocation of a run repeats the integrity checks, so the worst outcome of each one is kept.
func joinChecks(have, more []Stage) []Stage {
	for _, s := range more {
		i := slices.IndexFunc(have, func(h Stage) bool { return h.ID == s.ID })
		if i < 0 {
			have = append(have, s)
			continue
		}
		if checkRank[s.Status] > checkRank[have[i].Status] {
			have[i].Status = s.Status
		}
		for _, r := range s.Requirements {
			j := slices.IndexFunc(have[i].Requirements, func(h Requirement) bool { return h.ID == r.ID })
			switch {
			case j < 0:
				have[i].Requirements = append(have[i].Requirements, r)
			case checkRank[r.Status] > checkRank[have[i].Requirements[j].Status]:
				have[i].Requirements[j] = r
			}
		}
	}
	return have
}

func codeOnly(stages []Stage) {
	for _, s := range stages {
		for i := range s.Requirements {
			s.Requirements[i].Params, s.Requirements[i].Message = nil, ""
		}
	}
}

func anyStatus(lists [][]Stage, want Status) bool {
	for _, list := range lists {
		for _, s := range list {
			if s.Status == want {
				return true
			}
			for _, r := range s.Requirements {
				if r.Status == want {
					return true
				}
			}
		}
	}
	return false
}

func topStatus(parts []Part, f File, gate []string) Status {
	if f.Integrity != IntegrityOK {
		return Fail
	}
	checked := [][]Stage{f.IntegrityChecks, f.Stages, f.AntiCheat}
	var partError, partFail bool
	for _, p := range parts {
		// An Extension that fails or errors marks its whole part, so such a part is judged by its lists alone.
		if len(p.Extensions) > 0 {
			continue
		}
		partError = partError || p.Status == Error
		partFail = partFail || p.Status == Fail
	}
	if partError || anyStatus(checked, Error) {
		return Error
	}
	if partFail || anyStatus(checked, Fail) {
		return Fail
	}
	passed := map[string]bool{}
	for _, list := range [][]Stage{f.Stages, f.AntiCheat} {
		for _, s := range list {
			if s.Status == Pass {
				passed[s.ID] = true
			}
		}
	}
	for _, id := range gate {
		if !passed[id] {
			return Partial
		}
	}
	return Pass
}
