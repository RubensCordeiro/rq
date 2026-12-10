package practice

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/RubensCordeiro/rq/internal/fsx"
)

const (
	OwnerManaged = "managed"
	OwnerYours   = "yours"
)

type ManifestFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Owner  string `json:"owner"`
}

type manifest struct {
	Schema int            `json:"schema"`
	Files  []ManifestFile `json:"files"`
}

func (r Repo) manifestPath() string { return filepath.Join(r.Dir, ".rq", "manifest.json") }

func (r Repo) AddManaged(add []ManifestFile) (undo func(), err error) {
	file := r.manifestPath()
	old, readErr := os.ReadFile(file)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return nil, fmt.Errorf("cannot read .rq/manifest.json: %v", readErr)
	}
	m := manifest{Schema: 1}
	if readErr == nil {
		if err := json.Unmarshal(old, &m); err != nil {
			return nil, fmt.Errorf(".rq/manifest.json is not valid JSON: %v", err)
		}
	}
	replaced := map[string]bool{}
	for _, f := range add {
		replaced[f.Path] = true
	}
	files := make([]ManifestFile, 0, len(m.Files)+len(add))
	for _, f := range m.Files {
		if !replaced[f.Path] {
			files = append(files, f)
		}
	}
	files = append(files, add...)
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	m.Files = files
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return nil, fmt.Errorf("cannot write .rq/manifest.json: %v", err)
	}
	if err := fsx.WriteAtomic(file, append(out, '\n'), 0o644); err != nil {
		return nil, fmt.Errorf("cannot write .rq/manifest.json: %v", err)
	}
	return func() {
		if readErr == nil {
			_ = fsx.WriteAtomic(file, old, 0o644)
		} else {
			_ = os.Remove(file)
		}
	}, nil
}
