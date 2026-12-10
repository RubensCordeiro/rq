package rqfiles_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/rqfiles"
)

func runCheck(t *testing.T, env map[string]string, channels string, check func(t *rqkit.T)) (int, results.PartRequirement) {
	t.Helper()
	tt := rqkit.Tester{
		Manifest: []byte("id: demo\nchallenge_version: 1.0.0\nkind: challenge\nchannels: [" + channels + "]\nstages:\n  - id: S1\n"),
		Stages: []rqkit.Stage{{ID: "S1", Title: "One", Requirements: []rqkit.Requirement{
			{ID: "S1.R1", Title: "x", Check: check},
		}}},
	}
	dir := t.TempDir()
	full := map[string]string{"RQ_STAGES": "S1", "RQ_SEED": "a", "RQ_NONCE": "n", "RQ_OUT": dir}
	for k, v := range env {
		full[k] = v
	}
	code := rqkit.Run(tt, full, nil)
	p, err := results.ReadPart(dir)
	if err != nil {
		t.Fatal(err)
	}
	return code, p.Stages[0].Requirements[0]
}

func inRepo(t *testing.T, repo string, check func(t *rqkit.T)) (int, results.PartRequirement) {
	t.Helper()
	return runCheck(t, map[string]string{"RQ_REPO": repo}, "files", check)
}

