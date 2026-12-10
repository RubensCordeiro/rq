package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/internal/practice"
)

type harness struct {
	t      *testing.T
	env    Env
	stdout *bytes.Buffer
	stderr *bytes.Buffer
	vars   map[string]string
	waits  []time.Duration
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}, vars: map[string]string{}}
	h.vars["RQ_CONFIG_DIR"] = t.TempDir()
	h.vars["RQ_CACHE_DIR"] = t.TempDir()
	h.env = Env{
		Stdin:  strings.NewReader(""),
		Stdout: h.stdout,
		Stderr: h.stderr,
		Getenv: func(k string) string { return h.vars[k] },
		Home:   t.TempDir(),
		Cwd:    t.TempDir(),
		Now:    func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
		Pid:    4242,
		Jitter: func() float64 { return 0 },
		Build:  Build{Version: "1.2.3", Commit: "abc1234", Go: "go1.27.5"},
		Sleep: func(_ context.Context, d time.Duration) error {
			h.waits = append(h.waits, d)
			return nil
		},

		FreeDisk: func(string) (int64, error) { return 100 << 30, nil },
		LookPath: func(name string) (string, error) { return "/usr/bin/" + name, nil },
	}
	return h
}

func (h *harness) run(args ...string) int {
	h.stdout.Reset()
	h.stderr.Reset()
	return run(context.Background(), args, h.env)
}

func (h *harness) writeConfig(content string) {
	h.t.Helper()
	if err := os.WriteFile(filepath.Join(h.vars["RQ_CONFIG_DIR"], "config.json"), []byte(content), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) json() map[string]any {
	h.t.Helper()
	dec := json.NewDecoder(bytes.NewReader(h.stdout.Bytes()))
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		h.t.Fatalf("stdout is not JSON: %v\n%s", err, h.stdout.String())
	}
	if dec.More() {
		h.t.Fatalf("stdout holds more than one JSON value:\n%s", h.stdout.String())
	}
	return out
}

func withCommands(t *testing.T, extra ...command) {
	t.Helper()
	saved := commands
	commands = append(append([]command{}, saved...), extra...)
	t.Cleanup(func() { commands = saved })
}

func serverCommand() command {
	return command{
		name:    "server",
		summary: "test: print the resolved server",
		run: func(_ context.Context, env Env, _ Args) (Report, error) {
			return Report{Text: env.Server.String(), Fields: map[string]any{"server": env.Server.String()}}, nil
		},
	}
}

func TestServerFlagBeatsEnvBeatsConfigBeatsDefault(t *testing.T) {
	withCommands(t, serverCommand())
	h := newHarness(t)

	h.run("server", "--json")
	if got := h.json()["server"]; got != "http://localhost:3100" {
		t.Fatalf("default: got %v", got)
	}

	h.writeConfig(`{"server": "http://localhost:3200"}`)
	h.run("server", "--json")
	if got := h.json()["server"]; got != "http://localhost:3200" {
		t.Fatalf("config: got %v", got)
	}

	h.vars["RQ_SERVER"] = "http://localhost:3300"
	h.run("server", "--json")
	if got := h.json()["server"]; got != "http://localhost:3300" {
		t.Fatalf("env: got %v", got)
	}

	h.run("--server", "http://localhost:3400", "server", "--json")
	if got := h.json()["server"]; got != "http://localhost:3400" {
		t.Fatalf("flag before command: got %v", got)
	}
	h.run("server", "--server", "http://localhost:3500", "--json")
	if got := h.json()["server"]; got != "http://localhost:3500" {
		t.Fatalf("flag after command: got %v", got)
	}
}

func TestPlainHTTPToAnotherHostIsRefusedBeforeAnyRequest(t *testing.T) {
	withCommands(t, serverCommand())
	h := newHarness(t)
	if code := h.run("version", "--server", "http://example.com"); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if msg := h.stderr.String(); !strings.Contains(msg, "https") || !strings.Contains(msg, "localhost") {
		t.Fatalf("message should say to use https: %q", msg)
	}
	h.vars["RQ_SERVER"] = "http://example.com:3100"
	if code := h.run("server"); code != 1 {
		t.Fatalf("env: exit %d, want 1", code)
	}
	h.vars["RQ_SERVER"] = ""
	h.writeConfig(`{"server": "http://10.0.0.5"}`)
	if code := h.run("server"); code != 1 {
		t.Fatalf("config: exit %d, want 1", code)
	}
}

