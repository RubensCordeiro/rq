package ci

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const root = "../.."

func read(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func copyInto(t *testing.T, dst string, rels ...string) {
	t.Helper()
	for _, rel := range rels {
		out := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(out, []byte(read(t, rel)), info.Mode()); err != nil {
			t.Fatal(err)
		}
	}
}

func fakeArchive(t *testing.T, name string) []byte {
	t.Helper()
	var buf strings.Builder
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	body := "#!/bin/sh\necho fake-linter\n"
	if err := tw.WriteHeader(&tar.Header{Name: name + "/golangci-lint", Mode: 0o755, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return []byte(buf.String())
}

type installEnv struct {
	repo, cache string
	url         string
	hits        *int
}

func newInstallEnv(t *testing.T, sumOf func(archive []byte) string) installEnv {
	t.Helper()
	version := strings.TrimSpace(read(t, "scripts/golangci-lint.version"))
	dir := "golangci-lint-" + version + "-linux-amd64"
	archive := fakeArchive(t, dir)
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path == "/"+dir+".tar.gz" {
			_, _ = w.Write(archive)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	repo := t.TempDir()
	copyInto(t, repo, "scripts/install-golangci-lint.sh", "scripts/golangci-lint.version")
	sums := sumOf(archive) + "  " + dir + ".tar.gz\n"
	if err := os.WriteFile(filepath.Join(repo, "scripts/golangci-lint.sums"), []byte(sums), 0o644); err != nil {
		t.Fatal(err)
	}
	return installEnv{repo: repo, cache: t.TempDir(), url: srv.URL, hits: &hits}
}

func (e installEnv) install(t *testing.T) (string, error) {
	t.Helper()
	cmd := exec.Command("bash", filepath.Join(e.repo, "scripts/install-golangci-lint.sh"))
	cmd.Env = append(os.Environ(), "XDG_CACHE_HOME="+e.cache, "RQ_UNAME_S=Linux", "RQ_UNAME_M=x86_64", "RQ_LINT_BASE_URL="+e.url)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func cachedFiles(t *testing.T, cache string) []string {
	t.Helper()
	var files []string
	_ = filepath.Walk(cache, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			files = append(files, p)
		}
		return nil
	})
	return files
}

func TestInstallerRefusesAnArchiveWhoseChecksumDiffersFromTheSumsFile(t *testing.T) {
	e := newInstallEnv(t, func([]byte) string { return strings.Repeat("0", 64) })
	out, err := e.install(t)
	if err == nil || !strings.Contains(out, "checksum mismatch") {
		t.Fatalf("want a refusal, got err=%v out=%q", err, out)
	}
	if files := cachedFiles(t, e.cache); len(files) != 0 {
		t.Fatalf("nothing should be installed, found %v", files)
	}
}

func TestInstallerInstallsAMatchingArchiveAndASecondRunDoesNothing(t *testing.T) {
	e := newInstallEnv(t, func(a []byte) string {
		sum := sha256.Sum256(a)
		return hex.EncodeToString(sum[:])
	})
	if out, err := e.install(t); err != nil || !strings.Contains(out, "installed") {
		t.Fatalf("first install: err=%v out=%q", err, out)
	}
	hitsAfterFirst := *e.hits
	before := cachedFiles(t, e.cache)
	out, err := e.install(t)
	if err != nil || !strings.Contains(out, "already installed") {
		t.Fatalf("second install: err=%v out=%q", err, out)
	}
	if *e.hits != hitsAfterFirst || strings.Join(cachedFiles(t, e.cache), ",") != strings.Join(before, ",") || len(before) != 1 {
		t.Fatalf("second run changed things: hits %d->%d files %v", hitsAfterFirst, *e.hits, before)
	}
}

func TestMakeCheckStopsWithTheInstallHintWhenTheLinterIsMissing(t *testing.T) {
	repo := t.TempDir()
	copyInto(t, repo, "Makefile", "scripts/lint-go.sh", "scripts/golangci-lint.version")
	bin := t.TempDir()
	log := filepath.Join(t.TempDir(), "go.log")
	fakeGo := "#!/bin/sh\necho \"$1\" >> " + log + "\n"
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(fakeGo), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("make", "check", "MODULES=.")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "XDG_CACHE_HOME="+t.TempDir())
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "lint: run make install-golangci-lint") {
		t.Fatalf("want the install hint, got err=%v out=%q", err, out)
	}
	ran, _ := os.ReadFile(log)
	if string(ran) != "vet\n" {
		t.Fatalf("go should run vet only, ran %q", ran)
	}
}

func workflows(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(root, ".github/workflows/*.yml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no workflow files found: %v", err)
	}
	out := map[string]string{}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(f)] = string(data)
	}
	return out
}

