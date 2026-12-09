package main

import (
	"os"
	"path/filepath"
)

func findRepo(cwd, flagValue string) (string, error) {
	if flagValue != "" {
		abs, err := filepath.Abs(flagValue)
		if err != nil {
			return "", playerError("bad --repo: %v", err)
		}
		return abs, nil
	}
	dir := cwd
	for {
		if info, err := os.Stat(filepath.Join(dir, "rq.yml")); err == nil && !info.IsDir() {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", playerError("not in a Practice repo, run rq init")
		}
		dir = parent
	}
}
