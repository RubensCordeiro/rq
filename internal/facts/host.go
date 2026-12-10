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

type Host struct {
	dir     string
	home    string
	engine  stack.Engine
	project string
	quest   string
	refused error

	scriptTime time.Duration
}

func (h *Host) Container(ctx context.Context, name string) (string, error) {
	if strings.HasPrefix(name, tryPrefix) {
		return name, nil
	}
	info, err := h.engine.Inspect(ctx, name)
	// A missing label reads as "", so an empty expected value would match every unlabelled container.
	labelled := func(label, want string) bool { return want != "" && info.Labels[label] == want }
	if err == nil && (labelled(stack.ProjectLabel, h.project) || labelled(questLabel, h.quest)) {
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

func (h *Host) Script(ctx context.Context, path string, args ...string) (ScriptResult, error) {
	file, err := h.challengeFile(path)
	if err != nil {
		return ScriptResult{}, err
	}
	cmd := exec.CommandContext(ctx, file, args...)
	cmd.Dir = h.dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + h.home}
	var stdout, stderr tailWriter
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// On timeout the children must die too. What a script leaves running after it exits is not killed.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = waitDelay
	began := time.Now()
	err = cmd.Run()
	h.scriptTime += time.Since(began)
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

func (h *Host) challengeFile(path string) (string, error) {
	root, file := filepath.Join(h.dir, "challenge"), filepath.Join(h.dir, path)
	outside := fmt.Errorf("the script %q is outside challenge/", path)
	if filepath.IsAbs(path) || !within(root, file) {
		return "", outside
	}
	target, err := filepath.EvalSymlinks(file)
	// A file that is missing or closed to us cannot run, and running it reports that as the Player's failure.
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
		return file, nil
	}
	if err != nil {
		return "", err
	}
	if root, err = filepath.EvalSymlinks(root); err != nil {
		return "", err
	}
	if !within(root, target) {
		return "", outside
	}
	return file, nil
}

func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != "." && filepath.IsLocal(rel)
}

type tailWriter []byte

func (w *tailWriter) Write(p []byte) (int, error) {
	*w = append(*w, p...)
	if len(*w) > 2*tailBytes {
		*w = append((*w)[:0], (*w)[len(*w)-tailBytes-1:]...)
	}
	return len(p), nil
}
