package main

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
)

const registryCompose = "services:\n  app:\n    image: 127.0.0.1:5000/rq-app@sha256:1111111111111111111111111111111111111111111111111111111111111111\n"

func imageQuest(t *testing.T, compose string) (*harness, string, *stacktest.Fake) {
	t.Helper()
	h, repo, eng := questDoctor(t, noServices)
	path := filepath.Join(repo, "quests", "fixture-hello-counter", "compose.yml")
	if err := os.WriteFile(path, []byte(compose), 0o644); err != nil {
		t.Fatal(err)
	}
	return h, repo, eng
}

func refusedURL(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = l.Close()
	return "http://" + l.Addr().String()
}

func TestDoctorFailsWithTheRegistryUpHintWhenTheRegistryRefuses(t *testing.T) {
	h, _, _ := imageQuest(t, registryCompose)
	h.env.Registry = refusedURL(t)
	wantCheck(t, h, "registry", "fail", "Is the local registry running? make registry-up")
	if code := h.run("doctor"); code != 2 {
		t.Fatalf("exit %d, want 2\n%s", code, h.stdout.String())
	}
}

const appCompose = "services:\n  app:\n    image: some-app:1\n"

const unseenFolder = "Docker cannot see your folder: the list of %s inside a container is empty. Check that Docker may read it."

func TestDoctorFailsWhenTheFolderLooksEmptyInsideAContainer(t *testing.T) {
	h, repo, eng := imageQuest(t, appCompose)
	eng.Pulled = []string{"some-app:1"}
	eng.Listing = ""
	wantCheck(t, h, "bind_mount", "fail", fmt.Sprintf(unseenFolder, repo))
	if code := h.run("doctor"); code != 2 {
		t.Fatalf("exit %d, want 2\n%s", code, h.stdout.String())
	}
}

func probeDocker(t *testing.T, run stacktest.Reply) *stacktest.FakeDockerBin {
	t.Helper()
	return stacktest.FakeDocker(t, map[string]stacktest.Reply{
		"info":            {Stdout: "27.0.1\n"},
		"compose_version": {Stdout: "2.29.0\n"},
		"image":           {Stdout: "sha256:abc\n"},
		"run":             run,
	})
}

func dockerCalls(t *testing.T, fake *stacktest.FakeDockerBin, verb string) [][]string {
	t.Helper()
	var out [][]string
	for _, c := range fake.Calls(t) {
		if c.Args[0] == verb {
			out = append(out, c.Args)
		}
	}
	return out
}

func TestDoctorRemovesTheProbeContainerAlsoWhenTheProbeFails(t *testing.T) {
	fake := probeDocker(t, stacktest.Reply{Stderr: "docker: Error response from daemon: Mounts denied.\n", Exit: 125})
	h, repo, _ := imageQuest(t, appCompose)
	h.env.Engine = nil

	status, detail := doctorCheck(t, h, "bind_mount")
	if status != "fail" || !strings.Contains(detail, "Docker cannot see your folder") || !strings.Contains(detail, "Mounts denied") {
		t.Fatalf("bind_mount: %s %q", status, detail)
	}
	runs, removals := dockerCalls(t, fake, "run"), dockerCalls(t, fake, "rm")
	if len(runs) != 1 || len(removals) != 1 {
		t.Fatalf("runs %q, removals %q", runs, removals)
	}
	name := runs[0][2]
	if !regexp.MustCompile(`^rq-doctor-[0-9a-f]{8}$`).MatchString(name) {
		t.Fatalf("name %q", name)
	}
	wantRun := []string{"run", "--name", name, "--pull", "never", "--network", "none",
		"-v", repo + ":/rq-probe:ro", "--entrypoint", "ls", "some-app:1", "-A", "/rq-probe"}
	if !slices.Equal(runs[0], wantRun) {
		t.Errorf("run %q\nwant %q", runs[0], wantRun)
	}
	if want := []string{"rm", "-f", "-v", name}; !slices.Equal(removals[0], want) {
		t.Errorf("rm %q, want %q", removals[0], want)
	}
}

func labDoctor(t *testing.T) (*harness, string, *stacktest.Fake) {
	t.Helper()
	return labDoctorWith(t, labQuestYML)
}

