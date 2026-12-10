package facts

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/RubensCordeiro/rq/internal/stack"
)

const (
	waitDelay  = 3 * time.Second
	tryPrefix  = "rq-try-"
	questLabel = "rq.quest"
)

// Host is all a probe may use of the Player's machine.
type Host struct {
	dir     string
	home    string
	engine  stack.Engine
	project string
	quest   string
	refused error
}

// Container gives back the name of a container the probe may touch: one of this Quest's, or one named rq-try-*.
func (h *Host) Container(ctx context.Context, name string) (string, error) {
	if strings.HasPrefix(name, tryPrefix) {
		return name, nil
	}
	info, err := h.engine.Inspect(ctx, name)
	if err == nil && (info.Labels[stack.ProjectLabel] == h.project || info.Labels[questLabel] == h.quest) {
		return name, nil
	}
	h.refused = fmt.Errorf("%q is not a container of this Quest", name)
	return "", h.refused
}

type ScriptResult struct {
	ExitCode   int    `json:"exit_code"`
	StdoutTail string `json:"stdout_tail"`
	StderrTail string `json:"stderr_tail"`
}

type ScriptError struct{ Result ScriptResult }

func (e *ScriptError) Error() string {
	return fmt.Sprintf("the script exited %d", e.Result.ExitCode)
}

// Script runs a file of the Quest folder with an environment that holds only PATH and a temp HOME.
func (h *Host) Script(ctx context.Context, path string, args ...string) (ScriptResult, error) {
	cmd := exec.CommandContext(ctx, filepath.Join(h.dir, path), args...)
	cmd.Dir = h.dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + h.home}
	var stdout, stderr tailWriter
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// The whole group is killed, so nothing the script started outlives its time.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = waitDelay
	err := cmd.Run()
	r := ScriptResult{StdoutTail: lastBytes(string(stdout)), StderrTail: lastBytes(string(stderr))}
	var exit *exec.ExitError
	switch {
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		return r, nil
	case errors.As(err, &exit):
		r.ExitCode = exit.ExitCode()
	// The exit codes a shell gives for a file that is not there or may not be run.
	case errors.Is(err, fs.ErrNotExist):
		r.ExitCode, r.StderrTail = 127, err.Error()
	case errors.Is(err, fs.ErrPermission):
		r.ExitCode, r.StderrTail = 126, err.Error()
	default:
		return r, err
	}
	return r, &ScriptError{Result: r}
}

type tailWriter []byte

func (w *tailWriter) Write(p []byte) (int, error) {
	*w = append(*w, p...)
	if len(*w) > 2*tailBytes {
		*w = append((*w)[:0], (*w)[len(*w)-tailBytes-1:]...)
	}
	return len(p), nil
}
