package main

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit/results"
)

const noBriefForS1 = "No Brief for S1 yet. Write challenge/briefs/S1.md first, or carry on.\n"

func writeBrief(t *testing.T, repo, stage, body string) {
	t.Helper()
	path := filepath.Join(repo, "quests", "fixture-hello-counter", "challenge", "briefs", stage+".md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func firstCopy(repo, stage string) string {
	return filepath.Join(repo, ".rq", "briefs", "fixture-hello-counter", stage+".first.md")
}

func TestTheFirstRunCopiesTheBriefAndARunAfterAnEditLeavesTheCopyAlone(t *testing.T) {
	h, repo, eng := testQuest(t)
	testerByStage(t, eng, bothPass())
	writeBrief(t, repo, "S1", "first words\n")

	if code := h.run("test", "1", "--no-submit"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}
	if got := read(t, firstCopy(repo, "S1")); got != "first words\n" {
		t.Fatalf("copy = %q", got)
	}

	writeBrief(t, repo, "S1", "better words\n")
	if code := h.run("test", "1", "--no-submit"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}
	if got := read(t, firstCopy(repo, "S1")); got != "first words\n" {
		t.Fatalf("copy after the edit = %q", got)
	}
}

func TestAMissingBriefPrintsTheLineOnceAndTheExitCodeIsUnchanged(t *testing.T) {
	failing := stagePart("S1", results.Fail, failReq("S1.R1", "GET /health returned 404, expected 200", ""))
	passing := stagePart("S1", results.Pass, passReq("S1.R1"))
	for want, run := range map[int]stageRun{0: {&passing, 0}, 1: {&failing, 1}} {
		h, repo, eng := testQuest(t)
		testerByStage(t, eng, map[string]stageRun{"S1": run})

		code := h.run("test", "1", "--no-submit")

		out := h.stdout.String()
		if code != want || strings.Count(out, noBriefForS1) != 1 {
			t.Errorf("exit %d, want %d:\n%s%s", code, want, out, h.stderr.String())
		}
		if _, err := os.Stat(firstCopy(repo, "S1")); err == nil {
			t.Error("there is no Brief to copy")
		}
	}
}

func startedFromKit(t *testing.T) (*harness, string) {
	t.Helper()
	site := newQuestSite(t)
	archive, kit := buildKit(t, map[string]string{
		"compose.yml":              "services: {}\n",
		"quest.yml":                noServices,
		"versions.yml":             "images: {}\n",
		"challenge/challenge.yml":  challengeYML,
		"challenge/starter/app.py": "print(1)\n",
		"challenge/briefs/S1.md":   "## What\n",
	})
	site.archive = archive
	site.cat.Entries[0].Kits["python-fastapi"] = kit
	h, repo := questHarness(t, site)
	eng := goodEngine()
	testerByStage(t, eng, bothPass())
	h.env.Engine = eng
	if code := h.run("quest", "start", "fixture/hello-counter"); code != 0 {
		t.Fatalf("quest start: exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}
	return h, repo
}

func TestABriefStillEqualToTheTemplatePrintsTheLine(t *testing.T) {
	h, repo := startedFromKit(t)
	var state struct {
		Quests map[string]struct {
			BriefsWritten map[string]string `json:"briefs_written"`
		} `json:"quests"`
	}
	if err := json.Unmarshal([]byte(read(t, filepath.Join(repo, ".rq", "state.json"))), &state); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"S1": "39f050bcbd7c6aea56adaa1b163ef0fef7824ec7a17e368e63af33c4c6e6a0d6"}
	if got := state.Quests["fixture/hello-counter"].BriefsWritten; !maps.Equal(got, want) {
		t.Errorf("briefs_written = %v, want %v", got, want)
	}

	code := h.run("test", "1", "--no-submit")

	if out := h.stdout.String(); code != 0 || strings.Count(out, noBriefForS1) != 1 {
		t.Fatalf("exit %d:\n%s%s", code, out, h.stderr.String())
	}
	if got := read(t, firstCopy(repo, "S1")); got != "## What\n" {
		t.Errorf("the template is kept as the first copy, got %q", got)
	}
}

func TestAWrittenBriefPrintsNoLine(t *testing.T) {
	h, repo := startedFromKit(t)
	writeBrief(t, repo, "S1", "## What\n\nA logsum command.\n")

	code := h.run("test", "1", "--no-submit")

	if out := h.stdout.String(); code != 0 || strings.Contains(out, "No Brief") {
		t.Fatalf("exit %d:\n%s%s", code, out, h.stderr.String())
	}
}

const debriefReply = `{"attempt_id":1,"duplicate":false,"status":"partial","quest":{"id":"fixture/hello-counter","state":"in_progress"},"xp":{"awarded":0,"total":0},"stages_passed":["S1","S2"],
"debriefs":[{"stage":"S1","url":"/challenges/fixture/hello-counter/debrief/S1","new":false},{"stage":"S2","url":"/challenges/fixture/hello-counter/debrief/S2","new":true}]}`

func TestANewDebriefEntryPrintsItsLink(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	c.site.respond = func(int, []byte) (int, string) { return 200, debriefReply }

	code := c.test()

	out := c.h.stdout.String()
	want := "Debrief for S2: " + c.site.URL + "/challenges/fixture/hello-counter/debrief/S2\n"
	if code != 0 || !strings.Contains(out, want) || strings.Count(out, "Debrief for") != 1 || strings.Contains(out, "Debrief links arrive") {
		t.Fatalf("exit %d:\n%s%s", code, out, c.h.stderr.String())
	}
}

const debriefsLater = "Debrief links arrive when the result is sent.\n"

func TestAQueuedRunSaysTheDebriefLinksArriveLater(t *testing.T) {
	for name, setup := range map[string]func(outboxCase) []string{
		"offline": func(c outboxCase) []string {
			c.login()
			c.site.Close()
			return nil
		},
		"not logged in": func(outboxCase) []string { return nil },
		"--no-submit": func(c outboxCase) []string {
			c.login()
			return []string{"--no-submit"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := newOutboxCase(t)
			args := setup(c)

			code := c.test(args...)

			if out := c.h.stdout.String(); code != 0 || strings.Count(out, debriefsLater) != 1 {
				t.Fatalf("exit %d:\n%s%s", code, out, c.h.stderr.String())
			}
		})
	}
}

func TestGitDoesNotIgnoreTheBriefsFolderOfANewPracticeRepo(t *testing.T) {
	h := initHarness(t)
	dir := filepath.Join(h.env.Cwd, "practice")
	if code := h.run("init", dir); code != 0 {
		t.Fatalf("exit %d:\n%s", code, h.stderr.String())
	}

	err := exec.Command("git", "-C", dir, "check-ignore", "-q", ".rq/briefs/fixture-lab/S1.first.md").Run()

	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("git check-ignore should exit 1 (not ignored), got %v", err)
	}
}

func TestJSONListsTheNewDebriefURLsAndTheStagesWithNoBrief(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	c.site.respond = func(int, []byte) (int, string) { return 200, debriefReply }
	writeBrief(t, c.repo, "S1", "## What\n\nA counter.\n")

	if code := c.test("--json"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, c.h.stdout.String(), c.h.stderr.String())
	}

	out := c.h.json()
	if want := []any{c.site.URL + "/challenges/fixture/hello-counter/debrief/S2"}; !reflect.DeepEqual(out["debriefs"], want) {
		t.Errorf("debriefs = %v, want %v", out["debriefs"], want)
	}
	if want := []any{"S2"}; !reflect.DeepEqual(out["brief_missing"], want) {
		t.Errorf("brief_missing = %v, want %v", out["brief_missing"], want)
	}
}

