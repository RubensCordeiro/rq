package rqexec_test

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/rqexec"
)

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().(*net.TCPAddr).Port
}

func listener(port int, extra string) string {
	return fmt.Sprintf(`%s
exec python3 -u -c 'import socket, time
s = socket.socket()
s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(("127.0.0.1", %d))
s.listen()
print("up", flush=True)
time.sleep(300)'`, extra, port)
}

func wantPass(t *testing.T, code int, got results.PartRequirement) {
	t.Helper()
	if code != 0 || got.Status != results.Pass {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
}

func alive(pidFile string) bool {
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return false
	}
	return exec.Command("kill", "-0", strconv.Itoa(pid)).Run() == nil
}

func waitGone(pidFile string) bool {
	for i := 0; i < 50; i++ {
		if !alive(pidFile) {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

func TestStartReturnsWhenThePortListensAndTheScriptIsStillRunning(t *testing.T) {
	port := freePort(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	var running bool
	code, got := onShellBox(t, func(_ *rqkit.T, box *rqexec.Machine) {
		p := box.Start(rqexec.Cmd{Script: listener(port, "echo $$ > "+pidFile)}, rqexec.Ready{Port: port})
		running = alive(pidFile)
		p.Stop()
	})
	wantPass(t, code, got)
	if !running {
		t.Fatal("the script is not running when Start returns")
	}
}

func TestStartOfAScriptThatExitsAtOnceFailsWithStartFailedAndItsExitCode(t *testing.T) {
	code, got := onShellBox(t, func(_ *rqkit.T, box *rqexec.Machine) {
		box.Start(rqexec.Cmd{Script: "echo boom >&2; exit 7"}, rqexec.Ready{Port: freePort(t)})
	})
	if code != 1 || got.Status != results.Fail || got.Code != "rq.exec.start_failed" || got.Params["machine"] != "box" || got.Params["exit_code"] != float64(7) {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
}

func TestStartOfAScriptThatNeverListensFailsWithNotListeningAfterWithin(t *testing.T) {
	port := freePort(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	begin := time.Now()
	code, got := onShellBox(t, func(_ *rqkit.T, box *rqexec.Machine) {
		box.Start(rqexec.Cmd{Script: "echo $$ > " + pidFile + "; sleep 300"}, rqexec.Ready{Port: port, Within: time.Second})
	})
	took := time.Since(begin)
	if code != 1 || got.Status != results.Fail || got.Code != "rq.exec.not_listening" || got.Params["port"] != strconv.Itoa(port) || got.Params["limit"] != float64(1000) {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	if took < time.Second || took > 4*time.Second {
		t.Fatalf("took %v", took)
	}
	if !waitGone(pidFile) {
		t.Fatal("the script is still running")
	}
}

func TestStartedScriptStopEndsTheScriptAndItsChild(t *testing.T) {
	port := freePort(t)
	dir := t.TempDir()
	parent, child := filepath.Join(dir, "parent"), filepath.Join(dir, "child")
	code, got := onShellBox(t, func(_ *rqkit.T, box *rqexec.Machine) {
		script := listener(port, "echo $$ > "+parent+"; sleep 300 & echo $! > "+child)
		box.Start(rqexec.Cmd{Script: script}, rqexec.Ready{Port: port}).Stop()
	})
	wantPass(t, code, got)
	if alive(parent) || alive(child) {
		t.Fatalf("parent alive %v, child alive %v", alive(parent), alive(child))
	}
}

func TestStartedScriptStopTwiceIsSafe(t *testing.T) {
	port := freePort(t)
	code, got := onShellBox(t, func(_ *rqkit.T, box *rqexec.Machine) {
		p := box.Start(rqexec.Cmd{Script: listener(port, "")}, rqexec.Ready{Port: port})
		p.Stop()
		p.Stop()
	})
	wantPass(t, code, got)
}

func TestStartedScriptOutputReturnsTheTailOfWhatTheScriptPrinted(t *testing.T) {
	port := freePort(t)
	var out string
	code, got := onShellBox(t, func(_ *rqkit.T, box *rqexec.Machine) {
		script := listener(port, `head -c 10000 /dev/zero | tr '\0' a; echo " the end" >&2`)
		p := box.Start(rqexec.Cmd{Script: script}, rqexec.Ready{Port: port})
		out = p.Output()
		p.Stop()
	})
	wantPass(t, code, got)
	if len(out) != 4096 || !strings.Contains(out, "a the end\nup\n") {
		t.Fatalf("%d bytes, ends %q", len(out), out[max(0, len(out)-30):])
	}
}

func TestStartedProcLeftRunningAtTheEndOfTheRequirementIsStopped(t *testing.T) {
	port := freePort(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	code, got := onShellBox(t, func(_ *rqkit.T, box *rqexec.Machine) {
		box.Start(rqexec.Cmd{Script: listener(port, "echo $$ > "+pidFile)}, rqexec.Ready{Port: port})
	})
	wantPass(t, code, got)
	if !waitGone(pidFile) {
		t.Fatal("the script is still running")
	}
}

func TestStartAsRootIsRefusedWhenTheMachinesListHasOnlyPlayer(t *testing.T) {
	port := freePort(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	code, got := onShellBox(t, func(_ *rqkit.T, box *rqexec.Machine) {
		box.Start(rqexec.Cmd{Script: listener(port, "echo $$ > "+pidFile), As: "root"}, rqexec.Ready{Port: port})
	})
	if code != 2 || got.Status != results.Error || got.Code != "rq.error.exec_as_refused" || got.Params["as"] != "root" {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	if alive(pidFile) {
		t.Fatal("the script ran")
	}
}

func TestStartASecondTimeOnTheSamePortFailsAndLeavesTheFirstRunning(t *testing.T) {
	port := freePort(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	var first bool
	code, got := onShellBox(t, func(_ *rqkit.T, box *rqexec.Machine) {
		p := box.Start(rqexec.Cmd{Script: listener(port, "echo $$ > "+pidFile)}, rqexec.Ready{Port: port})
		defer func() {
			first = alive(pidFile)
			p.Stop()
		}()
		box.Start(rqexec.Cmd{Script: listener(port, "")}, rqexec.Ready{Port: port, Within: time.Second})
	})
	if code != 1 || got.Code != "rq.exec.not_listening" || !first {
		t.Fatalf("exit %d requirement %+v, first running %v", code, got, first)
	}
}

func TestStartOfTheSameCommandWorksAgainAfterStop(t *testing.T) {
	port := freePort(t)
	code, got := onShellBox(t, func(_ *rqkit.T, box *rqexec.Machine) {
		c := rqexec.Cmd{Script: listener(port, "")}
		box.Start(c, rqexec.Ready{Port: port}).Stop()
		box.Start(c, rqexec.Ready{Port: port}).Stop()
	})
	wantPass(t, code, got)
}

func TestStartDoesNotHangPastWithinWhileABackgroundChildHoldsTheOutputOpen(t *testing.T) {
	port := freePort(t)
	begin := time.Now()
	code, got := onShellBox(t, func(_ *rqkit.T, box *rqexec.Machine) {
		box.Start(rqexec.Cmd{Script: "sleep 300 &\nsleep 300"}, rqexec.Ready{Port: port, Within: time.Second})
	})
	took := time.Since(begin)
	if code != 1 || got.Code != "rq.exec.not_listening" {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	if took > 4*time.Second {
		t.Fatalf("took %v with Within 1s", took)
	}
}
