package fixturetest_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFixtureLabEverySolutionIsExecutableAndHasNoCommentButTheShebang(t *testing.T) {
	solutionsAreExecutableWithoutComments(t, labDir, 10)
}

func solutionsAreExecutableWithoutComments(t *testing.T, dir string, want int) {
	t.Helper()
	found := 0
	err := filepath.WalkDir(filepath.Join(dir, "challenge", "solutions"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		found++
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode().Perm()&0o111 == 0 {
			t.Errorf("%s is not executable", path)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		lines := strings.Split(string(b), "\n")
		if !strings.HasPrefix(lines[0], "#!") {
			t.Errorf("%s does not start with #!", path)
		}
		for i, line := range lines[1:] {
			if strings.HasPrefix(strings.TrimSpace(line), "#") {
				t.Errorf("%s:%d is a comment: %s", path, i+2, line)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found != want {
		t.Errorf("found %d files, want %d", found, want)
	}
}