func TestPlainHTTPToLoopbackIsAccepted(t *testing.T) {
	withCommands(t, serverCommand())
	h := newHarness(t)
	for _, s := range []string{"http://127.0.0.1:3000", "http://localhost", "http://[::1]:3100", "https://example.com"} {
		if code := h.run("server", "--server", s); code != 0 {
			t.Fatalf("%s: exit %d: %s", s, code, h.stderr.String())
		}
	}
}

func TestOtherSchemesAndBrokenConfigAreRefused(t *testing.T) {
	h := newHarness(t)
	if code := h.run("version", "--server", "ftp://localhost"); code != 1 {
		t.Fatalf("ftp: exit %d", code)
	}
	if code := h.run("version", "--server", "localhost:3100"); code != 1 {
		t.Fatalf("no scheme: exit %d", code)
	}
	h.writeConfig(`{not json`)
	if code := h.run("version"); code != 1 {
		t.Fatalf("broken config: exit %d", code)
	}
}

func TestRedirectToAnotherHostIsRefused(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "reached")
	}))
	defer other.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/same" {
			fmt.Fprint(w, "same host ok")
			return
		}
		if r.URL.Path == "/hop" {
			http.Redirect(w, r, "/same", http.StatusFound)
			return
		}
		http.Redirect(w, r, other.URL, http.StatusFound)
	}))
	defer origin.Close()

	server, err := parseServer(origin.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := newHTTPClient(server)

	if _, err := client.Get(origin.URL + "/away"); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("redirect to another host should fail, got %v", err)
	}
	resp, err := client.Get(origin.URL + "/hop")
	if err != nil {
		t.Fatalf("redirect on the same host should work: %v", err)
	}
	_ = resp.Body.Close()
}

func TestRedirectFromHTTPSToHTTPIsRefused(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer plain.Close()
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL, http.StatusFound)
	}))
	defer secure.Close()
	server, err := parseServer(secure.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := newHTTPClient(server)
	client.Transport.(*http.Transport).TLSClientConfig = secure.Client().Transport.(*http.Transport).TLSClientConfig
	if _, err := client.Get(secure.URL); err == nil || !strings.Contains(err.Error(), "https to http") {
		t.Fatalf("downgrade should fail, got %v", err)
	}
}

