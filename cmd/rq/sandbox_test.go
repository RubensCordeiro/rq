package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
)

const projectName = "rq-fixture-hello-counter"

func startedQuest(t *testing.T, questYML string) (*harness, string, *stacktest.Fake) {
	t.Helper()
	h := newHarness(t)
	repo := makeRepo(t)
	dir := filepath.Join(repo, "quests", "fixture-hello-counter")
	write := func(path, body string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "compose.yml"), "services: {}\n")
	write(filepath.Join(dir, "quest.yml"), questYML)
	write(filepath.Join(dir, "challenge", "SPEC.md"), "spec\n")
	write(filepath.Join(repo, "quests", "other-quest", "quest.yml"), "services: []\n")
	write(filepath.Join(repo, ".rq", "state.json"), `{"active_quest": "fixture/hello-counter"}`)
	eng := goodEngine()
	eng.Containers = []stack.Container{{Service: "app", State: "running", Health: "healthy",
		Publishers: []stack.Publisher{{URL: "127.0.0.1", TargetPort: 8000, PublishedPort: 8000, Protocol: "tcp"}}}}
	h.env.Engine = eng
	h.env.Cwd = repo
	return h, repo, eng
}

const noServices = "id: fixture/hello-counter\nservices: []\n"
const withDB = "id: fixture/hello-counter\nservices: [db, redis]\n"

func upCalls(f *stacktest.Fake) []stacktest.Call {
	var out []stacktest.Call
	for _, c := range f.Calls() {
		if c.Method == "Up" {
			out = append(out, c)
		}
	}
	return out
}

func TestSandboxUpWithNoServicesPrintsTheNoticeAndStartsNothing(t *testing.T) {
	h, _, eng := startedQuest(t, noServices)
	if code := h.run("sandbox", "up"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}
	if got := strings.TrimSpace(h.stdout.String()); got != "This Quest has no Sandbox services." {
		t.Fatalf("stdout %q", got)
	}
	if len(upCalls(eng)) != 0 {
		t.Fatalf("nothing should start: %+v", eng.Calls())
	}
}

func TestSandboxUpStartsOnlyTheServicesProfiles(t *testing.T) {
	h, repo, eng := startedQuest(t, withDB)
	if code := h.run("sandbox", "up", "--wait-timeout", "90"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}
	ups := upCalls(eng)
	if len(ups) != 1 {
		t.Fatalf("want one up, got %+v", ups)
	}
	p := ups[0].Project
	wantFile := filepath.Join(repo, "quests", "fixture-hello-counter", "compose.yml")
	if p.Name != projectName || !reflect.DeepEqual(p.Files, []string{wantFile}) || !reflect.DeepEqual(p.Profiles, []string{"db", "redis"}) {
		t.Fatalf("project %+v", p)
	}
	if ups[0].Up.WaitTimeout != 90*time.Second {
		t.Fatalf("wait timeout %v", ups[0].Up.WaitTimeout)
	}
}

func TestStartBringsUpTheAppAfterTheSandboxAndPrintsTheURL(t *testing.T) {
	h, _, eng := startedQuest(t, withDB)
	if code := h.run("start"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}
	ups := upCalls(eng)
	if len(ups) != 2 {
		t.Fatalf("want two ups, got %+v", ups)
	}
	if !reflect.DeepEqual(ups[0].Project.Profiles, []string{"db", "redis"}) {
		t.Fatalf("sandbox profiles %v", ups[0].Project.Profiles)
	}
	if !reflect.DeepEqual(ups[1].Project.Profiles, []string{"db", "redis", "app"}) || !reflect.DeepEqual(ups[1].Up.Services, []string{"app"}) {
		t.Fatalf("app up %+v", ups[1])
	}
	if ups[1].Up.WaitTimeout != 60*time.Second {
		t.Fatalf("default wait timeout %v", ups[1].Up.WaitTimeout)
	}
	if !strings.Contains(h.stdout.String(), "App is up: http://127.0.0.1:8000") {
		t.Fatalf("stdout %q", h.stdout.String())
	}
}