func write(t *testing.T, root, name, text string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadReturnsAFileFromTheRepo(t *testing.T) {
	repo := t.TempDir()
	write(t, repo, "docs/REPORT.md", "hello\n")
	var got []byte
	code, r := inRepo(t, repo, func(t *rqkit.T) {
		got = rqfiles.Read(t, "docs/REPORT.md")
	})
	if code != 0 || r.Status != results.Pass {
		t.Fatalf("exit %d requirement %+v", code, r)
	}
	if string(got) != "hello\n" {
		t.Fatalf("read %q", got)
	}
}

func expectFail(t *testing.T, code int, r results.PartRequirement, wantCode, wantMessage string) {
	t.Helper()
	if code != 1 || r.Status != results.Fail || r.Code != wantCode {
		t.Fatalf("exit %d requirement %+v", code, r)
	}
	if r.Message != wantMessage {
		t.Fatalf("message %q, want %q", r.Message, wantMessage)
	}
}

func TestReadOfAMissingFileFailsWithFilesMissing(t *testing.T) {
	code, r := inRepo(t, t.TempDir(), func(t *rqkit.T) {
		rqfiles.Read(t, "REPORT.md")
	})
	expectFail(t, code, r, "rq.files.missing", "REPORT.md does not exist")
	if r.Params["file"] != "REPORT.md" {
		t.Fatalf("params %v", r.Params)
	}
}

func TestADotDotOrAbsolutePathFailsWithOutsideRepo(t *testing.T) {
	root := t.TempDir()
	write(t, root, "secret", "s")
	write(t, root, "repo/REPORT.md", "r")
	repo := filepath.Join(root, "repo")
	for _, path := range []string{"../secret", "docs/../REPORT.md", "/etc/passwd"} {
		t.Run(path, func(t *testing.T) {
			code, r := inRepo(t, repo, func(t *rqkit.T) {
				rqfiles.Read(t, path)
			})
			expectFail(t, code, r, "rq.files.outside_repo", path+" points outside the repo")
		})
	}
}

func link(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}

func TestASymlinkToEtcPasswdFailsWithOutsideRepo(t *testing.T) {
	repo := t.TempDir()
	link(t, "/etc/passwd", filepath.Join(repo, "REPORT.md"))
	var got []byte
	code, r := inRepo(t, repo, func(t *rqkit.T) {
		got = rqfiles.Read(t, "REPORT.md")
	})
	expectFail(t, code, r, "rq.files.outside_repo", "REPORT.md points outside the repo")
	if got != nil {
		t.Fatalf("read %q", got)
	}
}

func TestASymlinkThatStaysInsideTheRepoIsFollowed(t *testing.T) {
	repo := t.TempDir()
	write(t, repo, "docs/real.md", "inside")
	link(t, "docs/real.md", filepath.Join(repo, "REPORT.md"))
	viaLink := filepath.Join(t.TempDir(), "repo")
	link(t, repo, viaLink)
	var got []byte
	code, r := inRepo(t, viaLink, func(t *rqkit.T) {
		got = rqfiles.Read(t, "REPORT.md")
	})
	if code != 0 || string(got) != "inside" {
		t.Fatalf("read %q requirement %+v", got, r)
	}
}

const report = `# Report

## Notes

The index helped.

` + "```sh\npsql -c 'select 1'\n```" + `

### Detail

more

## Next

nothing
`

func section(t *testing.T, markdown, heading string) rqfiles.Section {
	t.Helper()
	repo := t.TempDir()
	write(t, repo, "REPORT.md", markdown)
	var got rqfiles.Section
	code, r := inRepo(t, repo, func(t *rqkit.T) {
		got = rqfiles.Markdown(t, "REPORT.md").Section(heading)
	})
	if code != 0 {
		t.Fatalf("exit %d requirement %+v", code, r)
	}
	return got
}

func TestSectionReturnsItsTextAndCodeBlocksAndStopsAtTheNextSameLevelHeading(t *testing.T) {
	got := section(t, report, "Notes")
	want := rqfiles.Section{
		Heading:    "Notes",
		Text:       "The index helped.\n\n```sh\npsql -c 'select 1'\n```\n\n### Detail\n\nmore",
		CodeBlocks: []string{"psql -c 'select 1'"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
}

func TestSectionStopsAtAHigherLevelHeading(t *testing.T) {
	got := section(t, "### Deep ###\r\ntext\r\n# Top\r\nother\r\n", "Deep")
	if got.Text != "text" {
		t.Fatalf("got %#v", got)
	}
}

func TestAHeadingInsideAFencedBlockIsIgnored(t *testing.T) {
	markdown := "~~~~\n## Notes\nfake\n~~~~\n\n## Notes\n\n````md\n# not a heading\n```\n## nor this\n```\n````\n\n  ```sh\n  # a comment\n    indented\n  ```\nafter\n## Next\n"
	got := section(t, markdown, "Notes")
	wantBlocks := []string{"# not a heading\n```\n## nor this\n```", "# a comment\n  indented"}
	if !reflect.DeepEqual(got.CodeBlocks, wantBlocks) {
		t.Fatalf("blocks %#v", got.CodeBlocks)
	}
	if !strings.HasPrefix(got.Text, "````md\n") || !strings.HasSuffix(got.Text, "after") {
		t.Fatalf("text %q", got.Text)
	}
}

func TestAMissingSectionFailsWithSectionMissing(t *testing.T) {
	repo := t.TempDir()
	write(t, repo, "REPORT.md", "# Report\n\n```\n## Notes\n```\n")
	code, r := inRepo(t, repo, func(t *rqkit.T) {
		rqfiles.Markdown(t, "REPORT.md").Section("Notes")
	})
	expectFail(t, code, r, "rq.files.section_missing", `REPORT.md has no section "Notes"`)
	if r.Params["file"] != "REPORT.md" || r.Params["section"] != "Notes" {
		t.Fatalf("params %v", r.Params)
	}
}

func TestHasReturnsABoolAndFailsNothing(t *testing.T) {
	repo := t.TempDir()
	write(t, repo, "REPORT.md", "## Notes\n\n```\n## Fenced\n```\n")
	var notes, fenced, missing bool
	code, r := inRepo(t, repo, func(t *rqkit.T) {
		d := rqfiles.Markdown(t, "REPORT.md")
		notes, fenced, missing = d.Has("Notes"), d.Has("Fenced"), d.Has("Missing")
	})
	if code != 0 {
		t.Fatalf("exit %d requirement %+v", code, r)
	}
	if !notes || fenced || missing {
		t.Fatalf("notes %v fenced %v missing %v", notes, fenced, missing)
	}
}

func TestWriteDataWritesTheFileUnderRQData(t *testing.T) {
	data := t.TempDir()
	code, r := runCheck(t, map[string]string{"RQ_DATA": data}, "files", func(t *rqkit.T) {
		rqfiles.WriteData(t, "seed.json", []byte("{}"))
	})
	if code != 0 {
		t.Fatalf("exit %d requirement %+v", code, r)
	}
	if got, err := os.ReadFile(filepath.Join(data, "seed.json")); err != nil || string(got) != "{}" {
		t.Fatalf("read %q %v", got, err)
	}
}

func expectPanic(t *testing.T, code int, r results.PartRequirement) {
	t.Helper()
	if code != 2 || r.Status != results.Error || r.Code != "rq.error.tester_panic" {
		t.Fatalf("exit %d requirement %+v", code, r)
	}
}

func TestWriteDataRefusesANameWithASeparatorOrDotDot(t *testing.T) {
	for _, name := range []string{"sub/seed.json", `sub\seed.json`, "../seed.json", "..", "/seed.json"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			data := filepath.Join(root, "data")
			write(t, data, "sub/keep", "")
			code, r := runCheck(t, map[string]string{"RQ_DATA": data}, "files", func(t *rqkit.T) {
				rqfiles.WriteData(t, name, []byte("x"))
			})
			expectPanic(t, code, r)
			for _, path := range []string{filepath.Join(root, "seed.json"), filepath.Join(data, "sub", "seed.json"), filepath.Join(data, "seed.json")} {
				if _, err := os.Stat(path); err == nil {
					t.Fatalf("%s was written", path)
				}
			}
		})
	}
}

func TestWriteDataWithRQDataUnsetEndsTheRunAsError(t *testing.T) {
	t.Chdir(t.TempDir())
	code, r := runCheck(t, nil, "files", func(t *rqkit.T) {
		rqfiles.WriteData(t, "seed.json", []byte("x"))
	})
	expectPanic(t, code, r)
	if _, err := os.Stat("seed.json"); err == nil {
		t.Fatal("seed.json was written to the working folder")
	}
}

func TestWriteDataDoesNotFollowASymlinkOutOfTheDataFolder(t *testing.T) {
	root := t.TempDir()
	write(t, root, "outside", "untouched")
	data := filepath.Join(root, "data")
	write(t, data, "keep", "")
	link(t, filepath.Join(root, "outside"), filepath.Join(data, "seed.json"))
	code, r := runCheck(t, map[string]string{"RQ_DATA": data}, "files", func(t *rqkit.T) {
		rqfiles.WriteData(t, "seed.json", []byte("x"))
	})
	expectPanic(t, code, r)
	if got, _ := os.ReadFile(filepath.Join(root, "outside")); string(got) != "untouched" {
		t.Fatalf("the file outside was changed to %q", got)
	}
}

func TestGlobReturnsSortedRelativePaths(t *testing.T) {
	repo := t.TempDir()
	for _, name := range []string{"a/2.sql", "a/1.sql", "a-b/3.sql", "a/note.txt"} {
		write(t, repo, name, "")
	}
	var got, none []string
	code, r := inRepo(t, repo, func(t *rqkit.T) {
		got = rqfiles.Glob(t, "*/*.sql")
		none = rqfiles.Glob(t, "*.go")
	})
	if code != 0 {
		t.Fatalf("exit %d requirement %+v", code, r)
	}
	if want := []string{"a-b/3.sql", "a/1.sql", "a/2.sql"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if len(none) != 0 {
		t.Fatalf("got %v", none)
	}
}

func TestGlobThatReachesOutsideTheRepoFailsWithOutsideRepo(t *testing.T) {
	root := t.TempDir()
	write(t, root, "secret.sql", "")
	repo := filepath.Join(root, "repo")
	write(t, repo, "keep", "")
	link(t, root, filepath.Join(repo, "out"))
	for pattern, file := range map[string]string{"../*.sql": "../*.sql", "out/*.sql": "out/secret.sql"} {
		t.Run(pattern, func(t *testing.T) {
			code, r := inRepo(t, repo, func(t *rqkit.T) {
				rqfiles.Glob(t, pattern)
			})
			expectFail(t, code, r, "rq.files.outside_repo", file+" points outside the repo")
		})
	}
}

func TestExistsSaysWhetherThePathIsInTheRepo(t *testing.T) {
	repo := t.TempDir()
	write(t, repo, "docs/REPORT.md", "")
	var file, folder, missing bool
	code, r := inRepo(t, repo, func(t *rqkit.T) {
		file, folder, missing = rqfiles.Exists(t, "docs/REPORT.md"), rqfiles.Exists(t, "docs"), rqfiles.Exists(t, "NOTES.md")
	})
	if code != 0 {
		t.Fatalf("exit %d requirement %+v", code, r)
	}
	if !file || !folder || missing {
		t.Fatalf("file %v folder %v missing %v", file, folder, missing)
	}
}

func TestExistsOnASymlinkOutOfTheRepoFailsWithOutsideRepo(t *testing.T) {
	repo := t.TempDir()
	link(t, "/etc/passwd", filepath.Join(repo, "REPORT.md"))
	code, r := inRepo(t, repo, func(t *rqkit.T) {
		rqfiles.Exists(t, "REPORT.md")
	})
	expectFail(t, code, r, "rq.files.outside_repo", "REPORT.md points outside the repo")
}

func TestEveryCallNeedsTheFilesChannel(t *testing.T) {
	repo := t.TempDir()
	write(t, repo, "REPORT.md", "# R\n")
	data := t.TempDir()
	calls := map[string]func(t *rqkit.T){
		"Read":      func(t *rqkit.T) { rqfiles.Read(t, "REPORT.md") },
		"Exists":    func(t *rqkit.T) { rqfiles.Exists(t, "REPORT.md") },
		"Glob":      func(t *rqkit.T) { rqfiles.Glob(t, "*.md") },
		"Markdown":  func(t *rqkit.T) { rqfiles.Markdown(t, "REPORT.md") },
		"WriteData": func(t *rqkit.T) { rqfiles.WriteData(t, "seed", nil) },
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			code, r := runCheck(t, map[string]string{"RQ_REPO": repo, "RQ_DATA": data}, "http", call)
			if code != 2 || r.Status != results.Error || r.Code != "rq.error.channel_undeclared" || r.Params["channel"] != "files" {
				t.Fatalf("exit %d requirement %+v", code, r)
			}
		})
	}
}

