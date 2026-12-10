package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"

	"github.com/RubensCordeiro/rq/rqkit/results"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: demo <folder with one part folder per Stage group>")
		os.Exit(2)
	}
	root := os.Args[1]
	dirs, err := filepath.Glob(filepath.Join(root, "*", "part.json"))
	if err != nil || len(dirs) == 0 {
		fmt.Fprintln(os.Stderr, "no part files found under", root)
		os.Exit(1)
	}
	num := func(p string) int {
		n, _ := strconv.Atoi(filepath.Base(filepath.Dir(p)))
		return n
	}
	sort.Slice(dirs, func(i, j int) bool {
		if a, b := num(dirs[i]), num(dirs[j]); a != b {
			return a < b
		}
		return dirs[i] < dirs[j]
	})
	var parts []results.Part
	var gate []string
	for _, d := range dirs {
		p, err := results.ReadPart(filepath.Dir(d))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		for _, s := range p.Stages {
			gate = append(gate, s.ID)
		}
		parts = append(parts, p)
	}
	f, err := results.Build(parts, results.Extra{
		PlayLanguage: "python-fastapi",
		ConfigHash:   "0000000000000000000000000000000000000000000000000000000000000000",
		RepoTreeHash: "1111111111111111111111111111111111111111111111111111111111111111",
		StartedAt:    "2026-12-09T10:00:00Z",
		Gate:         gate,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	b, err := results.Marshal(f)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Fprintln(os.Stderr, "status:", f.Status)
	if _, err := os.Stdout.Write(b); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