func TestJSONModePrintsExactlyOneObject(t *testing.T) {
	fail := command{
		name: "fail",
		run: func(context.Context, Env, Args) (Report, error) {
			return Report{}, &ExitError{Code: 3, Msg: "site down"}
		},
	}
	boom := command{
		name: "boom",
		run: func(context.Context, Env, Args) (Report, error) {
			return Report{}, fmt.Errorf("unexpected")
		},
	}
	withCommands(t, fail, boom)
	h := newHarness(t)

	if code := h.run("version", "--json"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	got := h.json()
	if got["ok"] != true || got["exit"] != float64(0) || got["version"] != "1.2.3" || got["commit"] != "abc1234" {
		t.Fatalf("success object: %v", got)
	}

	if code := h.run("--json", "fail"); code != 3 {
		t.Fatalf("exit %d", code)
	}
	got = h.json()
	if got["ok"] != false || got["exit"] != float64(3) || got["error"] != "site down" {
		t.Fatalf("failure object: %v", got)
	}
	if h.stderr.Len() != 0 {
		t.Fatalf("json failure should not also print text: %q", h.stderr.String())
	}

	if code := h.run("boom", "--json"); code != 2 {
		t.Fatalf("unexpected error should exit 2, got %d", code)
	}
	if h.json()["ok"] != false {
		t.Fatal("expected failure object")
	}

	if code := h.run("nothing", "--json"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if h.json()["exit"] != float64(1) {
		t.Fatal("unknown command: expected exit 1 object")
	}
}

func TestProgressGoesToStderrInJSONMode(t *testing.T) {
	chatty := command{
		name: "chatty",
		run: func(_ context.Context, env Env, _ Args) (Report, error) {
			fmt.Fprintln(env.Progress(), "working")
			return Report{Text: "done"}, nil
		},
	}
	withCommands(t, chatty)
	h := newHarness(t)
	h.run("chatty", "--json")
	if strings.Contains(h.stdout.String(), "working") || !strings.Contains(h.stderr.String(), "working") {
		t.Fatalf("stdout %q stderr %q", h.stdout.String(), h.stderr.String())
	}
	h.run("chatty")
	if !strings.Contains(h.stdout.String(), "working") {
		t.Fatalf("text mode keeps progress on stdout: %q", h.stdout.String())
	}
}

func TestHelpAndUnknownCommandListTheCommands(t *testing.T) {
	h := newHarness(t)
	for _, args := range [][]string{{}, {"--help"}, {"help"}} {
		if code := h.run(args...); code != 0 {
			t.Fatalf("%v: exit %d", args, code)
		}
		if !strings.Contains(h.stdout.String(), "version") {
			t.Fatalf("%v: no command list: %q", args, h.stdout.String())
		}
	}
	if code := h.run("nothing"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if msg := h.stderr.String(); !strings.Contains(msg, "nothing") || !strings.Contains(msg, "version") {
		t.Fatalf("unknown command message: %q", msg)
	}
}

func TestVersionPrintsVersionCommitAndGo(t *testing.T) {
	h := newHarness(t)
	for _, args := range [][]string{{"version"}, {"--version"}} {
		if code := h.run(args...); code != 0 {
			t.Fatalf("%v: exit %d", args, code)
		}
		want := "rq 1.2.3 (abc1234)\ngo1.27.5\n"
		if h.stdout.String() != want {
			t.Fatalf("%v: got %q want %q", args, h.stdout.String(), want)
		}
	}
}

func repoCommand() command {
	return command{
		name:      "needsrepo",
		needsRepo: true,
		run: func(_ context.Context, env Env, _ Args) (Report, error) {
			return Report{Text: env.Repo.Dir, Fields: map[string]any{"repo": env.Repo.Dir}}, nil
		},
	}
}

func makeRepo(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "rq.yml"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (practice.Repo{Dir: root}).AddManaged(nil); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestRepoIsFoundFromASubfolder(t *testing.T) {
	withCommands(t, repoCommand())
	h := newHarness(t)
	root := makeRepo(t)
	sub := filepath.Join(root, "quests", "a", "deep")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	h.env.Cwd = sub
	if code := h.run("needsrepo", "--json"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if got := h.json()["repo"]; got != root {
		t.Fatalf("got %v want %v", got, root)
	}
}

func TestRepoFlagBeatsTheCurrentFolder(t *testing.T) {
	withCommands(t, repoCommand())
	h := newHarness(t)
	root := makeRepo(t)
	if code := h.run("needsrepo", "--repo", root, "--json"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if got := h.json()["repo"]; got != root {
		t.Fatalf("got %v want %v", got, root)
	}
}

func TestMissingRepoExitsOneAndRepoFreeCommandsSkipTheCheck(t *testing.T) {
	withCommands(t, repoCommand())
	h := newHarness(t)
	if code := h.run("needsrepo"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(h.stderr.String(), "not in a Practice repo, run rq init") {
		t.Fatalf("message: %q", h.stderr.String())
	}
	if code := h.run("version"); code != 0 {
		t.Fatalf("version needs no repo, exit %d", code)
	}
}

func lockedCommand() command {
	return command{
		name:      "locked",
		needsRepo: true,
		needsLock: true,
		run: func(context.Context, Env, Args) (Report, error) {
			return Report{Text: "ran"}, nil
		},
	}
}

func TestStaleLockIsReplaced(t *testing.T) {
	withCommands(t, lockedCommand())
	h := newHarness(t)
	root := makeRepo(t)
	if err := os.MkdirAll(filepath.Join(root, ".rq"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".rq", "lock"), []byte("999999\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := h.run("locked", "--repo", root); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if code := h.run("locked", "--repo", root); code != 0 {
		t.Fatalf("lock was not released: exit %d: %s", code, h.stderr.String())
	}
}

func TestLockHeldInProcessRefusesASecondCommand(t *testing.T) {
	withCommands(t, lockedCommand())
	h := newHarness(t)
	root := makeRepo(t)
	release, err := practice.Repo{Dir: root}.Lock(777)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if code := h.run("locked", "--repo", root); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(h.stderr.String(), "another rq command is running (pid 777)") {
		t.Fatalf("message: %q", h.stderr.String())
	}
}

func helperCommand(t *testing.T, args ...string) (*exec.Cmd, *bufio.Reader, *bytes.Buffer) {
	t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestHelperProcess$", "--"}, args...)...)
	cmd.Env = append(os.Environ(), "RQ_TEST_HELPER=1")
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	return cmd, bufio.NewReader(out), &errBuf
}

func waitReady(t *testing.T, r *bufio.Reader) {
	t.Helper()
	done := make(chan string, 1)
	go func() {
		line, _ := r.ReadString('\n')
		done <- line
	}()
	select {
	case line := <-done:
		if strings.TrimSpace(line) != "ready" {
			t.Fatalf("helper said %q", line)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("helper never got ready")
	}
}

func TestSecondProcessExitsOneNamingThePidOfTheFirst(t *testing.T) {
	withCommands(t, lockedCommand())
	root := makeRepo(t)
	first, out, _ := helperCommand(t, "holdlock", "--repo", root)
	waitReady(t, out)

	h := newHarness(t)
	if code := h.run("locked", "--repo", root); code != 1 {
		t.Fatalf("exit %d", code)
	}
	want := fmt.Sprintf("another rq command is running (pid %d)", first.Process.Pid)
	if !strings.Contains(h.stderr.String(), want) {
		t.Fatalf("want %q in %q", want, h.stderr.String())
	}
}

func TestCtrlCExits130(t *testing.T) {
	cmd, out, _ := helperCommand(t, "hold")
	waitReady(t, out)
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	err := cmd.Wait()
	exitErr, ok := err.(*exec.ExitError)
	if !ok || exitErr.ExitCode() != 130 {
		t.Fatalf("want exit 130, got %v", err)
	}
}

func TestInterruptedContextExits130(t *testing.T) {
	h := newHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	slow := command{name: "slow", run: func(ctx context.Context, _ Env, _ Args) (Report, error) {
		return Report{}, ctx.Err()
	}}
	withCommands(t, slow)
	if code := run(ctx, []string{"slow", "--json"}, h.env); code != 130 {
		t.Fatalf("exit %d", code)
	}
	if got := h.json(); got["exit"] != float64(130) || got["ok"] != false {
		t.Fatalf("object: %v", got)
	}
}

func TestHelperProcess(t *testing.T) {
	if os.Getenv("RQ_TEST_HELPER") != "1" {
		t.Skip("helper process only")
	}
	hold := func(_ context.Context, env Env, _ Args) (Report, error) {
		fmt.Fprintln(env.Stdout, "ready")
		select {}
	}
	holdCtx := func(ctx context.Context, env Env, _ Args) (Report, error) {
		fmt.Fprintln(env.Stdout, "ready")
		<-ctx.Done()
		return Report{}, ctx.Err()
	}
	commands = append(commands,
		command{name: "hold", run: holdCtx},
		command{name: "holdlock", needsRepo: true, needsLock: true, run: hold},
	)
	args := os.Args
	for i, a := range args {
		if a == "--" {
			os.Args = append([]string{"rq"}, args[i+1:]...)
			break
		}
	}
	main()
}

func TestFlagsAfterPositionalsAreParsedAndDoubleDashEndsFlags(t *testing.T) {
	var got Args
	withCommands(t, command{
		name:  "echo",
		flags: func(fs *flag.FlagSet, a *Args) { fs.StringVar(&a.Lang, "lang", "", "") },
		run: func(_ context.Context, _ Env, a Args) (Report, error) {
			got = a
			return Report{}, nil
		},
	})
	h := newHarness(t)
	if code := h.run("echo", "one", "--lang", "x", "two", "--", "--lang", "three"); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr.String())
	}
	if got.Lang != "x" || strings.Join(got.Pos, ",") != "one,two,--lang,three" {
		t.Fatalf("got %+v", got)
	}
}

func TestParseArgsTakesFlagsAfterPositionalsAndStopsAtDoubleDash(t *testing.T) {
	withCommands(t, command{name: "echo", flags: func(fs *flag.FlagSet, a *Args) { fs.StringVar(&a.Lang, "lang", "", "") }})
	p := parseArgs([]string{"echo", "one", "--lang", "x", "two", "--", "--lang", "three"})
	if p.err != nil || p.args.Lang != "x" || strings.Join(p.rest, ",") != "one,two,--lang,three" {
		t.Fatalf("%+v", p)
	}
}