func labNetDoctor(t *testing.T) (*harness, string, *stacktest.Fake) {
	t.Helper()
	return labDoctorWith(t, labNetQuestYML)
}

func labDoctorWith(t *testing.T, questYML string) (*harness, string, *stacktest.Fake) {
	t.Helper()
	h, repo, eng := labQuestWith(t, questYML)
	h.env.API = func(*url.URL) Server { return &doctorAPI{reply: goodCatalog()} }
	return h, repo, eng
}

func TestDoctorFailsAndNamesTheNetworkThatOverlapsTheLabSubnet(t *testing.T) {
	h, _, eng := labDoctor(t)
	eng.NetworkList = []stack.NetworkInfo{
		{Name: "bridge", Subnets: []string{"172.17.0.0/16"}},
		{Name: "rq-clash", Subnets: []string{"fd00::/64", "10.77.0.128/25"}},
	}
	wantCheck(t, h, "lab_subnet", "fail",
		"The Docker network rq-clash uses 10.77.0.128/25, which overlaps the lab subnet 10.77.0.0/24. A VPN may use this subnet too.")
	if code := h.run("doctor"); code != 2 {
		t.Fatalf("exit %d, want 2\n%s", code, h.stdout.String())
	}
}

func TestDoctorReadsTheNetworksDockerHasAndSkipsTheQuestsOwn(t *testing.T) {
	own := stacktest.Canned(t, "network-inspect-29.8.2.json")
	cases := []struct{ name, inspect, status string }{
		{"this Quest's own network", own, "ok"},
		{"another project's network", strings.ReplaceAll(own, "rq-fixture-lab", "someone-else"), "fail"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			stacktest.FakeDocker(t, map[string]stacktest.Reply{
				"info":            {Stdout: "27.0.1\n"},
				"compose_version": {Stdout: "2.29.0\n"},
				"network_ls":      {Stdout: "848cbc7df04a\n"},
				"network_inspect": {Stdout: c.inspect},
			})
			h, repo, _ := labDoctor(t)
			h.env.Engine = nil
			quest := filepath.Join(repo, "quests", "fixture-lab", "quest.yml")
			if err := os.WriteFile(quest, []byte(strings.ReplaceAll(labQuestYML, "10.77.0.", "10.213.99.")), 0o644); err != nil {
				t.Fatal(err)
			}
			status, detail := doctorCheck(t, h, "lab_subnet")
			if status != c.status || (status == "fail" && !strings.Contains(detail, "rq-test-canned")) {
				t.Fatalf("lab_subnet: %s %q", status, detail)
			}
		})
	}
}

func TestDoctorSkipsTheExecCheckWhenTheLabIsDown(t *testing.T) {
	h, _, eng := labDoctor(t)
	eng.Containers = []stack.Container{{Service: "box", State: "exited"}}
	wantCheck(t, h, "lab_exec", "info", "skipped: the lab is down")
	for _, c := range eng.Calls() {
		if c.Method == "Exec" {
			t.Fatalf("ran %+v in a lab that is down", c)
		}
	}
}

func TestDoctorSkipsTheRegistryCheckForAQuestWithNoLocalRegistryImages(t *testing.T) {
	h, _, _ := imageQuest(t, appCompose)
	h.env.Registry = refusedURL(t)
	if code := h.run("doctor", "--json"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stdout.String())
	}
	if _, by := checkIDs(t, h); by["registry"] != nil {
		t.Fatalf("registry: %v", by["registry"])
	}
}

func TestDoctorAcceptsOnlyA200FromTheRegistry(t *testing.T) {
	code, asked := http.StatusOK, ""
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.Method + " " + r.URL.Path
		w.WriteHeader(code)
	}))
	defer registry.Close()
	h, _, _ := imageQuest(t, registryCompose)
	h.env.Registry = registry.URL

	wantCheck(t, h, "registry", "ok", "127.0.0.1:5000 answers")
	if asked != "GET /v2/" {
		t.Fatalf("asked %q", asked)
	}
	code = http.StatusForbidden
	wantCheck(t, h, "registry", "fail", "Is the local registry running? make registry-up")
}

