package fixturetest_test

import (
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The rules of tools/build-kit, which lives in the content repo and cannot be imported here.
func kitFiles(t *testing.T, lang string) []string { return kitFilesOf(t, labDir, lang) }

func kitFilesOf(t *testing.T, dir, lang string) []string {
	t.Helper()
	starter := "challenge/starters/" + lang + "/"
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		under := func(dir string) bool { return strings.HasPrefix(rel, dir+"/") }
		switch {
		case d.Name() == ".DS_Store", under("var"), rel == "expected.yml", under("challenge/solutions"),
			rel == "challenge/starter",
			under("challenge/tester") && rel != "challenge/tester/messages.en.json":
		case under("challenge/starters"):
			if name, ok := strings.CutPrefix(rel, starter); ok {
				files = append(files, "challenge/starter/"+name)
			}
		default:
			files = append(files, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(files)
	return files
}

func TestFixtureLabKitListsNoSolutionTesterSourceOrExpectedFile(t *testing.T) {
	want := []string{
		"challenge/SPEC.md",
		"challenge/briefs/S1.md",
		"challenge/briefs/S2.md",
		"challenge/briefs/S3.md",
		"challenge/briefs/S4.md",
		"challenge/briefs/S5.md",
		"challenge/challenge.yml",
		"challenge/starter/logsum",
		"challenge/tester/messages.en.json",
		"compose.yml",
		"lab/peers/datasrv/Dockerfile",
		"quest.yml",
		"sandbox/no-key/tester.pub",
		"sandbox/seed/app.log",
		"sandbox/seed/setup.sh",
		"versions.yml",
	}
	if got := kitFiles(t, "python-fastapi"); !slices.Equal(got, want) {
		t.Errorf("the kit:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
