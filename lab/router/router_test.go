package router_test

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func dockerfileLines(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile("Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(string(b), "\n")
}

func installedPackages(line string) []string {
	_, rest, ok := strings.Cut(line, "apt-get install")
	if !ok {
		return nil
	}
	rest, _, _ = strings.Cut(rest, "&&")
	var pkgs []string
	for _, w := range strings.Fields(rest) {
		if w != "\\" && !strings.HasPrefix(w, "-") {
			pkgs = append(pkgs, w)
		}
	}
	return pkgs
}

func TestDockerfileIsFromTheBoxAndInstallsOnlyIptables(t *testing.T) {
	var froms []string
	var installs [][]string
	for _, l := range dockerfileLines(t) {
		if base, ok := strings.CutPrefix(l, "FROM "); ok {
			froms = append(froms, base)
		}
		if pkgs := installedPackages(l); pkgs != nil {
			installs = append(installs, pkgs)
		}
	}
	if !slices.Equal(froms, []string{"rq-box:local"}) {
		t.Errorf("FROM lines: %q, want only rq-box:local", froms)
	}
	if len(installs) != 1 || !slices.Equal(installs[0], []string{"iptables"}) {
		t.Errorf("installed packages: %q, want only iptables", installs)
	}
}

func TestDockerfileSelectsTheBackendFromTheCopiedFile(t *testing.T) {
	var copied string
	var selects []string
	for _, l := range dockerfileLines(t) {
		if f := strings.Fields(l); len(f) == 3 && f[0] == "COPY" && f[1] == "backend" {
			copied = f[2]
		}
		if strings.Contains(l, "update-alternatives --set iptables") {
			selects = append(selects, l)
		}
	}
	if copied == "" {
		t.Fatal("the Dockerfile does not copy the backend file")
	}
	if len(selects) != 1 || !strings.Contains(selects[0], "< "+copied) {
		t.Errorf("backend selection %q does not read the copied %s", selects, copied)
	}
}

func TestDockerfileAddsNothingOfItsOwn(t *testing.T) {
	for _, l := range dockerfileLines(t) {
		for _, banned := range []string{"useradd", "adduser", "EXPOSE", "ENTRYPOINT", "CMD", "sshd_config"} {
			if strings.Contains(l, banned) {
				t.Errorf("%q adds %s", l, banned)
			}
		}
	}
}