var (
	usesLine     = regexp.MustCompile(`(?m)^\s*-?\s*uses:\s*(\S+)`)
	jobHeader    = regexp.MustCompile(`^  ([A-Za-z0-9_-]+):\s*$`)
	pinnedAction = regexp.MustCompile(`^actions/[A-Za-z0-9._-]+(/[A-Za-z0-9._/-]+)?@[0-9a-f]{40}$`)
)

func TestEveryUsesLineIsAFullShaPinOnAnActionsRepo(t *testing.T) {
	for name, text := range workflows(t) {
		matches := usesLine.FindAllStringSubmatch(text, -1)
		if len(matches) == 0 {
			t.Errorf("%s: no uses lines found", name)
		}
		for _, m := range matches {
			if !pinnedAction.MatchString(m[1]) {
				t.Errorf("%s: %q is not a 40-hex pin on an actions/ repo", name, m[1])
			}
		}
	}
}

func jobBlocks(text string) map[string]string {
	jobs := map[string]string{}
	_, after, ok := strings.Cut(text, "\njobs:\n")
	if !ok {
		return jobs
	}
	var cur string
	for _, line := range strings.Split(after, "\n") {
		if m := jobHeader.FindStringSubmatch(line); m != nil {
			cur = m[1]
			continue
		}
		if cur != "" {
			jobs[cur] += line + "\n"
		}
	}
	return jobs
}

func TestEveryJobHasATimeout(t *testing.T) {
	timeout := regexp.MustCompile(`(?m)^    timeout-minutes:\s*\d+\s*$`)
	for name, text := range workflows(t) {
		jobs := jobBlocks(text)
		if len(jobs) == 0 {
			t.Errorf("%s: no jobs found", name)
		}
		for job, body := range jobs {
			if !timeout.MatchString(body) {
				t.Errorf("%s: job %s has no timeout-minutes", name, job)
			}
		}
	}
}

func TestNoWorkflowUsesPullRequestTarget(t *testing.T) {
	for name, text := range workflows(t) {
		if strings.Contains(text, "pull_request_target") {
			t.Errorf("%s uses pull_request_target", name)
		}
	}
}

func TestEveryWorkflowIsReadOnlyCancelsOldRunsAndUsesNoSecret(t *testing.T) {
	perms := regexp.MustCompile(`(?m)^permissions:\n  contents: read\n`)
	cancel := regexp.MustCompile(`(?m)^concurrency:\n(  .*\n)*?  cancel-in-progress: true\n`)
	secret := regexp.MustCompile(`secrets\.`)
	for name, text := range workflows(t) {
		if !perms.MatchString(text) {
			t.Errorf("%s: top-level permissions must be contents: read", name)
		}
		if !cancel.MatchString(text) {
			t.Errorf("%s: concurrency must set cancel-in-progress: true", name)
		}
		if secret.MatchString(text) {
			t.Errorf("%s: uses a secret", name)
		}
	}
}

func TestCheckWorkflowRunsOnPullRequestAndMainOnBothSystems(t *testing.T) {
	text := workflows(t)["check.yml"]
	for _, want := range []string{"\n  pull_request:\n", "branches: [main]", "ubuntu-24.04", "macos-latest", "make install-golangci-lint", "make check"} {
		if !strings.Contains(text, want) {
			t.Errorf("check.yml is missing %q", want)
		}
	}
}

func TestDependabotProposesActionUpdatesWeekly(t *testing.T) {
	text := read(t, ".github/dependabot.yml")
	if !strings.Contains(text, "package-ecosystem: github-actions") || !strings.Contains(text, "interval: weekly") {
		t.Fatalf("dependabot.yml: %s", text)
	}
}

