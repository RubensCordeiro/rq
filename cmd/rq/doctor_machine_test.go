package main

import (
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

const gib = 1 << 30

func questDoctor(t *testing.T, questYML string) (*harness, string, *stacktest.Fake) {
	t.Helper()
	h, repo, eng := startedQuest(t, questYML)
	h.env.API = func(*url.URL) Server { return &doctorAPI{reply: goodCatalog()} }
	return h, repo, eng
}

func doctorCheck(t *testing.T, h *harness, id string, args ...string) (status, detail string) {
	t.Helper()
	h.run(append([]string{"doctor", "--json"}, args...)...)
	_, by := checkIDs(t, h)
	c, ok := by[id]
	if !ok {
		t.Fatalf("no check %q: %s%s", id, h.stdout.String(), h.stderr.String())
	}
	return c["status"].(string), c["detail"].(string)
}

func wantCheck(t *testing.T, h *harness, id, status, detail string, args ...string) {
	t.Helper()
	gotStatus, gotDetail := doctorCheck(t, h, id, args...)
	if gotStatus != status || gotDetail != detail {
		t.Fatalf("%s: got %s %q, want %s %q", id, gotStatus, gotDetail, status, detail)
	}
}

func TestDoctorWarnsWithBothNumbersWhenDockerHasTooLittleMemory(t *testing.T) {
	h, _, eng := questDoctor(t, noServices+"requires:\n  docker_memory_gb: 4\n")
	eng.HostInfo = stack.HostInfo{MemTotal: 2 * gib}
	wantCheck(t, h, "resources", "warn", "Docker has 2.0 GB, Quest needs 4 GB")
}

func TestDoctorTakesTheNeedFromTheActiveQuest(t *testing.T) {
	h, repo, eng := questDoctor(t, noServices+"requires:\n  docker_memory_gb: 6\n")
	other := filepath.Join(repo, "quests", "other-quest")
	if err := os.WriteFile(filepath.Join(other, "quest.yml"), []byte("requires:\n  docker_memory_gb: 8\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	eng.HostInfo = stack.HostInfo{MemTotal: 5 * gib}

	wantCheck(t, h, "resources", "warn", "Docker has 5.0 GB, Quest needs 6 GB")
	wantCheck(t, h, "resources", "warn", "Docker has 5.0 GB, Quest needs 8 GB", "--quest", "other-quest")
	h.env.Cwd = other
	wantCheck(t, h, "resources", "warn", "Docker has 5.0 GB, Quest needs 8 GB")
	wantCheck(t, h, "resources", "warn", "Docker has 5.0 GB, Quest needs 6 GB", "--quest", "fixture/hello-counter")
}

func TestDoctorWarnsWhenFreeDiskIsUnderWhatTheQuestNeeds(t *testing.T) {
	h, repo, _ := questDoctor(t, noServices)
	var asked string
	free := int64(14 * gib)
	h.env.FreeDisk = func(dir string) (int64, error) { asked = dir; return free, nil }

	wantCheck(t, h, "disk", "warn", "14.0 GB free, Quest needs 15 GB")
	if asked != repo {
		t.Fatalf("measured %q, want the Practice repo %q", asked, repo)
	}
	free = 15 * gib
	wantCheck(t, h, "disk", "ok", "15.0 GB free, Quest needs 15 GB")

	quest := filepath.Join(repo, "quests", "fixture-hello-counter", "quest.yml")
	if err := os.WriteFile(quest, []byte(noServices+"requires:\n  disk_gb: 40\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wantCheck(t, h, "disk", "warn", "15.0 GB free, Quest needs 40 GB")
}

func TestDoctorNamesEachEngineKindFromWhatDockerSays(t *testing.T) {
	cases := []struct {
		kind    string
		context string
		info    string
	}{
		{"Docker Desktop", "desktop-linux", `{"OperatingSystem":"Docker Desktop","Name":"docker-desktop","MemTotal":8321499136,"CgroupVersion":"2"}`},
		{"OrbStack", "orbstack", `{"OperatingSystem":"OrbStack","Name":"orbstack","MemTotal":8321499136,"CgroupVersion":"2"}`},
		{"Colima", "colima", `{"OperatingSystem":"Ubuntu 24.04.1 LTS","Name":"colima","MemTotal":8321499136,"CgroupVersion":"2"}`},
		{"Colima", "colima-work", `{"OperatingSystem":"Ubuntu 24.04.1 LTS","Name":"lima-work","MemTotal":8321499136,"CgroupVersion":"2"}`},
		{"Docker Engine", "default", `{"OperatingSystem":"Debian GNU/Linux 13 (trixie)","Name":"buildbox","MemTotal":8321499136,"CgroupVersion":"2"}`},
	}
	for _, c := range cases {
		t.Run(c.context, func(t *testing.T) {
			stacktest.FakeDocker(t, map[string]stacktest.Reply{
				"info":            {Stdout: "27.0.1\n"},
				"info_json":       {Stdout: c.info + "\n"},
				"context_show":    {Stdout: c.context + "\n"},
				"compose_version": {Stdout: "2.29.0\n"},
			})
			h, _, _ := questDoctor(t, noServices)
			h.env.Engine = nil
			wantCheck(t, h, "engine_kind", "info", c.kind)
			wantCheck(t, h, "cgroup", "info", "cgroup v2")
			wantCheck(t, h, "resources", "ok", "Docker has 7.7 GB, Quest needs 4 GB")
		})
	}
}

func TestDoctorWarnsWhenTheQuestNeedsCgroupV2AndTheEngineHasV1(t *testing.T) {
	h, _, eng := questDoctor(t, noServices+"requires:\n  cgroup: v2\n")
	eng.HostInfo = stack.HostInfo{CgroupVersion: "1"}
	wantCheck(t, h, "cgroup", "warn", "cgroup v1, Quest needs v2")
	eng.HostInfo = stack.HostInfo{CgroupVersion: "2"}
	wantCheck(t, h, "cgroup", "info", "cgroup v2")
}

func TestDoctorWarnsWhenUvIsMissing(t *testing.T) {
	h, _, _ := questDoctor(t, noServices)
	h.env.LookPath = func(name string) (string, error) { return "", exec.ErrNotFound }
	wantCheck(t, h, "uv", "warn", "uv was not found on PATH. Install uv to run your code outside Docker.")
	h.env.LookPath = func(name string) (string, error) { return "/opt/bin/" + name, nil }
	wantCheck(t, h, "uv", "ok", "/opt/bin/uv")
}

func TestDoctorWithNoPracticeRepoUsesTheDefaultsAndSkipsTheQuestChecks(t *testing.T) {
	eng := goodEngine()
	eng.HostInfo = stack.HostInfo{MemTotal: 3 * gib, CgroupVersion: "1"}
	h := doctorHarness(t, &doctorAPI{reply: goodCatalog()}, eng)
	h.env.FreeDisk = func(string) (int64, error) { return 10 * gib, nil }

	wantCheck(t, h, "resources", "warn", "Docker has 3.0 GB, Quest needs 4 GB")
	wantCheck(t, h, "disk", "warn", "10.0 GB free, Quest needs 15 GB")
	wantCheck(t, h, "cgroup", "info", "cgroup v1")
	wantCheck(t, h, "quest_disk", "info", "no Quest yet")
}

func TestDoctorShowsTheDiskEachStartedQuestUses(t *testing.T) {
	h, _, eng := questDoctor(t, noServices)
	eng.Usage = map[string]int64{"rq-fixture-hello-counter": 1_250_000_000, "someone-elses": 9_000_000_000}
	wantCheck(t, h, "quest_disk", "info", "fixture-hello-counter 1.2 GB, other-quest 0 MB")
}

func TestDoctorAddsUpContainersAndVolumesFromWhatDockerSays(t *testing.T) {
	df := `{"Images":[{"Size":"900MB"}],"BuildCache":[],
"Containers":[
 {"Labels":"com.docker.compose.project=rq-fixture-hello-counter,com.docker.compose.service=db","Size":"2.24MB (virtual 150MB)"},
 {"Labels":"com.docker.compose.project=rq-other-quest","Size":"0B"},
 {"Labels":"","Size":"5GB"}],
"Volumes":[
 {"Labels":"com.docker.compose.project=rq-fixture-hello-counter","Size":"1.5GB"},
 {"Labels":"com.docker.compose.project=rq-fixture-hello-counter","Size":"512kB"},
 {"Labels":"com.docker.compose.project=rq-other-quest","Size":"40.5MB"},
 {"Labels":"com.docker.compose.project=rq-other-quest","Size":"N/A"}]}`
	stacktest.FakeDocker(t, map[string]stacktest.Reply{
		"info":            {Stdout: "27.0.1\n"},
		"compose_version": {Stdout: "2.29.0\n"},
		"system_df":       {Stdout: df},
	})
	h, _, _ := questDoctor(t, noServices)
	h.env.Engine = nil
	wantCheck(t, h, "quest_disk", "info", "fixture-hello-counter 1.5 GB, other-quest 40 MB")
}

const memoryWarning = "Docker has 2.0 GB, Quest needs 4 GB"

func TestSandboxUpPrintsTheMemoryWarningOnceAndStillStarts(t *testing.T) {
	h, _, eng := startedQuest(t, withDB)
	eng.HostInfo = stack.HostInfo{MemTotal: 2 * gib}
	if code := h.run("sandbox", "up"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if n := strings.Count(h.stdout.String(), memoryWarning); n != 1 || len(upCalls(eng)) != 1 {
		t.Fatalf("warning printed %d times, %d ups\n%s", n, len(upCalls(eng)), h.stdout.String())
	}
}

func TestStartPrintsTheMemoryWarningOnceAndStillStarts(t *testing.T) {
	h, _, eng := startedQuest(t, withDB)
	eng.HostInfo = stack.HostInfo{MemTotal: 2 * gib}
	if code := h.run("start"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if n := strings.Count(h.stdout.String(), memoryWarning); n != 1 || len(upCalls(eng)) != 2 {
		t.Fatalf("warning printed %d times, %d ups\n%s", n, len(upCalls(eng)), h.stdout.String())
	}
}

func TestTestPrintsTheMemoryWarningOnceAndStillRunsTheStages(t *testing.T) {
	h, _, eng := testQuest(t)
	eng.HostInfo = stack.HostInfo{MemTotal: 2 * gib}
	part := stagePart("S1", results.Pass, passReq("S1.R1"))
	testerReturns(t, eng, &part, 0)
	if code := h.run("test", "1", "--no-submit"); code != 0 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}
	if n := strings.Count(h.stdout.String(), memoryWarning); n != 1 {
		t.Fatalf("warning printed %d times\n%s", n, h.stdout.String())
	}
}

func TestDoctorWithOnlyWarningsExitsZeroAndWritesNothing(t *testing.T) {
	h, repo, eng := questDoctor(t, noServices+"requires:\n  cgroup: v2\n")
	eng.HostInfo = stack.HostInfo{MemTotal: 1 * gib, CgroupVersion: "1", Kind: stack.DockerEngine}
	h.env.FreeDisk = func(string) (int64, error) { return 1 * gib, nil }
	h.env.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	before := listFiles(t, repo)

	if code := h.run("doctor"); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, h.stdout.String(), h.stderr.String())
	}
	for _, want := range []string{
		"warn resources   Docker has 1.0 GB, Quest needs 4 GB\n",
		"warn disk        1.0 GB free, Quest needs 15 GB\n",
		"warn cgroup      cgroup v1, Quest needs v2\n",
		"info engine_kind Docker Engine\n",
		"warn uv          uv was not found",
		"info quest_disk  fixture-hello-counter 0 MB",
	} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Fatalf("missing %q in\n%s", want, h.stdout.String())
		}
	}
	if after := listFiles(t, repo); !slices.Equal(before, after) {
		t.Fatalf("doctor wrote files: %v then %v", before, after)
	}
	assertEmptyDir(t, h.vars["RQ_CONFIG_DIR"])
}

func listFiles(t *testing.T, dir string) []string {
	t.Helper()
	var paths []string
	err := filepath.WalkDir(dir, func(p string, _ fs.DirEntry, err error) error {
		paths = append(paths, p)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestDoctorDoesNotReportMachineFiguresWhenTheEngineIsUnreachable(t *testing.T) {
	h, _, eng := questDoctor(t, noServices)
	eng.VersionErr = &stack.Problem{Kind: stack.EngineUnreachable}
	for _, id := range []string{"resources", "cgroup", "engine_kind", "quest_disk"} {
		wantCheck(t, h, id, "warn", "Not checked: an earlier Docker check failed.")
	}
	wantCheck(t, h, "disk", "ok", "100.0 GB free, Quest needs 15 GB")
}

func TestDoctorStillRunsEveryCheckWhenTheQuestCannotBeRead(t *testing.T) {
	quest := filepath.Join("quests", "fixture-hello-counter", "quest.yml")
	state := filepath.Join(".rq", "state.json")
	write := func(path, body string) func(t *testing.T, h *harness, repo string) {
		return func(t *testing.T, _ *harness, repo string) {
			if err := os.WriteFile(filepath.Join(repo, path), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	cases := []struct {
		name  string
		spoil func(t *testing.T, h *harness, repo string)
		names string
	}{
		{"invalid quest.yml of the active Quest", write(quest, "requires: [\n"), "quest.yml"},
		{"missing quest.yml in the current folder", func(t *testing.T, h *harness, repo string) {
			if err := os.Remove(filepath.Join(repo, quest)); err != nil {
				t.Fatal(err)
			}
			h.env.Cwd = filepath.Join(repo, filepath.Dir(quest))
		}, "quest.yml"},
		{"corrupt state.json", write(state, "{not json"), "state.json"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, repo, eng := questDoctor(t, noServices)
			eng.HostInfo = stack.HostInfo{MemTotal: 2 * gib}
			c.spoil(t, h, repo)
			if code := h.run("doctor", "--json"); code != 0 {
				t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
			}
			ids, by := checkIDs(t, h)
			want := []string{"version", "server", "catalog", "login", "docker", "engine", "compose",
				"quest", "resources", "disk", "cgroup", "engine_kind", "bind_mount", "uv", "quest_disk"}
			if !slices.Equal(ids, want) {
				t.Fatalf("ids %v", ids)
			}
			if d := by["quest"]["detail"].(string); by["quest"]["status"] != "warn" || !strings.Contains(d, c.names) || !strings.Contains(d, "defaults") {
				t.Fatalf("quest: %v", by["quest"])
			}
			if by["resources"]["detail"] != memoryWarning {
				t.Fatalf("resources: %v", by["resources"])
			}
		})
	}
}

func TestDoctorAllowsDockerToReportALittleLessMemoryThanThePlayerGaveIt(t *testing.T) {
	h, _, eng := questDoctor(t, noServices)
	eng.HostInfo = stack.HostInfo{MemTotal: 4_089_000_000}
	wantCheck(t, h, "resources", "ok", "Docker has 3.8 GB, Quest needs 4 GB")
	eng.HostInfo = stack.HostInfo{MemTotal: 3_980_000_000}
	wantCheck(t, h, "resources", "warn", "Docker has 3.7 GB, Quest needs 4 GB")
}

func TestDoctorSaysTheCgroupVersionIsUnknownWhenDockerGivesNone(t *testing.T) {
	h, _, eng := questDoctor(t, noServices)
	eng.HostInfo = stack.HostInfo{}
	wantCheck(t, h, "cgroup", "info", "cgroup version unknown")
}