func TestDoctorProbesTheAppImageOrTheBoxImageOfALab(t *testing.T) {
	h, repo, eng := imageQuest(t, appCompose)
	eng.Pulled, eng.Listing = []string{"some-app:1"}, "rq.yml\n"
	wantCheck(t, h, "bind_mount", "ok", "Docker can see "+repo)

	lab, labRepo, labEng := labDoctor(t)
	compose := "services:\n  box:\n    image: some-box:1\n  test:\n    image: some-tester:1\n"
	if err := os.WriteFile(filepath.Join(labRepo, "quests", "fixture-lab", "compose.yml"), []byte(compose), 0o644); err != nil {
		t.Fatal(err)
	}
	labEng.Pulled, labEng.Listing = []string{"some-box:1"}, "rq.yml\n"
	wantCheck(t, lab, "bind_mount", "ok", "Docker can see "+labRepo)
	for _, c := range labEng.Calls() {
		if c.Method == "ListMounted" && (c.Image != "some-box:1" || c.Dir != labRepo) {
			t.Fatalf("probed %+v", c)
		}
	}
}

func TestDoctorSkipsTheProbeWithoutAQuestOrItsImage(t *testing.T) {
	h, _, eng := imageQuest(t, appCompose)
	wantCheck(t, h, "bind_mount", "info", "no Quest yet")
	for _, c := range eng.Calls() {
		if c.Method == "ListMounted" {
			t.Fatalf("probed an image that is not pulled: %+v", c)
		}
	}

	outside := doctorHarness(t, &doctorAPI{reply: goodCatalog()}, goodEngine())
	wantCheck(t, outside, "bind_mount", "info", "no Quest yet")
}

func TestDoctorTreatsAnImageDockerDoesNotKnowAsNotPulled(t *testing.T) {
	fake := stacktest.FakeDocker(t, map[string]stacktest.Reply{
		"info":            {Stdout: "27.0.1\n"},
		"compose_version": {Stdout: "2.29.0\n"},
		"image":           {Stderr: "Error response from daemon: No such image: some-app:1\n", Exit: 1},
	})
	h, _, _ := imageQuest(t, appCompose)
	h.env.Engine = nil
	wantCheck(t, h, "bind_mount", "info", "no Quest yet")
	if runs := dockerCalls(t, fake, "run"); len(runs) != 0 {
		t.Fatalf("ran %q", runs)
	}
}

func TestDoctorRunsTrueInTheBoxOfALabThatIsUp(t *testing.T) {
	h, _, eng := labDoctor(t)
	eng.Containers = []stack.Container{{Service: "box", State: "running", Health: "healthy"}}
	var ran []string
	exit := 0
	eng.ExecFunc = func(container string, o stack.ExecOpts) (int, error) {
		ran = append([]string{container}, o.Cmd...)
		return exit, nil
	}
	wantCheck(t, h, "lab_exec", "ok", "the box answers")
	if !slices.Equal(ran, []string{"quest-box", "true"}) {
		t.Fatalf("ran %q", ran)
	}
	exit = 126
	wantCheck(t, h, "lab_exec", "fail", "The box does not answer docker exec: exit 126. Run rq sandbox reset.")
	if code := h.run("doctor"); code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
}

func TestDoctorChecksALabQuestInOrderAndWritesNothing(t *testing.T) {
	h, repo, _ := labDoctor(t)
	before := listFiles(t, repo)
	h.run("doctor", "--json")
	ids, _ := checkIDs(t, h)
	want := []string{"version", "server", "catalog", "login", "docker", "engine", "compose",
		"resources", "disk", "cgroup", "engine_kind", "bind_mount", "lab_subnet", "lab_exec", "uv", "quest_disk"}
	if !slices.Equal(ids, want) {
		t.Fatalf("ids %v", ids)
	}
	if after := listFiles(t, repo); !slices.Equal(before, after) {
		t.Fatalf("doctor wrote files: %v then %v", before, after)
	}
}

func TestDoctorDoesNotRunTheDockerQuestChecksWhenTheEngineIsUnreachable(t *testing.T) {
	h, _, eng := labDoctor(t)
	eng.VersionErr = &stack.Problem{Kind: stack.EngineUnreachable}
	for _, id := range []string{"bind_mount", "lab_subnet", "lab_exec"} {
		wantCheck(t, h, id, "warn", "Not checked: an earlier Docker check failed.")
	}
}