func TestE2EMatrixListsTheFourRunnerLabelsAndKeepsRunningWhenOneFails(t *testing.T) {
	text := workflows(t)["e2e.yml"]
	if !regexp.MustCompile(`(?m)^      fail-fast: false$`).MatchString(text) {
		t.Error("e2e.yml: fail-fast must be false")
	}
	matrix := regexp.MustCompile(`(?m)^        os: \[(.*)\]$`).FindStringSubmatch(text)
	if matrix == nil {
		t.Fatal("e2e.yml: no os matrix found")
	}
	got := strings.Join(strings.Fields(strings.ReplaceAll(matrix[1], ",", " ")), " ")
	if want := "ubuntu-24.04 ubuntu-24.04-arm ubuntu-26.04 ubuntu-26.04-arm"; got != want {
		t.Errorf("e2e.yml: matrix is %q, want %q", got, want)
	}
	if !strings.Contains(text, "runs-on: ${{ matrix.os }}") {
		t.Error("e2e.yml: runs-on must use matrix.os")
	}
}

func TestE2ERunsOnPullRequestPushToMainAndByHand(t *testing.T) {
	text := workflows(t)["e2e.yml"]
	for _, want := range []string{"\n  pull_request:\n", "branches: [main]", "\n  workflow_dispatch:\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("e2e.yml is missing %q", want)
		}
	}
}

func TestE2EBuildsTheFixtureImageBeforeRunningTheDockerTests(t *testing.T) {
	text := workflows(t)["e2e.yml"]
	image := strings.Index(text, "run: make fixture-image")
	docker := strings.Index(text, "make check-docker")
	if image < 0 || docker < 0 || image > docker {
		t.Fatalf("want make fixture-image before make check-docker, got %d and %d", image, docker)
	}
}

func TestE2ELogsTheTestRunWithPipefailAndUploadsItOnlyOnFailureForThreeDays(t *testing.T) {
	text := workflows(t)["e2e.yml"]
	step := regexp.MustCompile(`(?s)- name: [^\n]*\n(?:\s+[^\n-][^\n]*\n)*?\s+run: make check-docker[^\n]*\| tee`)
	if !step.MatchString(text) {
		t.Fatal("e2e.yml: make check-docker must be piped to tee")
	}
	if !regexp.MustCompile(`(?s)shell: bash\n\s+run: make check-docker[^\n]*\| tee`).MatchString(text) {
		t.Error("e2e.yml: the tee step must set shell: bash so pipefail is on")
	}
	upload := regexp.MustCompile(`(?s)- name: [^\n]*\n\s+if: failure\(\)\n\s+uses: actions/upload-artifact@[0-9a-f]{40}.*?retention-days: 3\n`)
	if !upload.MatchString(text) {
		t.Error("e2e.yml: want an upload-artifact step with if: failure() and retention-days: 3")
	}
	if strings.Count(text, "actions/upload-artifact@") != 1 {
		t.Error("e2e.yml: want exactly one upload step")
	}
}

func TestE2EWritesDockerAndComposeVersionsToTheJobSummary(t *testing.T) {
	text := workflows(t)["e2e.yml"]
	for _, want := range []string{"docker version", "docker compose version", "$GITHUB_STEP_SUMMARY"} {
		if !strings.Contains(text, want) {
			t.Errorf("e2e.yml is missing %q", want)
		}
	}
}

func TestE2ELeftoverStepRunsAfterFailuresAndRemovesRqContainers(t *testing.T) {
	text := workflows(t)["e2e.yml"]
	step := regexp.MustCompile(`(?s)- name: [^\n]*\n\s+if: always\(\)\n(?:\s+shell: bash\n)?\s+run: \|\n(.*?)(?:\n      - |\z)`).FindStringSubmatch(text)
	if step == nil {
		t.Fatal("e2e.yml: no if: always() step found")
	}
	for _, want := range []string{"rq-test-", "rq-fixture-", "docker rm -f", "exit 1"} {
		if !strings.Contains(step[1], want) {
			t.Errorf("e2e.yml: the always() step is missing %q", want)
		}
	}
}
