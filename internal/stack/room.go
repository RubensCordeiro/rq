package stack

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

const (
	projectPrefix     = "rq-"
	testProjectPrefix = "rq-test-"
)

func (s Stack) Up(ctx context.Context, p Project, o UpOpts) error {
	if err := s.MakeRoom(ctx, p.Name); err != nil {
		return err
	}
	return s.engine.Up(ctx, p, o)
}

func (s Stack) MakeRoom(ctx context.Context, own string) error {
	projects, err := s.engine.Projects(ctx)
	if err != nil {
		return err
	}
	for _, p := range projects {
		folder, ok := questProject(p)
		if !ok || p.Name == own || p.Name == own+"-sbx" {
			continue
		}
		if err := s.removeOther(ctx, p.Name, folder); err != nil {
			return fmt.Errorf("cannot remove %s to make room: %w", p.Name, err)
		}
		s.Removed(p.Name)
	}
	return nil
}

// The name alone is not proof that rq started a project: its compose file must also be a Quest's.
func questProject(p ProjectInfo) (folder string, ok bool) {
	folder, ok = strings.CutPrefix(p.Name, projectPrefix)
	if !ok || strings.HasPrefix(p.Name, testProjectPrefix) {
		return "", false
	}
	suffix := string(filepath.Separator) + filepath.Join("quests", folder, "compose.yml")
	return folder, slices.ContainsFunc(p.Files, func(f string) bool { return strings.HasSuffix(f, suffix) })
}

func (s Stack) removeOther(ctx context.Context, name, folder string) error {
	if !s.repo.IsStarted(folder) {
		return s.engine.RemoveProject(ctx, name)
	}
	quest := s.repo.QuestFolder(folder)
	services, err := quest.Services()
	if err != nil {
		return err
	}
	return s.engine.Down(ctx, Project{Name: name, Files: []string{quest.ComposeFile()}, Profiles: append(services, "app", "test")}, false)
}
