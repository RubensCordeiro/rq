package box_test

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestPackagesAreSortedWithNoDuplicates(t *testing.T) {
	b, err := os.ReadFile("packages.txt")
	if err != nil {
		t.Fatal(err)
	}
	names := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if !slices.IsSorted(names) {
		t.Errorf("packages.txt is not sorted: %q", names)
	}
	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] {
			t.Errorf("%s is listed twice", names[i])
		}
	}
}

func TestDockerfileNamesTheBaseByIndexDigest(t *testing.T) {
	b, err := os.ReadFile("Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	var bases []string
	for _, line := range strings.Split(string(b), "\n") {
		if base, ok := strings.CutPrefix(line, "FROM "); ok {
			bases = append(bases, base)
		}
	}
	want := []string{"debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0"}
	if !slices.Equal(bases, want) {
		t.Errorf("FROM lines: %q, want %q", bases, want)
	}
}