func TestJSONHasEmptyListsWhenNothingIsSentAndNoBriefIsMissing(t *testing.T) {
	c := newOutboxCase(t)
	writeBrief(t, c.repo, "S1", "## What\n\nA counter.\n")
	writeBrief(t, c.repo, "S2", "## What\n\nIt counts.\n")

	c.test("--no-submit", "--json")

	out := c.h.json()
	for _, key := range []string{"debriefs", "brief_missing"} {
		if !reflect.DeepEqual(out[key], []any{}) {
			t.Errorf("%s = %v, want []", key, out[key])
		}
	}
}

func debriefLinks(t *testing.T, entries ...map[string]any) (outboxCase, []any) {
	t.Helper()
	reply, err := json.Marshal(map[string]any{"status": "partial", "debriefs": entries})
	if err != nil {
		t.Fatal(err)
	}
	c := newOutboxCase(t)
	c.login()
	c.site.respond = func(int, []byte) (int, string) { return 200, string(reply) }
	if code := c.test("--json"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, c.h.stdout.String(), c.h.stderr.String())
	}
	links, _ := c.h.json()["debriefs"].([]any)
	return c, links
}

func debrief(stage, url string) map[string]any {
	return map[string]any{"stage": stage, "url": url, "new": true}
}

func TestADebriefURLThatIsNotAPathOnTheSiteIsSkipped(t *testing.T) {
	c, links := debriefLinks(t,
		debrief("S1", "@evil.example/x"),
		debrief("S1", ".evil.test/x"),
		debrief("S1", ":80@evil.test/x"),
		debrief("S1", "//evil.test/x"),
		debrief("S1", "https://evil.test/x"),
		debrief("S1", ""),
		debrief("S2", "/debrief/S2"),
	)

	if want := []any{c.site.URL + "/debrief/S2"}; !reflect.DeepEqual(links, want) {
		t.Errorf("debriefs = %v, want %v", links, want)
	}
}

