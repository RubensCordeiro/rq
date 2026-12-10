package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

const editedCompose = "You edited compose.yml. rq update shows the diff, or use --unsafe."

func manage(t *testing.T, repo string, paths ...string) {
	t.Helper()
	var files []practice.ManifestFile
	for _, p := range paths {
		full := "quests/fixture-hello-counter/" + p
		data, err := os.ReadFile(filepath.Join(repo, full))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		files = append(files, practice.ManifestFile{Path: full, SHA256: hex.EncodeToString(sum[:]), Owner: practice.OwnerManaged})
	}
	if _, err := (practice.Repo{Dir: repo}).AddManaged(files); err != nil {
		t.Fatal(err)
	}
}

func edit(t *testing.T, repo, path string) {
	t.Helper()
	full := filepath.Join(repo, "quests", "fixture-hello-counter", path)
	data, err := os.ReadFile(full)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAnEditedComposeFileMakesTestExitOneAndNameTheFile(t *testing.T) {
	h, repo, eng := testQuest(t)
	testerByStage(t, eng, bothPass())
	manage(t, repo, "compose.yml")
	edit(t, repo, "compose.yml")

	code := h.run("test", "1")

	if code != 1 || !strings.Contains(h.stderr.String(), editedCompose) {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}
	if len(runCalls(eng)) != 0 || len(upCalls(eng)) != 0 {
		t.Errorf("a refused run must start nothing: %+v", eng.Calls())
	}
}

func addFile(t *testing.T, repo, path string) {
	t.Helper()
	full := filepath.Join(repo, "quests", "fixture-hello-counter", path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("as shipped\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestADeletedManagedFileCountsAsModified(t *testing.T) {
	h, repo, eng := testQuest(t)
	testerByStage(t, eng, bothPass())
	addFile(t, repo, "sandbox/seed/app.log")
	manage(t, repo, "compose.yml", "sandbox/seed/app.log")
	if err := os.Remove(filepath.Join(repo, "quests", "fixture-hello-counter", "sandbox", "seed", "app.log")); err != nil {
		t.Fatal(err)
	}

	code := h.run("test", "1")

	if code != 1 || !strings.Contains(h.stderr.String(), "You edited sandbox/seed/app.log.") {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}
}

func TestAnEditedStarterBriefOrNotesFileIsNotChecked(t *testing.T) {
	h, repo, eng := testQuest(t)
	testerByStage(t, eng, bothPass())
	addFile(t, repo, "challenge/briefs/S1.md")
	addFile(t, repo, "challenge/NOTES.md")
	manage(t, repo, "compose.yml", "quest.yml", "challenge/challenge.yml")
	edit(t, repo, "challenge/starter/app.py")
	edit(t, repo, "challenge/briefs/S1.md")
	edit(t, repo, "challenge/NOTES.md")

	if code := h.run("test", "1"); code != 0 {
		t.Fatalf("exit %d:\n%s%s", code, h.stdout.String(), h.stderr.String())
	}
}

func TestWithUnsafeTheRunGoesOnAndTheFileSaysModified(t *testing.T) {
	h, repo, eng := testQuest(t)
	testerByStage(t, eng, bothPass())
	manage(t, repo, "compose.yml")
	edit(t, repo, "compose.yml")

	code := h.run("test", "1", "--unsafe")

	out := h.stdout.String()
	at, stage := strings.Index(out, "integrity: modified (compose.yml)\n"), strings.Index(out, "S1.R1 pass")
	if code != 1 || at < 0 || stage < at {
		t.Fatalf("exit %d:\n%s%s", code, out, h.stderr.String())
	}
	if f := runResults(t, repo); f.Integrity != "modified" || f.Status != results.Fail {
		t.Errorf("integrity %q status %q", f.Integrity, f.Status)
	}
}

const notSent = "This run is not sent: integrity is modified."

func TestAnUnsafeRunIsNotInTheOutboxAndIsNotSent(t *testing.T) {
	for _, extra := range [][]string{nil, {"--no-submit"}} {
		c := newOutboxCase(t)
		c.login()
		manage(t, c.repo, "compose.yml")
		edit(t, c.repo, "compose.yml")

		code := c.test(append([]string{"--unsafe"}, extra...)...)

		if code != 1 || len(c.runFiles()) != 1 {
			t.Fatalf("%v: exit %d runs %v:\n%s", extra, code, c.runFiles(), c.h.stderr.String())
		}
		if len(c.outbox()) != 0 || c.site.count() != 0 {
			t.Errorf("%v: outbox %v requests %d", extra, c.outbox(), c.site.count())
		}
		out := c.h.stdout.String()
		at, stage := strings.Index(out, notSent), strings.Index(out, "S1.R1 pass")
		if at < 0 || stage < at || strings.Contains(out, "Debrief links") {
			t.Errorf("%v: stdout:\n%s", extra, out)
		}
	}
}

func TestSubmitRefusesAModifiedFileByNonceAndByPath(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	manage(t, c.repo, "compose.yml")
	edit(t, c.repo, "compose.yml")
	c.test("--unsafe")
	path := c.runFiles()[0]

	for _, arg := range []string{filepath.Base(filepath.Dir(path)), path} {
		c.h.stderr.Reset()

		code := c.submit(arg)

		if code != 1 || !strings.Contains(c.h.stderr.String(), notSent) {
			t.Errorf("%s: exit %d: %s%s", arg, code, c.h.stdout.String(), c.h.stderr.String())
		}
		if len(c.outbox()) != 0 || c.site.count() != 0 {
			t.Errorf("%s: outbox %v requests %d", arg, c.outbox(), c.site.count())
		}
	}
}

func TestAnUnsafeRunWithNoEditedFileIsStillModifiedAndNotSent(t *testing.T) {
	c := newOutboxCase(t)
	c.login()

	code := c.test("--unsafe")

	if code != 1 || len(c.outbox()) != 0 || c.site.count() != 0 {
		t.Fatalf("exit %d outbox %v requests %d", code, c.outbox(), c.site.count())
	}
	if f := runResults(t, c.repo); f.Integrity != "modified" {
		t.Errorf("integrity %q", f.Integrity)
	}
	if !strings.Contains(c.h.stdout.String(), notSent) {
		t.Errorf("stdout:\n%s", c.h.stdout.String())
	}
}

func TestAnUnsafePassDoesNotCountAsAStagePass(t *testing.T) {
	h, _, eng := testQuest(t)
	testerByStage(t, eng, bothPass())
	h.run("test", "1", "--unsafe")
	h.stdout.Reset()

	h.run("test", "--no-submit")

	if !strings.Contains(h.stdout.String(), "Current Stage: S1\n") {
		t.Errorf("stdout:\n%s%s", h.stdout.String(), h.stderr.String())
	}
}

func TestAnUnsafeExtensionRunFailsEvenWhenItsChecksPass(t *testing.T) {
	h, _, _ := gateQuest(t, gateRuns())

	mustRun(t, h, 1, "test", "X1", "--unsafe")

	if !strings.Contains(h.stdout.String(), "fail: Extension X1") {
		t.Errorf("stdout:\n%s", h.stdout.String())
	}
}

func TestARunTheTesterMarksModifiedIsNotSentEither(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	part := stagePart("S1", results.Fail, failReq("S1.R1", "changed", ""))
	part.Integrity = results.IntegrityModified
	testerReturns(t, c.eng, &part, 1)

	code := c.h.run("test", "1", "--server", c.site.URL)

	if code != 1 || len(c.outbox()) != 0 || c.site.count() != 0 {
		t.Fatalf("exit %d outbox %v requests %d", code, c.outbox(), c.site.count())
	}
	if !strings.Contains(c.h.stdout.String(), notSent) {
		t.Errorf("stdout:\n%s%s", c.h.stdout.String(), c.h.stderr.String())
	}
}

var stackCommands = [][]string{{"sandbox", "up"}, {"start"}, {"reset", "--yes"}, {"sandbox", "reset", "--yes"}}

func editedLab(t *testing.T) (*harness, *stacktest.Fake) {
	t.Helper()
	h, repo, eng := labQuest(t)
	full := filepath.Join(repo, "quests", "fixture-lab", "compose.yml")
	data, err := os.ReadFile(full)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	_, err = (practice.Repo{Dir: repo}).AddManaged([]practice.ManifestFile{
		{Path: "quests/fixture-lab/compose.yml", SHA256: hex.EncodeToString(sum[:]), Owner: practice.OwnerManaged},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	return h, eng
}

func TestSandboxUpStartAndResetRefuseAnEditedFile(t *testing.T) {
	for _, args := range stackCommands {
		h, eng := editedLab(t)

		code := h.run(args...)

		if code != 1 || !strings.Contains(h.stderr.String(), editedCompose) {
			t.Errorf("%v: exit %d:\n%s%s", args, code, h.stdout.String(), h.stderr.String())
		}
		if len(upCalls(eng)) != 0 {
			t.Errorf("%v: a refused command must start nothing: %+v", args, eng.Calls())
		}
	}
}

func TestSandboxUpStartAndResetGoOnWithUnsafe(t *testing.T) {
	for _, args := range stackCommands {
		h, eng := editedLab(t)

		code := h.run(append(args, "--unsafe")...)

		if code != 0 || !strings.Contains(h.stdout.String(), "integrity: modified (compose.yml)\n") {
			t.Errorf("%v: exit %d:\n%s%s", args, code, h.stdout.String(), h.stderr.String())
		}
		if len(upCalls(eng)) == 0 {
			t.Errorf("%v: nothing was started", args)
		}
	}
}

func wantIntegrity(t *testing.T, h *harness, args []string, integrity string, files []any) {
	t.Helper()
	got := h.json()
	if got["integrity"] != integrity || !reflect.DeepEqual(got["modified_files"], files) {
		t.Errorf("%v: integrity %v modified_files %#v, want %s %#v", args, got["integrity"], got["modified_files"], integrity, files)
	}
}

func TestJSONOfTheStackCommandsHasIntegrityAndTheModifiedFiles(t *testing.T) {
	for _, args := range stackCommands {
		for _, extra := range [][]string{{"--json"}, {"--json", "--unsafe"}} {
			h, _ := editedLab(t)
			all := slices.Concat(args, extra)

			h.run(all...)

			wantIntegrity(t, h, all, "modified", []any{"compose.yml"})
		}
		h, _, _ := labQuest(t)
		all := slices.Concat(args, []string{"--json"})

		h.run(all...)

		wantIntegrity(t, h, all, "ok", []any{})
	}
}

func TestJSONOfTestHasIntegrityAndTheModifiedFiles(t *testing.T) {
	h, repo, eng := testQuest(t)
	testerByStage(t, eng, bothPass())
	manage(t, repo, "compose.yml")
	args := []string{"test", "1", "--json", "--no-submit"}

	h.run(args...)
	wantIntegrity(t, h, args, "ok", []any{})

	edit(t, repo, "compose.yml")
	h.stdout.Reset()
	h.run(append(args, "--unsafe")...)
	wantIntegrity(t, h, args, "modified", []any{"compose.yml"})
}

func runFolders(t *testing.T, repo string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(repo, ".rq", "run"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestAfterTheEleventhRunTheOldestFolderIsGoneAndTheNewestIsKept(t *testing.T) {
	h, repo, eng := testQuest(t)
	testerByStage(t, eng, bothPass())
	var made []string
	run := func() {
		mustRun(t, h, 0, "test", "1", "--no-submit")
		for _, name := range runFolders(t, repo) {
			if !slices.Contains(made, name) {
				made = append(made, name)
				at := time.Date(2026, 1, 1, 0, len(made), 0, 0, time.UTC)
				if err := os.Chtimes(filepath.Join(repo, ".rq", "run", name), at, at); err != nil {
					t.Fatal(err)
				}
			}
		}
	}

	for range 11 {
		run()
	}

	got := runFolders(t, repo)
	if len(got) != 10 || slices.Contains(got, made[0]) || !slices.Contains(got, made[10]) {
		t.Errorf("made %v\nleft %v", made, got)
	}
}

func TestPruningKeepsTheRunJustMadeAndLeavesOtherNamesAlone(t *testing.T) {
	h, repo, eng := testQuest(t)
	testerByStage(t, eng, bothPass())
	runs := filepath.Join(repo, ".rq", "run")
	later := time.Now().Add(time.Hour)
	var others []string
	for i := range 10 {
		others = append(others, fmt.Sprintf("%032x", i))
	}
	for _, name := range append([]string{"notes", "ffff"}, others...) {
		dir := filepath.Join(runs, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		at := later
		if !slices.Contains(others, name) {
			at = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
		}
		if err := os.Chtimes(dir, at, at); err != nil {
			t.Fatal(err)
		}
	}

	mustRun(t, h, 0, "test", "1", "--no-submit", "--json")

	got := runFolders(t, repo)
	if len(got) != 12 || !slices.Contains(got, "notes") || !slices.Contains(got, "ffff") ||
		!slices.Contains(got, h.json()["nonce"].(string)) {
		t.Errorf("left %v", got)
	}
}

func TestADeletedQuestOrChallengeFileIsNamedInsteadOfAReadError(t *testing.T) {
	for _, gone := range []string{"quest.yml", "challenge/challenge.yml"} {
		for _, args := range [][]string{{"test", "1"}, {"start"}, {"sandbox", "up"}, {"reset", "--yes"}} {
			h, repo, _ := testQuest(t)
			manage(t, repo, gone)
			if err := os.Remove(filepath.Join(repo, "quests", "fixture-hello-counter", gone)); err != nil {
				t.Fatal(err)
			}

			code := h.run(args...)

			if code != 1 || !strings.Contains(h.stderr.String(), "You edited "+gone+".") {
				t.Errorf("%s %v: exit %d: %s", gone, args, code, h.stderr.String())
			}
		}
	}
}

func TestAModifiedFileCopiedIntoTheOutboxIsNotSentByAFlush(t *testing.T) {
	c := newOutboxCase(t)
	c.login()
	c.test("--unsafe")
	run := c.runFiles()[0]
	nonce := filepath.Base(filepath.Dir(run))
	data, err := os.ReadFile(run)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (practice.Repo{Dir: c.repo}).Enqueue(nonce, data); err != nil {
		t.Fatal(err)
	}
	c.h.stdout.Reset()

	code := c.submit()

	if code != 1 || c.site.count() != 0 || !strings.Contains(c.h.stdout.String(), notSent) {
		t.Fatalf("exit %d requests %d:\n%s%s", code, c.site.count(), c.h.stdout.String(), c.h.stderr.String())
	}
	if len(c.outbox()) != 0 || readString(t, c.rejected(nonce+".reason.txt")) != notSent {
		t.Errorf("outbox %v", c.outbox())
	}
}

const noManifest = "rq cannot check your files: .rq/manifest.json is missing. Restore it with git restore .rq/manifest.json, or use --unsafe."

func TestWithoutAManifestEveryCheckedCommandRefuses(t *testing.T) {
	for _, args := range append([][]string{{"test", "1"}}, stackCommands...) {
		h, repo, eng := labTestQuest(t)
		if err := os.RemoveAll(filepath.Join(repo, ".rq", "manifest.json")); err != nil {
			t.Fatal(err)
		}

		code := h.run(args...)

		if code != 1 || !strings.Contains(h.stderr.String(), noManifest) {
			t.Errorf("%v: exit %d:\n%s%s", args, code, h.stdout.String(), h.stderr.String())
		}
		if len(upCalls(eng)) != 0 || len(runCalls(eng)) != 0 {
			t.Errorf("%v: a refused command must start nothing", args)
		}
	}
}

func TestWithoutAManifestUnsafeGoesOnAsModified(t *testing.T) {
	for _, args := range append([][]string{{"test", "1"}}, stackCommands...) {
		h, repo, eng := labTestQuest(t)
		if err := os.RemoveAll(filepath.Join(repo, ".rq", "manifest.json")); err != nil {
			t.Fatal(err)
		}
		p := labPart("S1", results.Pass, passReq("S1.R1"))
		testerReturns(t, eng, &p, 0)
		all := slices.Concat(args, []string{"--unsafe", "--json"})

		h.run(all...)

		wantIntegrity(t, h, all, "modified", []any{".rq/manifest.json"})
		if len(upCalls(eng)) == 0 && len(runCalls(eng)) == 0 {
			t.Errorf("%v: nothing was started: %s", args, h.stderr.String())
		}
	}
}
