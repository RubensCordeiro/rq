package stack_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
)

func running(name, composeFile string) stack.ProjectInfo {
	return stack.ProjectInfo{Name: name, Status: "running(2)", Files: []string{composeFile}}
}

func roomRepo(t *testing.T, fake *stacktest.Fake, folders ...string) (stack.Stack, practice.Repo) {
	t.Helper()
	repo := practice.Repo{Dir: t.TempDir()}
	for _, folder := range folders {
		dir := repo.QuestFolder(folder).Dir
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, body := range map[string]string{"quest.yml": "services: [db]\n", "compose.yml": "services: {}\n"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return stack.NewStack(fake, repo, repo.QuestFolder("mine")), repo
}

var mine = stack.Project{Name: "rq-mine", Files: []string{"/repo/quests/mine/compose.yml"}}

func TestARunningOtherQuestIsTakenDownWithItsOwnFilesAndKeepsItsVolumes(t *testing.T) {
	fake := &stacktest.Fake{}
	s, repo := roomRepo(t, fake, "mine", "other")
	file := repo.QuestFolder("other").ComposeFile()
	fake.ProjectList = []stack.ProjectInfo{running("rq-other", file)}

	if err := s.Up(context.Background(), mine, stack.UpOpts{}); err != nil {
		t.Fatal(err)
	}

	calls := fake.Calls()
	if got, want := methodNames(calls), []string{"Projects", "Down", "Up"}; !slices.Equal(got, want) {
		t.Fatalf("calls %v, want %v", got, want)
	}
	down := calls[1]
	if down.Project.Name != "rq-other" || !slices.Equal(down.Project.Files, []string{file}) || down.Volumes {
		t.Errorf("down %+v", down)
	}
	if want := []string{"db", "app", "test"}; !slices.Equal(down.Project.Profiles, want) {
		t.Errorf("profiles %v, want %v", down.Project.Profiles, want)
	}
}

func methodNames(calls []stacktest.Call) []string {
	var out []string
	for _, c := range calls {
		out = append(out, c.Method)
	}
	return out
}

func TestAnOtherQuestWithNoFolderHereIsRemovedByItsProjectLabel(t *testing.T) {
	fake := &stacktest.Fake{ProjectList: []stack.ProjectInfo{running("rq-gone", "/elsewhere/quests/gone/compose.yml")}}
	s, _ := roomRepo(t, fake, "mine")

	if err := s.Up(context.Background(), mine, stack.UpOpts{}); err != nil {
		t.Fatal(err)
	}

	calls := fake.Calls()
	if got, want := methodNames(calls), []string{"Projects", "RemoveProject", "Up"}; !slices.Equal(got, want) {
		t.Fatalf("calls %v, want %v", got, want)
	}
	if calls[1].Project.Name != "rq-gone" {
		t.Errorf("stopped %q", calls[1].Project.Name)
	}
}

func TestRemovingByLabelRemovesTheProjectsContainersAndNetworksAndNoVolumes(t *testing.T) {
	fake := stacktest.FakeDocker(t, map[string]stacktest.Reply{
		"ps":         {Stdout: "aaa111\nbbb222\n"},
		"network_ls": {Stdout: "net333\nnet444\n"},
	})

	if err := stack.NewCLI(os.Environ(), nil).RemoveProject(context.Background(), "rq-gone"); err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, c := range fake.Calls(t) {
		got = append(got, strings.Join(c.Args, " "))
	}
	want := []string{
		"ps -aq --filter label=com.docker.compose.project=rq-gone",
		"stop aaa111 bbb222",
		"rm aaa111 bbb222",
		"network ls -q --filter label=com.docker.compose.project=rq-gone",
		"network rm net333 net444",
	}
	if !slices.Equal(got, want) {
		t.Errorf("commands\n got %q\nwant %q", got, want)
	}
}

func TestThisQuestsOwnProjectAndItsSandboxProjectAreNotStopped(t *testing.T) {
	fake := &stacktest.Fake{}
	s, repo := roomRepo(t, fake, "mine", "mine-sbx")
	fake.ProjectList = []stack.ProjectInfo{
		running("rq-mine", repo.QuestFolder("mine").ComposeFile()),
		running("rq-mine-sbx", repo.QuestFolder("mine-sbx").ComposeFile()),
	}

	if err := s.Up(context.Background(), mine, stack.UpOpts{}); err != nil {
		t.Fatal(err)
	}

	if got, want := methodNames(fake.Calls()), []string{"Projects", "Up"}; !slices.Equal(got, want) {
		t.Errorf("calls %v, want %v", got, want)
	}
}

func TestATestProjectIsNotStopped(t *testing.T) {
	assertLeftAlone(t, running("rq-test-x", "/elsewhere/quests/test-x/compose.yml"))
}

func assertLeftAlone(t *testing.T, others ...stack.ProjectInfo) {
	t.Helper()
	fake := &stacktest.Fake{ProjectList: others}
	s, _ := roomRepo(t, fake, "mine")

	if err := s.Up(context.Background(), mine, stack.UpOpts{}); err != nil {
		t.Fatal(err)
	}

	if got, want := methodNames(fake.Calls()), []string{"Projects", "Up"}; !slices.Equal(got, want) {
		t.Errorf("calls %v, want %v", got, want)
	}
}

func TestAProjectNotNamedLikeAQuestIsNotStopped(t *testing.T) {
	assertLeftAlone(t,
		running("other", "/elsewhere/quests/other/compose.yml"),
		running("tibia-rubens", "/elsewhere/tibia-rubens/docker-compose.yml"),
	)
}

func TestAProjectRqDidNotStartIsNotStoppedEvenWithAnRqName(t *testing.T) {
	assertLeftAlone(t,
		running("rq-dashboard", "/home/me/rq-dashboard/compose.yml"),
		running("rq-worker", "/home/me/quests/another/compose.yml"),
		running("rq-jobs", "/home/me/quests/jobs/docker-compose.yml"),
		stack.ProjectInfo{Name: "rq-bare", Status: "running(1)", Files: []string{""}},
	)
}

func TestAStoppedOtherQuestIsRemovedBecauseItsContainersStillHoldTheNames(t *testing.T) {
	fake := &stacktest.Fake{ProjectList: []stack.ProjectInfo{
		{Name: "rq-idle", Status: "exited(2)", Files: []string{"/elsewhere/quests/idle/compose.yml"}},
		{Name: "rq-half", Status: "exited(1), running(1)", Files: []string{"/elsewhere/quests/half/compose.yml"}},
	}}
	s, _ := roomRepo(t, fake, "mine")

	if err := s.Up(context.Background(), mine, stack.UpOpts{}); err != nil {
		t.Fatal(err)
	}

	var removed []string
	for _, c := range fake.Calls() {
		if c.Method == "RemoveProject" {
			removed = append(removed, c.Project.Name)
		}
	}
	if want := []string{"rq-idle", "rq-half"}; !slices.Equal(removed, want) {
		t.Errorf("removed %v, want %v", removed, want)
	}
}

func TestStoppedProjectsThatAreNotAnotherQuestOfRqAreLeftAlone(t *testing.T) {
	exited := func(name, composeFile string) stack.ProjectInfo {
		return stack.ProjectInfo{Name: name, Status: "exited(1)", Files: []string{composeFile}}
	}
	assertLeftAlone(t,
		exited("rq-mine", "/elsewhere/quests/mine/compose.yml"),
		exited("rq-mine-sbx", "/elsewhere/quests/mine-sbx/compose.yml"),
		exited("rq-test-x", "/elsewhere/quests/test-x/compose.yml"),
		exited("someapp", "/elsewhere/someapp/docker-compose.yml"),
		exited("rq-dashboard", "/home/me/rq-dashboard/compose.yml"),
	)
}