func TestReadingWithRQRepoUnsetEndsTheRunAsError(t *testing.T) {
	t.Chdir(t.TempDir())
	write(t, ".", "REPORT.md", "the Tester's own file")
	code, r := runCheck(t, nil, "files", func(t *rqkit.T) {
		rqfiles.Read(t, "REPORT.md")
	})
	expectPanic(t, code, r)
}

func TestALongPathIsCutSoTheFailureStillReachesThePlayer(t *testing.T) {
	path := strings.Repeat("d/", 40) + "REPORT.md"
	code, r := inRepo(t, t.TempDir(), func(t *rqkit.T) {
		rqfiles.Read(t, path)
	})
	expectFail(t, code, r, "rq.files.missing", "..."+path[len(path)-61:]+" does not exist")
}

func TestReadingAFIFOFailsAtOnceBecauseItIsNotARegularFile(t *testing.T) {
	repo := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(repo, "REPORT.md"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, r := inRepo(t, repo, func(t *rqkit.T) {
		rqfiles.Read(t, "REPORT.md")
	})
	expectFail(t, code, r, "rq.files.not_a_file", "REPORT.md is not a regular file")
}

func sparse(t *testing.T, repo, name string, size int64) {
	t.Helper()
	write(t, repo, name, "")
	if err := os.Truncate(filepath.Join(repo, name), size); err != nil {
		t.Fatal(err)
	}
}

func TestAFileOverFourMegabytesFailsAsTooLarge(t *testing.T) {
	for name, read := range map[string]func(t *rqkit.T){
		"Read just over":     func(t *rqkit.T) { rqfiles.Read(t, "big") },
		"Markdown just over": func(t *rqkit.T) { rqfiles.Markdown(t, "big") },
		"Read huge":          func(t *rqkit.T) { rqfiles.Read(t, "huge") },
	} {
		t.Run(name, func(t *testing.T) {
			repo := t.TempDir()
			sparse(t, repo, "big", 4<<20+1)
			sparse(t, repo, "huge", 1<<40)
			code, r := inRepo(t, repo, read)
			file := "big"
			if name == "Read huge" {
				file = "huge"
			}
			expectFail(t, code, r, "rq.files.too_large", file+" is larger than 4 MB")
		})
	}
}

func TestAFileOfExactlyFourMegabytesIsRead(t *testing.T) {
	repo := t.TempDir()
	sparse(t, repo, "big", 4<<20)
	var n int
	code, r := inRepo(t, repo, func(t *rqkit.T) {
		n = len(rqfiles.Read(t, "big"))
	})
	if code != 0 || n != 4<<20 {
		t.Fatalf("read %d bytes, requirement %+v", n, r)
	}
}

func TestAByteOrderMarkDoesNotHideTheFirstHeading(t *testing.T) {
	got := section(t, "\xef\xbb\xbf## Notes\ntext\n", "Notes")
	if got.Text != "text" {
		t.Fatalf("got %#v", got)
	}
}

func TestControlCharactersInAFileNameAreLeftOutOfTheMessage(t *testing.T) {
	code, r := inRepo(t, t.TempDir(), func(t *rqkit.T) {
		rqfiles.Read(t, "a\x1b[31m\r\nS1.R1 pass\x7f.md")
	})
	expectFail(t, code, r, "rq.files.missing", "a[31mS1.R1 pass.md does not exist")
}
