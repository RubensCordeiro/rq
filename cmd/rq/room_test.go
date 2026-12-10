package main

import (
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
)

func runningQuest(folder string) stack.ProjectInfo {
	return stack.ProjectInfo{Name: "rq-" + folder, Status: "running(2)",
		Files: []string{filepath.Join("/practice", "quests", folder, "compose.yml")}}
}

const removedLine = "Removed the containers of rq-other-quest to make room. Its volumes are kept."

func TestSandboxUpSaysWhichQuestItRemovedToMakeRoom(t *testing.T) {
	h, _, eng := startedQuest(t, withDB)
	eng.ProjectList = []stack.ProjectInfo{runningQuest("other-quest")}

	if code := h.run("sandbox", "up"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if got, want := h.stdout.String(), removedLine+"\nSandbox is up.\n"; got != want {
		t.Errorf("stdout %q, want %q", got, want)
	}
}

func TestAFailureToRemoveExitsTwoNamingTheProjectAndStartsNothing(t *testing.T) {
	h, _, eng := startedQuest(t, withDB)
	eng.ProjectList = []stack.ProjectInfo{runningQuest("other-quest")}
	eng.DownErr = &stack.CommandError{Op: "down", Exit: 1, Tail: "Error response from daemon: cannot remove it"}

	if code := h.run("sandbox", "up"); code != 2 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	got := h.stderr.String()
	for _, want := range []string{"rq-other-quest", "Error response from daemon: cannot remove it"} {
		if !strings.Contains(got, want) {
			t.Errorf("stderr lacks %q: %q", want, got)
		}
	}
	if len(upCalls(eng)) != 0 || strings.Contains(h.stdout.String(), "Removed") {
		t.Errorf("stdout %q, ups %+v", h.stdout.String(), upCalls(eng))
	}
}

func TestTheJSONListsTheRemovedProjectsAsStopped(t *testing.T) {
	h, _, eng := startedQuest(t, withDB)
	eng.ProjectList = []stack.ProjectInfo{runningQuest("other-quest"), runningQuest("third-quest")}

	h.run("sandbox", "up", "--json")

	want := []any{"rq-other-quest", "rq-third-quest"}
	if got := h.json()["stopped"]; !reflect.DeepEqual(got, want) {
		t.Errorf("stopped %v, want %v", got, want)
	}
	if !strings.Contains(h.stderr.String(), removedLine) {
		t.Errorf("stderr %q", h.stderr.String())
	}
}

func TestWithNothingElseRunningNothingIsPrintedAndOnlyTheListingIsAdded(t *testing.T) {
	h, _, fake := dockerHarness(t, withDB, map[string]stacktest.Reply{"compose_ls": {Stdout: "[]\n"}})

	if code := h.run("sandbox", "up"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if got := h.stdout.String(); got != "Sandbox is up.\n" {
		t.Errorf("stdout %q", got)
	}
	var added []string
	for _, c := range fake.Calls(t) {
		line := strings.Join(c.Args, " ")
		if strings.HasPrefix(line, "compose ls") || strings.HasPrefix(line, "ps ") || strings.HasPrefix(line, "stop ") || strings.Contains(line, " stop") {
			added = append(added, line)
		}
	}
	if want := []string{"compose ls -a --format json"}; !slices.Equal(added, want) {
		t.Errorf("calls %q, want %q", added, want)
	}
}

func TestStartRemovesTheOtherQuestBeforeItBringsAnythingUp(t *testing.T) {
	h, _, eng := startedQuest(t, withDB)
	eng.ProjectList = []stack.ProjectInfo{runningQuest("other-quest")}
	eng.DownErr = errors.New("boom")

	if code := h.run("start"); code != 2 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}
	if len(upCalls(eng)) != 0 {
		t.Errorf("ups %+v", upCalls(eng))
	}
}

func TestALabUpRemovesTheOtherQuestAndListsItInTheJSON(t *testing.T) {
	h, _, eng := labQuest(t)
	eng.ProjectList = []stack.ProjectInfo{runningQuest("other-quest")}

	if code := h.run("sandbox", "up", "--json"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if got, want := h.json()["stopped"], []any{"rq-other-quest"}; !reflect.DeepEqual(got, want) {
		t.Errorf("stopped %v, want %v", got, want)
	}
	if got, want := roomSteps(eng), []string{"RemoveProject", "Up"}; !slices.Equal(got, want) {
		t.Errorf("calls %v, want %v", got, want)
	}
}

func roomSteps(f *stacktest.Fake) []string {
	var out []string
	for _, c := range f.Calls() {
		if c.Method == "RemoveProject" || c.Method == "Up" {
			out = append(out, c.Method)
		}
	}
	return out
}

func TestResetRemovesTheOtherQuestBeforeItRecreatesTheLab(t *testing.T) {
	h, _, eng := labQuest(t)
	eng.ProjectList = []stack.ProjectInfo{runningQuest("other-quest")}

	if code := h.run("reset", "--yes"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if got, want := roomSteps(eng), []string{"RemoveProject", "Up"}; !slices.Equal(got, want) {
		t.Errorf("calls %v, want %v", got, want)
	}
	if !strings.Contains(h.stdout.String(), removedLine) {
		t.Errorf("stdout %q", h.stdout.String())
	}
}

func TestTestRemovesTheOtherQuestBeforeItBringsAServicesQuestUp(t *testing.T) {
	h, _, eng := testQuest(t)
	eng.ProjectList = []stack.ProjectInfo{runningQuest("other-quest")}
	eng.DownErr = errors.New("boom")

	if code := h.run("test"); code != 2 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if !strings.Contains(h.stderr.String(), "cannot remove rq-other-quest to make room: boom") {
		t.Errorf("stderr %q", h.stderr.String())
	}
	if len(upCalls(eng)) != 0 || len(runCalls(eng)) != 0 {
		t.Errorf("calls %+v", eng.Calls())
	}
}

func TestTestRemovesTheOtherQuestBeforeItResetsALabThatIsAlreadyUp(t *testing.T) {
	h, _, eng := labTestQuest(t)
	eng.ProjectList = []stack.ProjectInfo{runningQuest("other-quest")}

	h.run("test", "--no-submit", "--json")

	if got := roomSteps(eng); len(got) < 2 || got[0] != "RemoveProject" {
		t.Errorf("calls %v, want RemoveProject first", got)
	}
	if got, want := h.json()["stopped"], []any{"rq-other-quest"}; !reflect.DeepEqual(got, want) {
		t.Errorf("stopped %v, want %v", got, want)
	}
}
