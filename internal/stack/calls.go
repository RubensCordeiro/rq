package stack

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

func (c *CLI) Exec(ctx context.Context, container string, o ExecOpts) (int, error) {
	args := []string{"docker", "exec"}
	if o.User != "" {
		args = append(args, "-u", o.User)
	}
	if o.Workdir != "" {
		args = append(args, "-w", o.Workdir)
	}
	if o.Stdin != nil {
		args = append(args, "-i")
	}
	if o.TTY {
		args = append(args, "-t")
	}
	args = append(args, container)
	args = append(args, o.Cmd...)
	stdout, stderr := o.Stdout, o.Stderr
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	head := &headWriter{}
	// An interactive shell needs the real stderr file, so Docker's own errors cannot be captured here.
	if !o.TTY {
		stderr = io.MultiWriter(stderr, head)
	}
	exit, err := c.execInput(ctx, "", nil, args, o.Stdin, stdout, stderr)
	if err != nil {
		return 0, err
	}
	// docker exits 1 both when it fails and when the command does; only its own message tells them apart.
	if exit == 1 && dockerFailed(head.String()) {
		return 0, fmt.Errorf("docker exec failed: %s", lastLine(head.String()))
	}
	return exit, nil
}

func (c *CLI) Network(ctx context.Context, op NetOp, network, container string) error {
	_, err := c.output(ctx, "network", string(op), network, container)
	if err != nil && op == NetDisconnect && strings.Contains(err.Error(), "is not connected to network") {
		return nil
	}
	return err
}

// Kill also removes the container. One that is already gone is not an error.
func (c *CLI) Kill(ctx context.Context, container string) error {
	// An ended container cannot be killed but may still have to be removed.
	_, _ = c.output(ctx, "kill", container)
	_, err := c.output(ctx, "rm", "-f", container)
	if err != nil && (strings.Contains(err.Error(), "No such container") || strings.Contains(err.Error(), "is already in progress")) {
		return nil
	}
	return err
}

func (c *CLI) ContainerLogs(ctx context.Context, container string, lines int) (string, error) {
	// docker keeps the two streams of a container apart; one writer for both keeps their order.
	var out bytes.Buffer
	exit, err := c.exec(ctx, "", []string{"docker", "logs", "--tail", strconv.Itoa(lines), container}, &out, &out)
	if err != nil {
		return "", err
	}
	if exit != 0 {
		return "", fmt.Errorf("docker logs failed (exit %d): %s", exit, lastLine(out.String()))
	}
	return out.String(), nil
}

const inspectFormat = `{"image":{{json .Image}},"state":{{json .State.Status}},"oomKilled":{{json .State.OOMKilled}},` +
	`"health":{{if .State.Health}}{{json .State.Health.Status}}{{else}}""{{end}},"labels":{{json .Config.Labels}}}`

func (c *CLI) Inspect(ctx context.Context, container string) (ContainerInfo, error) {
	out, err := c.output(ctx, "inspect", "--type", "container", "--format", inspectFormat, container)
	if err != nil {
		return ContainerInfo{}, err
	}
	var info ContainerInfo
	if err := json.Unmarshal([]byte(out), &info); err != nil {
		return ContainerInfo{}, fmt.Errorf("cannot read docker inspect: %w", err)
	}
	return info, nil
}

func (c *CLI) Projects(ctx context.Context) ([]ProjectInfo, error) {
	out, err := c.output(ctx, "compose", "ls", "-a", "--format", "json")
	if err != nil {
		return nil, err
	}
	type listed struct{ Name, Status, ConfigFiles string }
	list, err := parseList[listed]([]byte(out))
	if err != nil {
		return nil, fmt.Errorf("cannot read docker compose ls output: %w", err)
	}
	var projects []ProjectInfo
	for _, p := range list {
		projects = append(projects, ProjectInfo{Name: p.Name, Status: p.Status, Files: strings.Split(p.ConfigFiles, ",")})
	}
	return projects, nil
}

var dockerFailures = []string{
	"Error response from daemon:",
	"Cannot connect to the Docker daemon",
	"failed to connect to the docker API",
}

func dockerFailed(stderr string) bool {
	return slices.ContainsFunc(dockerFailures, func(prefix string) bool { return strings.HasPrefix(stderr, prefix) })
}

const headBytes = 1024

type headWriter struct{ bytes.Buffer }

func (w *headWriter) Write(p []byte) (int, error) {
	w.Buffer.Write(p[:min(len(p), headBytes-w.Len())])
	return len(p), nil
}