func TestStartWithNoSandboxServicesBringsUpOnlyTheApp(t *testing.T) {
	h, _, eng := startedQuest(t, noServices)
	h.run("start", "--json")
	out := h.json()
	if out["ok"] != true || out["project"] != projectName || out["app_url"] != "http://127.0.0.1:8000" {
		t.Fatalf("json %v", out)
	}
	ups := upCalls(eng)
	if len(ups) != 1 || !reflect.DeepEqual(ups[0].Project.Profiles, []string{"app"}) {
		t.Fatalf("ups %+v", ups)
	}
}

func TestStartWithoutAChallengeFolderIsAPlayerError(t *testing.T) {
	h, repo, eng := startedQuest(t, noServices)
	if err := os.RemoveAll(filepath.Join(repo, "quests", "fixture-hello-counter", "challenge")); err != nil {
		t.Fatal(err)
	}
	if code := h.run("start"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if len(eng.Calls()) != 0 {
		t.Fatalf("calls %+v", eng.Calls())
	}
}

func TestSandboxDownDoesNotRemoveVolumes(t *testing.T) {
	h, _, eng := startedQuest(t, withDB)
	if code := h.run("sandbox", "down"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}
	var downs []stacktest.Call
	for _, c := range eng.Calls() {
		if c.Method == "Down" {
			downs = append(downs, c)
		}
	}
	if len(downs) != 1 || downs[0].Volumes {
		t.Fatalf("downs %+v", downs)
	}
	got := downs[0].Project.Profiles
	if !reflect.DeepEqual(got, []string{"db", "redis", "app", "test"}) {
		t.Fatalf("down must cover the app too, got %v", got)
	}
}

func dockerHarness(t *testing.T, questYML string, replies map[string]stacktest.Reply) (*harness, string, *stacktest.FakeDockerBin) {
	t.Helper()
	h, repo, _ := startedQuest(t, questYML)
	h.env.Engine = nil
	h.env.Getenv = func(k string) string { return h.vars[k] }
	replies["info"] = stacktest.Reply{Stdout: "27.0.1\n"}
	replies["compose_version"] = stacktest.Reply{Stdout: "2.29.0\n"}
	return h, repo, stacktest.FakeDocker(t, replies)
}

func TestEveryDockerCallPassesTheProjectTheFileAndAProfile(t *testing.T) {
	ps := `{"Service":"app","State":"running","Publishers":[{"URL":"0.0.0.0","TargetPort":8000,"PublishedPort":8123,"Protocol":"tcp"}]}` + "\n"
	h, repo, fake := dockerHarness(t, withDB, map[string]stacktest.Reply{"compose_ps": {Stdout: ps}})
	if code := h.run("start"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "App is up: http://127.0.0.1:8123") {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	file := filepath.Join(repo, "quests", "fixture-hello-counter", "compose.yml")
	var composeCalls int
	for _, c := range fake.Calls(t) {
		if len(c.Args) == 0 || c.Args[0] != "compose" || c.Args[1] == "version" || c.Args[1] == "ls" {
			continue
		}
		composeCalls++
		line := strings.Join(c.Args, " ")
		if !strings.Contains(line, "-p "+projectName+" ") || !strings.Contains(line, "-f "+file+" ") || !strings.Contains(line, "--profile db") {
			t.Fatalf("call lacks project, file or profile: %s", line)
		}
		if strings.Contains(line, " up ") && !strings.Contains(line, "-d --wait --wait-timeout 60") {
			t.Fatalf("up flags: %s", line)
		}
	}
	if composeCalls != 3 {
		t.Fatalf("want up, up, ps; got %d compose calls", composeCalls)
	}
}

func TestDownCallHasNoVolumeFlag(t *testing.T) {
	h, _, fake := dockerHarness(t, noServices, map[string]stacktest.Reply{})
	if code := h.run("sandbox", "down"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	var line string
	for _, c := range fake.Calls(t) {
		if strings.Contains(strings.Join(c.Args, " "), " down") {
			line = strings.Join(c.Args, " ")
		}
	}
	if line == "" || strings.Contains(line, "-v") {
		t.Fatalf("down line %q", line)
	}
}

func TestAFailingUpExitsTwoWithTheLastTwentyLinesAndTheLogsCommand(t *testing.T) {
	var lines []string
	for i := 1; i <= 30; i++ {
		lines = append(lines, fmt.Sprintf("log line %02d", i))
	}
	h, _, _ := dockerHarness(t, noServices, map[string]stacktest.Reply{
		"compose_up": {Stderr: strings.Join(lines, "\n") + "\n", Exit: 1},
	})
	if code := h.run("start"); code != 2 {
		t.Fatalf("exit %d", code)
	}
	got := h.stderr.String()
	if !strings.Contains(got, "log line 30") || !strings.Contains(got, "log line 11") || strings.Contains(got, "log line 10\n") {
		t.Fatalf("want lines 11 to 30:\n%s", got)
	}
	if !strings.Contains(got, "docker compose -p "+projectName+" logs app") {
		t.Fatalf("no logs command:\n%s", got)
	}
}

func TestDockerNotReachableExitsTwoWithTheEngineMessage(t *testing.T) {
	h, _, eng := startedQuest(t, withDB)
	eng.VersionErr = &stack.Problem{Kind: stack.EngineUnreachable, Detail: "cannot connect"}
	for _, args := range [][]string{{"start"}, {"sandbox", "up"}, {"sandbox", "down"}} {
		if code := h.run(args...); code != 2 {
			t.Fatalf("%v: exit %d", args, code)
		}
		if !strings.Contains(h.stderr.String(), "engine not reachable: cannot connect") {
			t.Fatalf("%v: stderr %q", args, h.stderr.String())
		}
	}
	if len(upCalls(eng)) != 0 {
		t.Fatal("up must not run")
	}
}

func TestASecondCommandWhileTheLockIsHeldExitsOne(t *testing.T) {
	h, repo, eng := startedQuest(t, noServices)
	release, err := practice.Repo{Dir: repo}.Lock(99)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if code := h.run("start"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(h.stderr.String(), "another rq command is running") || len(eng.Calls()) != 0 {
		t.Fatalf("stderr %q, calls %+v", h.stderr.String(), eng.Calls())
	}
}

func TestTheQuestComesFromTheFlagThenTheFolderThenTheState(t *testing.T) {
	h, repo, eng := startedQuest(t, noServices)
	otherQuest := filepath.Join(repo, "quests", "other-quest")
	if err := os.WriteFile(filepath.Join(otherQuest, "compose.yml"), []byte("services: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h.run("sandbox", "down")
	h.run("sandbox", "down", "--quest", "other/quest")
	h.env.Cwd = otherQuest
	h.run("sandbox", "down")
	var names []string
	for _, c := range eng.Calls() {
		if c.Method == "Down" {
			names = append(names, c.Project.Name)
		}
	}
	want := []string{projectName, "rq-other-quest", "rq-other-quest"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("projects %v", names)
	}
}

func TestNoQuestAtAllListsTheStartedOnes(t *testing.T) {
	h, repo, _ := startedQuest(t, noServices)
	if err := os.Remove(filepath.Join(repo, ".rq", "state.json")); err != nil {
		t.Fatal(err)
	}
	if code := h.run("sandbox", "down"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(h.stderr.String(), "fixture-hello-counter") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestSandboxWithoutUpOrDownIsAPlayerError(t *testing.T) {
	h, _, _ := startedQuest(t, noServices)
	if code := h.run("sandbox"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if code := h.run("sandbox", "reset"); code != 1 {
		t.Fatalf("exit %d", code)
	}
}

func TestWaitTimeoutIsRefusedOnDown(t *testing.T) {
	h, _, eng := startedQuest(t, noServices)
	if code := h.run("sandbox", "down", "--wait-timeout", "5"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if len(eng.Calls()) != 0 {
		t.Fatalf("calls %+v", eng.Calls())
	}
}
