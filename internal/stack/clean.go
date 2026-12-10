package stack

import (
	"context"
	"fmt"
	"os"
	"slices"
)

func (s Stack) Clean(ctx context.Context, p Project, sizes map[string]int64) (removed []string, freed int64, err error) {
	machines, err := s.quest.Machines()
	if err != nil {
		return nil, 0, err
	}
	projects := []Project{p}
	sbx := p
	sbx.Name += "-sbx"
	otherQuest := slices.Contains(s.repo.Started(), s.quest.Folder+"-sbx")
	if _, exists := sizes[sbx.Name]; exists && !otherQuest {
		projects = append(projects, sbx)
	}
	for _, p := range projects {
		if err := s.engine.Down(ctx, p, true); err != nil {
			return removed, freed, err
		}
		removed = append(removed, p.Name)
		freed += sizes[p.Name]
	}
	if len(machines) > 0 {
		if err := os.RemoveAll(s.keysDir()); err != nil {
			return removed, freed, fmt.Errorf("cannot delete the lab keys: %w", err)
		}
	}
	return removed, freed, nil
}
