package stack

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

type HostCmd struct {
	Path       string
	Args       []string
	Dir        string
	DockerHost string
	Home       string
	Terminal   bool
	Stdin      io.Reader
	Stdout     io.Writer
	Stderr     io.Writer
}

func hostEnv(c HostCmd) []string {
	env := []string{
		"DOCKER_HOST=" + c.DockerHost,
		"PATH=" + filepath.Dir(c.Path) + ":/usr/bin:/bin",
		"HOME=" + c.Home,
	}
	if !c.Terminal {
		env = append(env, "TF_IN_AUTOMATION=1", "TF_INPUT=0")
	}
	return env
}

func RunHost(ctx context.Context, c HostCmd) (int, error) {
	cmd := exec.Command(c.Path, c.Args...)
	cmd.Dir = c.Dir
	cmd.Env = hostEnv(c)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.Stdin, c.Stdout, c.Stderr
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("cannot run %s: %w", filepath.Base(c.Path), err)
	}
	done := make(chan struct{})
	forwarded := make(chan struct{})
	go func() {
		defer close(forwarded)
		select {
		case <-ctx.Done():
			// A terminal already sends Ctrl-C to the tool; a second one would make it quit at once.
			if !c.Terminal {
				_ = cmd.Process.Signal(os.Interrupt)
			}
		case <-done:
		}
	}()
	err := cmd.Wait()
	close(done)
	<-forwarded
	if err == nil {
		return 0, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal()), nil
		}
		return ee.ExitCode(), nil
	}
	return 0, fmt.Errorf("cannot run %s: %w", filepath.Base(c.Path), err)
}

const localOnly = "rq tool supports a local engine only"

func Endpoint(ctx context.Context, getenv func(string) string) (string, error) {
	endpoint := strings.TrimSpace(getenv("DOCKER_HOST"))
	if endpoint == "" {
		out, err := exec.CommandContext(ctx, "docker", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}").Output()
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			return "", fmt.Errorf("cannot read the Docker endpoint from docker context inspect: %w", err)
		}
		endpoint = strings.TrimSpace(string(out))
	}
	path, ok := strings.CutPrefix(endpoint, "unix://")
	if !ok {
		return "", fmt.Errorf("the Docker endpoint is %q. %s", endpoint, localOnly)
	}
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("the Docker endpoint is %s but there is no socket there. %s", endpoint, localOnly)
	}
	return endpoint, nil
}
