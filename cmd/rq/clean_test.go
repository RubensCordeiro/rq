package main

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
)

func TestCleanRunsDownWithVolumesAndRemoveOrphansForTheProject(t *testing.T) {
	h, repo, _ := labQuest(t)
	h.env.Engine = nil
	fake := stacktest.FakeDocker(t, map[string]stacktest.Reply{
		"info":            {Stdout: "27.0.1\n"},
		"compose_version": {Stdout: "2.29.0\n"},
		"system_df":       {Stdout: `{"Containers":[],"Volumes":[]}`},
	})

	if code := h.run("clean", "--yes"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	var downs [][]string
	for _, c := range fake.Calls(t) {
		if slices.Contains(c.Args, "down") {
			downs = append(downs, c.Args)
		}
	}
	want := []string{
		"compose", "-p", labProject,
		"-f", filepath.Join(repo, "quests", "fixture-lab", "compose.yml"),
		"--profile", "app", "--profile", "test",
		"--progress", "plain",
		"down", "-v", "--remove-orphans",
	}
	if len(downs) != 1 || !slices.Equal(downs[0], want) {
		t.Errorf("downs %q, want one of %q", downs, want)
	}
}

func writeFiles(t *testing.T, root string, files ...string) {
	t.Helper()
	for _, f := range files {
		full := filepath.Join(root, f)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("mine\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestCleanDeletesTheLabsKeyFolderAndKeepsThePlayersFiles(t *testing.T) {
	h, repo, _ := labQuest(t)
	if code := h.run("sandbox", "up"); code != 0 {
		t.Fatalf("up: exit %d: %s", code, h.stderr.String())
	}
	kept := []string{
		"quests/fixture-lab/challenge/starter/logsum",
		"quests/fixture-lab/challenge/briefs/S1.md",
		"quests/fixture-lab/NOTES.md",
		".rq/manifest.json",
		".rq/briefs/fixture-lab/S1.first.md",
		".rq/keys/other-quest/tester",
	}
	writeFiles(t, repo, kept...)

	if code := h.run("clean", "--yes"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if exists(filepath.Join(repo, ".rq", "keys", "fixture-lab")) {
		t.Error("the key folder is still there")
	}
	for _, f := range append(kept, ".rq/state.json", "quests/fixture-lab/compose.yml") {
		if !exists(filepath.Join(repo, f)) {
			t.Errorf("%s is gone", f)
		}
	}
}

func downProjects(f *stacktest.Fake) []string {
	var out []string
	for _, c := range f.Calls() {
		if c.Method == "Down" {
			out = append(out, c.Project.Name)
		}
	}
	return out
}

func TestCleanWithoutYesInAPipeExitsOneAndAsksForYes(t *testing.T) {
	h, _, eng := labQuest(t)
	h.env.Stdin = strings.NewReader("y\n")

	if code := h.run("clean"); code != 1 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if got := h.stderr.String(); !strings.Contains(got, "--yes") {
		t.Errorf("stderr %q", got)
	}
	if got := downProjects(eng); len(got) != 0 {
		t.Errorf("removed %q", got)
	}
}

func TestCleanAsksOnceAndRemovesOnlyOnY(t *testing.T) {
	for answer, wantExit := range map[string]int{"y\n": 0, "yes\n": 1, "n\n": 1, "\n": 1, "": 1} {
		t.Run(strconv.Quote(answer), func(t *testing.T) {
			h, _, eng := labQuest(t)
			h.env.StdinTTY = true
			h.env.Stdin = strings.NewReader(answer)

			if code := h.run("clean"); code != wantExit {
				t.Fatalf("exit %d, want %d: %s%s", code, wantExit, h.stdout.String(), h.stderr.String())
			}

			if asked := h.stderr.String(); strings.Count(asked, "Remove containers and data of fixture-lab? [y/N] ") != 1 {
				t.Errorf("stderr %q", asked)
			}
			if removed := len(downProjects(eng)) > 0; removed != (wantExit == 0) {
				t.Errorf("removed %q", downProjects(eng))
			}
		})
	}
}

func TestCleanPrintsTheDiskFreedFromTheSizesReadBeforeRemoving(t *testing.T) {
	h, _, eng := labQuest(t)
	eng.Usage = map[string]int64{labProject: 120_400_000, "someone-else": 5_000_000_000}

	if code := h.run("clean", "--yes"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if got := h.stdout.String(); got != "Freed about 120 MB.\n" {
		t.Errorf("stdout %q", got)
	}
	var order []string
	for _, c := range eng.Calls() {
		if c.Method == "DiskUsage" || c.Method == "Down" {
			order = append(order, c.Method)
		}
	}
	if !slices.Equal(order, []string{"DiskUsage", "Down"}) {
		t.Errorf("calls %q", order)
	}
}

func TestCleanAlsoRemovesTheSbxProjectWhenItExists(t *testing.T) {
	h, _, eng := labQuest(t)
	eng.Usage = map[string]int64{labProject: 20_000_000, labProject + "-sbx": 100_000_000, labProject + "-other": 7_000_000}

	if code := h.run("clean", "--yes"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if got, want := downProjects(eng), []string{labProject, labProject + "-sbx"}; !slices.Equal(got, want) {
		t.Errorf("removed %q, want %q", got, want)
	}
	for _, c := range eng.Calls() {
		if c.Method == "Down" && !c.Volumes {
			t.Errorf("%s keeps its volumes", c.Project.Name)
		}
	}
	if got := h.stdout.String(); got != "Freed about 120 MB.\n" {
		t.Errorf("stdout %q", got)
	}
}

func TestCleanLeavesAnotherQuestWhoseNameEndsInSbx(t *testing.T) {
	h, repo, eng := labQuest(t)
	writeFiles(t, repo, "quests/fixture-lab-sbx/compose.yml")
	eng.Usage = map[string]int64{labProject: 1, labProject + "-sbx": 1}

	if code := h.run("clean", "fixture-lab", "--yes"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if got := downProjects(eng); !slices.Equal(got, []string{labProject}) {
		t.Errorf("removed %q", got)
	}
}

func TestCleanOfAnUnknownQuestExitsOneAndListsTheStartedQuests(t *testing.T) {
	h, repo, eng := labQuest(t)
	writeFiles(t, repo, "quests/other-quest/quest.yml")

	if code := h.run("clean", "no/such", "--yes"); code != 1 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	got := h.stderr.String()
	if !strings.Contains(got, `"no/such" is not started`) || !strings.Contains(got, "fixture-lab") || !strings.Contains(got, "other-quest") {
		t.Errorf("stderr %q", got)
	}
	if got := downProjects(eng); len(got) != 0 {
		t.Errorf("removed %q", got)
	}
}

const stateWithTwoQuests = `{"active_quest": "fixture/lab", "quests": {"fixture/lab": {}, "fixture/hello-counter": {}}}`

func twoQuestsInState(t *testing.T) (*harness, string, *stacktest.Fake) {
	t.Helper()
	h, repo, eng := labQuest(t)
	for path, body := range map[string]string{
		".rq/state.json": stateWithTwoQuests,
		"quests/fixture-hello-counter/compose.yml": "services: {}\n",
		"quests/fixture-hello-counter/quest.yml":   noServices,
		"quests/not-in-state/compose.yml":          "services: {}\n",
		"quests/not-in-state/quest.yml":            noServices,
	} {
		full := filepath.Join(repo, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return h, repo, eng
}

func TestCleanAllRemovesEveryQuestInTheStateAndSkipsEveryOtherProject(t *testing.T) {
	h, _, eng := twoQuestsInState(t)
	eng.Usage = map[string]int64{
		labProject:         20_000_000,
		projectName:        100_000_000,
		"rq-not-in-state":  1_000_000_000,
		"rq-test-9a127b9e": 1_000_000_000,
		"tibia-rubens":     1_000_000_000,
	}

	if code := h.run("clean", "--all", "--yes"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if got, want := downProjects(eng), []string{projectName, labProject}; !slices.Equal(got, want) {
		t.Errorf("removed %q, want %q", got, want)
	}
	if got := h.stdout.String(); got != "Freed about 120 MB.\n" {
		t.Errorf("stdout %q", got)
	}
}

func TestCleanNeverRemovesAnRqTestProject(t *testing.T) {
	for _, args := range [][]string{{"--all"}, {"test/9a127b9e"}} {
		t.Run(args[0], func(t *testing.T) {
			h, repo, eng := labQuest(t)
			writeFiles(t, repo, "quests/test-9a127b9e/compose.yml")
			full := filepath.Join(repo, "quests", "test-9a127b9e", "quest.yml")
			if err := os.WriteFile(full, []byte(noServices), 0o644); err != nil {
				t.Fatal(err)
			}
			state := `{"quests": {"fixture/lab": {}, "test/9a127b9e": {}}}`
			if err := os.WriteFile(filepath.Join(repo, ".rq", "state.json"), []byte(state), 0o644); err != nil {
				t.Fatal(err)
			}
			eng.Usage = map[string]int64{"rq-test-9a127b9e": 1, "rq-test-9a127b9e-sbx": 1}

			h.run(append([]string{"clean", "--yes"}, args...)...)

			for _, name := range downProjects(eng) {
				if strings.HasPrefix(name, "rq-test-") {
					t.Errorf("removed %s", name)
				}
			}
			if args[0] == "--all" && !slices.Equal(downProjects(eng), []string{labProject}) {
				t.Errorf("removed %q", downProjects(eng))
			}
		})
	}
}

func TestCleanAllSkipsAQuestWhoseFolderIsGoneAndSaysSo(t *testing.T) {
	h, repo, eng := twoQuestsInState(t)
	if err := os.RemoveAll(filepath.Join(repo, "quests", "fixture-hello-counter")); err != nil {
		t.Fatal(err)
	}

	if code := h.run("clean", "--all", "--yes"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if got := downProjects(eng); !slices.Equal(got, []string{labProject}) {
		t.Errorf("removed %q", got)
	}
	if got := h.stderr.String(); !strings.Contains(got, "fixture-hello-counter") || !strings.Contains(got, "folder is gone") {
		t.Errorf("stderr %q", got)
	}
}

func TestCleanAllWithNoQuestInTheStateAsksNothingAndRemovesNothing(t *testing.T) {
	h, _, eng := labQuest(t)

	if code := h.run("clean", "--all"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if got := h.stdout.String(); got != "Nothing to remove.\n" {
		t.Errorf("stdout %q", got)
	}
	if len(eng.Calls()) != 0 {
		t.Errorf("calls %+v", eng.Calls())
	}
}

func TestCleanJSONListsWhatWasRemovedAndTheBytesFreed(t *testing.T) {
	h, _, eng := twoQuestsInState(t)
	eng.Usage = map[string]int64{labProject: 20_000_000, labProject + "-sbx": 3, projectName: 100_000_000}

	if code := h.run("clean", "--all", "--yes", "--json"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	out := h.json()
	want := []any{projectName, labProject, labProject + "-sbx"}
	if !reflect.DeepEqual(out["removed"], want) || out["freed_bytes"] != float64(120_000_003) {
		t.Errorf("json %v", out)
	}
}

func TestANewUpAfterCleanMakesANewKey(t *testing.T) {
	h, repo, _ := labQuest(t)
	key := filepath.Join(repo, ".rq", "keys", "fixture-lab", "tester")
	step := func(args ...string) {
		t.Helper()
		if code := h.run(args...); code != 0 {
			t.Fatalf("%v: exit %d: %s", args, code, h.stderr.String())
		}
	}
	step("sandbox", "up")
	old, err := os.ReadFile(key)
	if err != nil {
		t.Fatal(err)
	}

	step("clean", "--yes")
	step("sandbox", "up")

	fresh, err := os.ReadFile(key)
	if err != nil || string(fresh) == string(old) {
		t.Errorf("want a new key, got the old one or none: %v", err)
	}
}

func TestCleanWithDockerNotReachableExitsTwoAndKeepsTheKeys(t *testing.T) {
	h, repo, eng := labQuest(t)
	writeFiles(t, repo, ".rq/keys/fixture-lab/tester")
	eng.VersionErr = &stack.Problem{Kind: stack.EngineUnreachable}

	if code := h.run("clean", "--yes"); code != 2 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if !exists(filepath.Join(repo, ".rq", "keys", "fixture-lab", "tester")) {
		t.Error("the key is gone")
	}
}

func TestAFailedDownKeepsTheKeysAndExitsTwo(t *testing.T) {
	h, repo, eng := labQuest(t)
	writeFiles(t, repo, ".rq/keys/fixture-lab/tester")
	eng.DownErr = &stack.CommandError{Op: "down", Exit: 1, Tail: "volume is in use"}

	if code := h.run("clean", "--yes"); code != 2 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if !exists(filepath.Join(repo, ".rq", "keys", "fixture-lab", "tester")) {
		t.Error("the key is gone")
	}
}

func TestCleanTakesTheLock(t *testing.T) {
	h, repo, eng := labQuest(t)
	release, err := practice.Repo{Dir: repo}.Lock(999)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	if code := h.run("clean", "--yes"); code != 1 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if got := h.stderr.String(); !strings.Contains(got, "another rq command is running (pid 999)") || len(eng.Calls()) != 0 {
		t.Errorf("stderr %q, calls %+v", got, eng.Calls())
	}
}

func TestCleanAllWithAQuestNameRemovesNothing(t *testing.T) {
	for _, args := range [][]string{{"--all", "fixture-lab"}, {"--all", "--quest", "fixture-lab"}, {"fixture-lab", "--quest", "fixture-hello-counter"}, {"a", "b"}} {
		h, _, eng := twoQuestsInState(t)

		if code := h.run(append([]string{"clean", "--yes"}, args...)...); code != 1 {
			t.Errorf("%v: exit %d: %s", args, code, h.stderr.String())
		}
		if got := downProjects(eng); len(got) != 0 {
			t.Errorf("%v removed %q", args, got)
		}
	}
}
