package practice

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/RubensCordeiro/rq/internal/fsx"
)

const (
	briefsDir = "challenge/briefs/"
	maxBrief  = 64 << 10
)

func BriefStage(questPath string) (string, bool) {
	name, inBriefs := strings.CutPrefix(questPath, briefsDir)
	stage, isMarkdown := strings.CutSuffix(name, ".md")
	return stage, inBriefs && isMarkdown && !strings.Contains(stage, "/")
}

func (r Repo) KeepFirstBrief(q Quest, stage, templateSHA256 string) (missing bool, err error) {
	brief, err := r.readBrief(q, stage)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	sum := sha256.Sum256(brief)
	return hex.EncodeToString(sum[:]) == templateSHA256, r.keepFirst(q, stage, brief)
}

// The copy lands where git sees it, so a link must not be able to pull another file into it.
func (r Repo) readBrief(q Quest, stage string) ([]byte, error) {
	root, err := os.OpenRoot(r.Dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	name := filepath.Join("quests", q.Folder, briefsDir, stage+".md")
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	brief, err := io.ReadAll(io.LimitReader(file, maxBrief+1))
	if err == nil && len(brief) > maxBrief {
		err = fmt.Errorf("%s is over %d KB", name, maxBrief>>10)
	}
	return brief, err
}

func (r Repo) keepFirst(q Quest, stage string, brief []byte) error {
	first := filepath.Join(r.Dir, ".rq", "briefs", q.Folder, stage+".first.md")
	if _, err := os.Lstat(first); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(first), 0o755); err != nil {
		return err
	}
	return fsx.WriteAtomic(first, brief, 0o644)
}
