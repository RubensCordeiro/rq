package practice

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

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

const ManifestPath = ".rq/manifest.json"

var ErrNoManifest = errors.New(ManifestPath + " is missing")

func (r Repo) ModifiedGateFiles(q Quest) ([]string, error) {
	data, err := os.ReadFile(r.manifestPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNoManifest
	}
	if err != nil {
		return nil, fmt.Errorf("cannot read .rq/manifest.json: %v", err)
	}
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf(".rq/manifest.json is not valid JSON: %v", err)
	}
	var modified []string
	for _, f := range m.Files {
		rel, ok := strings.CutPrefix(f.Path, "quests/"+q.Folder+"/")
		if !ok || f.Owner != OwnerManaged || !isGateFile(rel) {
			continue
		}
		content, err := os.ReadFile(filepath.Join(q.Dir, filepath.FromSlash(rel)))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("cannot read %s: %v", f.Path, err)
		}
		if sum := sha256.Sum256(content); err != nil || hex.EncodeToString(sum[:]) != f.SHA256 {
			modified = append(modified, rel)
		}
	}
	return modified, nil
}

func isGateFile(rel string) bool {
	switch rel {
	case "compose.yml", "versions.yml", "quest.yml", "challenge/challenge.yml":
		return true
	}
	overlay, _ := path.Match("compose.*.yml", rel)
	return overlay || strings.HasPrefix(rel, "sandbox/")
}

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
