package stack_test

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
)

func labStack(t *testing.T, engine stack.Engine) (stack.Stack, string) {
	t.Helper()
	repo := practice.Repo{Dir: t.TempDir()}
	s := stack.NewStack(engine, repo, repo.QuestFolder("fixture/lab"))
	return s, filepath.Join(repo.Dir, ".rq", "keys", "fixture-lab")
}

func mode(t *testing.T, path string) fs.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestKeysModeOfANewPair(t *testing.T) {
	s, dir := labStack(t, &stacktest.Fake{})

	if _, err := s.Keys(); err != nil {
		t.Fatal(err)
	}

	private, public, folder := mode(t, filepath.Join(dir, "tester")), mode(t, filepath.Join(dir, "tester.pub")), mode(t, dir)
	t.Logf("tester %04o, tester.pub %04o, folder %04o", private, public, folder)
	if private != 0o600 || public != 0o644 || folder != 0o700 {
		t.Error("want tester 0600, tester.pub 0644, folder 0700")
	}
}

func TestKeysSecondCallKeepsTheSamePair(t *testing.T) {
	s, dir := labStack(t, &stacktest.Fake{})
	first, err := s.Keys()
	if err != nil {
		t.Fatal(err)
	}
	private := read(t, filepath.Join(dir, "tester"))

	second, err := s.Keys()
	if err != nil {
		t.Fatal(err)
	}

	if second != first || read(t, filepath.Join(dir, "tester")) != private {
		t.Errorf("the pair changed: %q then %q", first, second)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestKeysWithAWrongModeAreSetBack(t *testing.T) {
	s, dir := labStack(t, &stacktest.Fake{})
	if _, err := s.Keys(); err != nil {
		t.Fatal(err)
	}
	for path, wrong := range map[string]fs.FileMode{filepath.Join(dir, "tester"): 0o644, filepath.Join(dir, "tester.pub"): 0o600, dir: 0o755} {
		if err := os.Chmod(path, wrong); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := s.Keys(); err != nil {
		t.Fatal(err)
	}

	private, public, folder := mode(t, filepath.Join(dir, "tester")), mode(t, filepath.Join(dir, "tester.pub")), mode(t, dir)
	if private != 0o600 || public != 0o644 || folder != 0o700 {
		t.Errorf("got tester %04o, tester.pub %04o, folder %04o", private, public, folder)
	}
}

func TestKeysFolderThatIsASymlinkIsRefused(t *testing.T) {
	s, dir := labStack(t, &stacktest.Fake{})
	elsewhere := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, dir); err != nil {
		t.Fatal(err)
	}

	_, err := s.Keys()

	if err == nil || !strings.Contains(err.Error(), dir) || !strings.Contains(err.Error(), "symlink") {
		t.Errorf("want an error naming the symlink, got %v", err)
	}
	if written, _ := os.ReadDir(elsewhere); len(written) != 0 {
		t.Errorf("wrote through the symlink: %v", written)
	}
}

func TestKeysFolderOfAnotherUserIsRefused(t *testing.T) {
	s, dir := labStack(t, &stacktest.Fake{})
	s.UID = os.Getuid() + 1

	_, err := s.Keys()

	if err == nil || !strings.Contains(err.Error(), dir) || !strings.Contains(err.Error(), "owned by another user") {
		t.Errorf("want an error about the owner, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "tester")); err == nil {
		t.Error("a key was written into a folder that was refused")
	}
}

func TestKeysPrivateKeyParsesAndMatchesThePublicLine(t *testing.T) {
	s, dir := labStack(t, &stacktest.Fake{})
	line, err := s.Keys()
	if err != nil {
		t.Fatal(err)
	}

	private := read(t, filepath.Join(dir, "tester"))
	signer, err := ssh.ParsePrivateKey([]byte(private))
	if err != nil {
		t.Fatal(err)
	}
	written := read(t, filepath.Join(dir, "tester.pub"))
	public, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(written))
	if err != nil {
		t.Fatal(err)
	}

	if !strings.HasPrefix(private, "-----BEGIN OPENSSH PRIVATE KEY-----\n") {
		t.Error("the private key is not in OpenSSH format")
	}
	if !strings.HasPrefix(written, "ssh-ed25519 ") || strings.Count(written, "\n") != 1 || len(rest) != 0 || written != line {
		t.Errorf("want one ssh-ed25519 line equal to what Keys returned, got %q and %q", written, line)
	}
	if !bytes.Equal(signer.PublicKey().Marshal(), public.Marshal()) {
		t.Error("the private key does not match tester.pub")
	}
}

func TestKeysNeverAppearInAVerboseLogOrTheEnvironment(t *testing.T) {
	stacktest.FakeDocker(t, map[string]stacktest.Reply{"exec": {Stdout: boxHostKey + "\n"}})
	var verbose bytes.Buffer
	cli := stack.NewCLI(os.Environ(), &verbose)
	s, keys := questWith(t, cli, map[string]string{"quest.yml": labQuestYml})
	s.UID = os.Getuid()
	ctx := context.Background()

	public, err := s.Keys()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.KnownHosts(ctx, labMachines); err != nil {
		t.Fatal(err)
	}
	p := project(t)
	if p.Env, err = s.ComposeEnv(); err != nil {
		t.Fatal(err)
	}
	if err := cli.Up(ctx, p, stack.UpOpts{}); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(verbose.String(), "RQ_KEYS_DIR="+keys) {
		t.Errorf("the verbose log does not name the keys folder:\n%s", verbose.String())
	}
	seen := verbose.String() + strings.Join(p.Env, "\n") + public
	for _, line := range strings.Split(strings.TrimSpace(read(t, filepath.Join(keys, "tester"))), "\n") {
		// The header and the first body line are the same in every OpenSSH Ed25519 key.
		if len(line) > 20 && !strings.HasPrefix(line, "-----") && !strings.HasPrefix(line, "b3BlbnNzaC1rZXktdjE") && strings.Contains(seen, line) {
			t.Errorf("a line of the private key leaked: %s", line)
		}
	}
	if strings.Contains(seen, "PRIVATE KEY") {
		t.Error("the private key leaked")
	}
}
