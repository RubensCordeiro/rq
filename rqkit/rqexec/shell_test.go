package rqexec_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/internal/sshtest"
	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/rqexec"
)

func onShellBox(t *testing.T, check func(t *rqkit.T, box *rqexec.Machine)) (int, results.PartRequirement) {
	t.Helper()
	lab := newLab(t)
	shell, err := sshtest.Shell(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := startServer(t, lab, shell)
	if err := lab.Add("box", s); err != nil {
		t.Fatal(err)
	}
	return runCheck(t, lab, 10*time.Second, func(rt *rqkit.T) {
		check(rt, rqexec.On(rt, "box"))
	})
}

func run(t *testing.T, c rqexec.Cmd) rqexec.Result {
	t.Helper()
	var r rqexec.Result
	code, got := onShellBox(t, func(_ *rqkit.T, box *rqexec.Machine) {
		r = box.Run(c)
	})
	if code != 0 || got.Status != results.Pass {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	return r
}

func TestAScriptWithQuotesDollarSignsAndNewlinesRunsUnchanged(t *testing.T) {
	r := run(t, rqexec.Cmd{Script: "x='one two'\necho \"$x\"\necho '$x `date` \"q\"'\necho it\\'s `echo back`"})
	want := "one two\n$x `date` \"q\"\nit's back\n"
	if r.ExitCode != 0 || string(r.Stdout) != want {
		t.Fatalf("exit %d stdout %q stderr %q, want %q", r.ExitCode, r.Stdout, r.Stderr, want)
	}
}

func TestArgvWordsReachTheCommandUnchanged(t *testing.T) {
	words := []string{"a b", `it's`, `"quoted"`, "$HOME", "`id`", "line1\nline2", "", `\n`, "; exit 9", "A=b"}
	r := run(t, rqexec.Cmd{Argv: append([]string{"printf", "[%s]"}, words...)})
	want := "[a b][it's][\"quoted\"][$HOME][`id`][line1\nline2][][\\n][; exit 9][A=b]"
	if r.ExitCode != 0 || string(r.Stdout) != want {
		t.Fatalf("exit %d stdout %q stderr %q, want %q", r.ExitCode, r.Stdout, r.Stderr, want)
	}
}

func wantTesterPanic(t *testing.T, c rqexec.Cmd) {
	t.Helper()
	code, got := onShellBox(t, func(_ *rqkit.T, box *rqexec.Machine) {
		box.Run(c)
	})
	if code != 2 || got.Status != results.Error || got.Code != "rq.error.tester_panic" {
		t.Errorf("%+v: exit %d requirement %+v", c, code, got)
	}
}

func TestBothArgvAndScriptOrNeitherIsATesterPanic(t *testing.T) {
	wantTesterPanic(t, rqexec.Cmd{Argv: []string{"true"}, Script: "true"})
	wantTesterPanic(t, rqexec.Cmd{})
	wantTesterPanic(t, rqexec.Cmd{Argv: []string{}})
}

func TestEnvPairsReachTheCommand(t *testing.T) {
	r := run(t, rqexec.Cmd{
		Script: `printf '[%s]' "$GREETING" "$_N2"; sh -c 'printf "[%s]" "$GREETING"'`,
		Env:    map[string]string{"GREETING": "it's $HOME\n`x`", "_N2": ""},
	})
	want := "[it's $HOME\n`x`][][it's $HOME\n`x`]"
	if r.ExitCode != 0 || string(r.Stdout) != want {
		t.Fatalf("exit %d stdout %q stderr %q, want %q", r.ExitCode, r.Stdout, r.Stderr, want)
	}
}

func TestAnEnvNameThatIsNotUpperCaseIsATesterPanic(t *testing.T) {
	for _, name := range []string{"path", "Path", "1A", "A-B", "A B", "", "A=B", "A;id", "A\n"} {
		wantTesterPanic(t, rqexec.Cmd{Script: "true", Env: map[string]string{name: "v"}})
	}
}

func TestStdinReachesTheCommandAndIsClosedAfter(t *testing.T) {
	in := "first\x00line\nsecond 'line' $HOME"
	r := run(t, rqexec.Cmd{Argv: []string{"cat"}, Stdin: []byte(in), Timeout: 3 * time.Second})
	if r.TimedOut || r.ExitCode != 0 || string(r.Stdout) != in {
		t.Fatalf("result %+v", r)
	}
}

func TestACommandWithNoStdinSeesAClosedInput(t *testing.T) {
	r := run(t, rqexec.Cmd{Argv: []string{"cat"}, Timeout: 3 * time.Second})
	if r.TimedOut || r.ExitCode != 0 || len(r.Stdout) != 0 {
		t.Fatalf("result %+v", r)
	}
}

func TestACommandThatExitsWithoutReadingItsStdinIsNotAFailure(t *testing.T) {
	r := run(t, rqexec.Cmd{Argv: []string{"true"}, Stdin: bytes.Repeat([]byte("x"), 8<<20), Timeout: 5 * time.Second})
	if r.TimedOut || r.ExitCode != 0 {
		t.Fatalf("exit %d timed out %v", r.ExitCode, r.TimedOut)
	}
}

func TestReadFileReturnsTheBytesOfAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "it's a $file")
	want := []byte("a\x00b\nlast line without newline")
	if err := os.WriteFile(path, want, 0o600); err != nil {
		t.Fatal(err)
	}
	var got []byte
	code, req := onShellBox(t, func(_ *rqkit.T, box *rqexec.Machine) {
		got = box.ReadFile(path)
	})
	if code != 0 || req.Status != results.Pass || !bytes.Equal(got, want) {
		t.Fatalf("exit %d requirement %+v bytes %q", code, req, got)
	}
}

func TestReadFileOfAMissingFileFailsTheRequirementWithExecFileMissing(t *testing.T) {
	code, req := onShellBox(t, func(_ *rqkit.T, box *rqexec.Machine) {
		box.ReadFile("/nope/out.txt")
	})
	if code != 1 || req.Status != results.Fail || req.Code != "rq.exec.file_missing" || req.Params["path"] != "/nope/out.txt" {
		t.Fatalf("exit %d requirement %+v", code, req)
	}
}

func TestALongMissingPathIsShortenedFromTheLeftInTheMessage(t *testing.T) {
	path := "/work/" + strings.Repeat("é", 40) + "/out.txt"
	code, req := onShellBox(t, func(_ *rqkit.T, box *rqexec.Machine) {
		box.ReadFile(path)
	})
	want := "..." + strings.Repeat("é", 26) + "/out.txt"
	if code != 1 || req.Code != "rq.exec.file_missing" || req.Params["path"] != want {
		t.Fatalf("exit %d requirement %+v, want path %q", code, req, want)
	}
}

func TestReadFileStopsAtOneMegabyte(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big")
	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), 1<<20+500), 0o600); err != nil {
		t.Fatal(err)
	}
	var got []byte
	code, req := onShellBox(t, func(_ *rqkit.T, box *rqexec.Machine) {
		got = box.ReadFile(path)
	})
	if code != 0 || req.Status != results.Pass || len(got) != 1<<20 {
		t.Fatalf("exit %d requirement %+v, %d bytes", code, req, len(got))
	}
}
