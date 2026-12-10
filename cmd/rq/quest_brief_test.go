package main

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const briefChallengeYML = `id: fixture/hello-counter
challenge_version: 1.0.0
brief_template: parts
stages:
  - id: S1
  - id: S2
  - id: S3
`

func briefSite(t *testing.T, briefs ...string) *questSite {
	t.Helper()
	s := newQuestSite(t)
	files := map[string]string{
		"quest.yml":               "id: fixture/hello-counter\n",
		"versions.yml":            "images: {}\n",
		"challenge/SPEC.md":       "spec\n",
		"challenge/challenge.yml": briefChallengeYML,
	}
	for _, stage := range briefs {
		files["challenge/briefs/"+stage+".md"] = "## What\n"
	}
	archive, kit := buildKit(t, files)
	s.archive = archive
	s.cat.Entries[0].Kits["python-fastapi"] = kit
	return s
}

func TestQuestStartWritesTheBriefsAsThePlayersFiles(t *testing.T) {
	h, repo := questHarness(t, briefSite(t, "S1", "S2", "S3"))
	if code := h.run("quest", "start", "fixture/hello-counter", "--json"); code != 0 {
		t.Fatalf("exit %d\n%s", code, h.stderr.String())
	}
	want := []any{
		"quests/fixture-hello-counter/challenge/briefs/S1.md",
		"quests/fixture-hello-counter/challenge/briefs/S2.md",
		"quests/fixture-hello-counter/challenge/briefs/S3.md",
	}
	if got := h.json()["briefs"]; !reflect.DeepEqual(got, want) {
		t.Errorf("briefs = %v, want %v", got, want)
	}
	for _, p := range want {
		if got := read(t, filepath.Join(repo, p.(string))); got != "## What\n" {
			t.Errorf("%s = %q", p, got)
		}
	}
	if man := read(t, filepath.Join(repo, ".rq", "manifest.json")); strings.Contains(man, "briefs") {
		t.Errorf("manifest.json lists a Brief:\n%s", man)
	}
}

func TestQuestStartWarnsOnceForAStageWithNoBriefTemplate(t *testing.T) {
	h, _ := questHarness(t, briefSite(t, "S1", "S2"))
	if code := h.run("quest", "start", "fixture/hello-counter"); code != 0 {
		t.Fatalf("exit %d\n%s", code, h.stderr.String())
	}
	out := h.stdout.String() + h.stderr.String()
	if n := strings.Count(out, "No Brief template for S3 in this kit.\n"); n != 1 {
		t.Errorf("warning printed %d times:\n%s", n, out)
	}
	if n := strings.Count(out, "No Brief template"); n != 1 {
		t.Errorf("%d warnings, want 1:\n%s", n, out)
	}
}

func TestQuestStartLastLineSaysToWriteTheFirstBrief(t *testing.T) {
	h, _ := questHarness(t, briefSite(t, "S1", "S2", "S3"))
	if code := h.run("quest", "start", "fixture/hello-counter"); code != 0 {
		t.Fatalf("exit %d\n%s", code, h.stderr.String())
	}
	lines := strings.Split(strings.TrimRight(h.stdout.String(), "\n"), "\n")
	want := "Read challenge/SPEC.md, write challenge/briefs/S1.md, then run rq test 1."
	if got := lines[len(lines)-1]; got != want {
		t.Errorf("last line = %q, want %q", got, want)
	}
}