func TestADebriefWithControlCharactersOrABadStageIsSkipped(t *testing.T) {
	c, links := debriefLinks(t,
		debrief("S1", "/debrief/\x1b[2J"),
		debrief("S1", "/debrief/\nQuest cleared. 999 XP."),
		debrief("S1", "/debrief/\u009b2J"),
		debrief("S1\x1b[2J", "/debrief/S1"),
		debrief("S1\n", "/debrief/S1"),
		debrief("X1", "/debrief/X1"),
		debrief("everything", "/debrief/S1"),
		debrief("", "/debrief/S1"),
		debrief("S12", "/debrief/S12"),
	)

	if want := []any{c.site.URL + "/debrief/S12"}; !reflect.DeepEqual(links, want) {
		t.Errorf("debriefs = %q, want %q", links, want)
	}
}

func briefPathOf(repo, stage string) string {
	return filepath.Join(repo, "quests", "fixture-hello-counter", "challenge", "briefs", stage+".md")
}

func TestABriefThatCannotBeReadOrCopiedWarnsAndTheRunCarriesOn(t *testing.T) {
	for name, breakIt := range map[string]func(t *testing.T, repo string){
		"read": func(t *testing.T, repo string) {
			if err := os.MkdirAll(briefPathOf(repo, "S1"), 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"copy": func(t *testing.T, repo string) {
			writeBrief(t, repo, "S1", "## What\n\nA counter.\n")
			if err := os.WriteFile(filepath.Join(repo, ".rq", "briefs"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, repo, eng := testQuest(t)
			testerByStage(t, eng, bothPass())
			breakIt(t, repo)

			code := h.run("test", "1", "--no-submit")

			out, errOut := h.stdout.String(), h.stderr.String()
			if code != 0 || !strings.Contains(out, "S1.R1 pass\n") || !strings.Contains(errOut, "Warning: cannot keep the first Brief of S1") {
				t.Fatalf("exit %d:\n%s%s", code, out, errOut)
			}
		})
	}
}

func TestOnlyARegularBriefFileInsideTheRepoIsCopied(t *testing.T) {
	symlink := func(t *testing.T, target, link string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	secretIn := func(t *testing.T, dir string) string {
		t.Helper()
		path := filepath.Join(dir, "S1.md")
		if err := os.WriteFile(path, []byte("SECRET\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for name, plant := range map[string]func(t *testing.T, repo string){
		"a link to a file outside the repo": func(t *testing.T, repo string) {
			symlink(t, secretIn(t, t.TempDir()), briefPathOf(repo, "S1"))
		},
		"a link to a file inside the repo": func(t *testing.T, repo string) {
			symlink(t, secretIn(t, repo), briefPathOf(repo, "S1"))
		},
		"a briefs folder that leads outside the repo": func(t *testing.T, repo string) {
			outside := t.TempDir()
			secretIn(t, outside)
			symlink(t, outside, filepath.Dir(briefPathOf(repo, "S1")))
		},
		"a briefs folder that leads outside the repo by a relative link": func(t *testing.T, repo string) {
			outside := t.TempDir()
			secretIn(t, outside)
			briefs := filepath.Dir(briefPathOf(repo, "S1"))
			real, err := filepath.EvalSymlinks(filepath.Dir(filepath.Dir(briefs)))
			if err != nil {
				t.Fatal(err)
			}
			if outside, err = filepath.EvalSymlinks(outside); err != nil {
				t.Fatal(err)
			}
			rel, err := filepath.Rel(filepath.Join(real, "challenge"), outside)
			if err != nil {
				t.Fatal(err)
			}
			symlink(t, rel, briefs)
		},
		"a file over 64 KB": func(t *testing.T, repo string) {
			writeBrief(t, repo, "S1", strings.Repeat("x", 64<<10+1))
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, repo, eng := testQuest(t)
			testerByStage(t, eng, bothPass())
			plant(t, repo)

			code := h.run("test", "1", "--no-submit")

			if code != 0 || !strings.Contains(h.stderr.String(), "Warning: cannot keep the first Brief of S1") {
				t.Errorf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
			}
			if _, err := os.Lstat(firstCopy(repo, "S1")); err == nil {
				t.Error("it was copied")
			}
		})
	}
}

func TestABriefOfExactly64KBIsCopied(t *testing.T) {
	h, repo, eng := testQuest(t)
	testerByStage(t, eng, bothPass())
	writeBrief(t, repo, "S1", strings.Repeat("x", 64<<10))

	h.run("test", "1", "--no-submit")

	if got := read(t, firstCopy(repo, "S1")); len(got) != 64<<10 {
		t.Errorf("copy is %d bytes", len(got))
	}
}
