package stack

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	defaultWaitTimeout = 120 * time.Second
	logTailLines       = 20
	minComposeMajor    = 2
	waitDelay          = 3 * time.Second
)

var scrubbedEnv = []string{
	"COMPOSE_FILE=", "COMPOSE_PROJECT_NAME=", "COMPOSE_PROFILES=",
	"RQ_KEYS_DIR=", "RQ_UID=", "RQ_GID=", "RQ_TESTER_SUDO_",
}

type CLI struct {
	environ []string
	verbose io.Writer
}

func NewCLI(environ []string, verbose io.Writer) *CLI {
	return &CLI{environ: scrub(environ), verbose: verbose}
}

var _ Engine = (*CLI)(nil)

func scrub(environ []string) []string {
	out := make([]string, 0, len(environ))
next:
	for _, kv := range environ {
		for _, name := range scrubbedEnv {
			if strings.HasPrefix(kv, name) {
				continue next
			}
		}
		out = append(out, kv)
	}
	return out
}

func (c *CLI) Up(ctx context.Context, p Project, o UpOpts) error {
	timeout := o.WaitTimeout
	if timeout <= 0 {
		timeout = defaultWaitTimeout
	}
	secs := int((timeout + time.Second - 1) / time.Second)
	rest := []string{"-d", "--wait", "--wait-timeout", strconv.Itoa(secs)}
	if o.ForceRecreate {
		rest = append(rest, "--force-recreate")
	}
	rest = append(rest, o.Services...)
	_, out, exit, err := c.compose(ctx, p, "up", rest...)
	if err != nil || exit == 0 {
		return err
	}
	logs := []string{}
	if len(o.Services) == 0 {
		logs = append(logs, fmt.Sprintf("docker compose -p %s logs", p.Name))
	}
	for _, s := range o.Services {
		logs = append(logs, fmt.Sprintf("docker compose -p %s logs %s", p.Name, s))
	}
	return &CommandError{Op: "up", Exit: exit, Tail: tailLines(out, logTailLines), Logs: logs}
}

func (c *CLI) Down(ctx context.Context, p Project, volumes bool) error {
	var rest []string
	if volumes {
		rest = append(rest, "-v", "--remove-orphans")
	}
	_, out, exit, err := c.compose(ctx, p, "down", rest...)
	if err != nil || exit == 0 {
		return err
	}
	return &CommandError{Op: "down", Exit: exit, Tail: tailLines(out, logTailLines)}
}

func (c *CLI) Stop(ctx context.Context, p Project, services ...string) error {
	_, out, exit, err := c.compose(ctx, p, "stop", services...)
	if err != nil || exit == 0 {
		return err
	}
	return &CommandError{Op: "stop", Exit: exit, Tail: tailLines(out, logTailLines)}
}

func (c *CLI) RemoveProject(ctx context.Context, name string) error {
	filter := "label=" + projectLabel + name
	containers, err := c.output(ctx, "ps", "-aq", "--filter", filter)
	if err != nil {
		return err
	}
	if ids := strings.Fields(containers); len(ids) > 0 {
		if _, err := c.output(ctx, append([]string{"stop"}, ids...)...); err != nil {
			return err
		}
		if _, err := c.output(ctx, append([]string{"rm"}, ids...)...); err != nil {
			return err
		}
	}
	networks, err := c.output(ctx, "network", "ls", "-q", "--filter", filter)
	if err != nil {
		return err
	}
	if ids := strings.Fields(networks); len(ids) > 0 {
		_, err = c.output(ctx, append([]string{"network", "rm"}, ids...)...)
	}
	return err
}

func (c *CLI) Run(ctx context.Context, p Project, o RunOpts) (int, error) {
	rest := []string{"--rm", "--no-deps", "-T"}
	keys := make([]string, 0, len(o.Env))
	for k := range o.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		rest = append(rest, "-e", k+"="+o.Env[k])
	}
	for _, m := range o.Mounts {
		rest = append(rest, "-v", m)
	}
	if o.User != "" {
		rest = append(rest, "--user", o.User)
	}
	if o.Name != "" {
		rest = append(rest, "--name", o.Name)
	}
	rest = append(rest, o.Service)
	rest = append(rest, o.Args...)
	args, dir, err := composeArgs(p, "run", rest...)
	if err != nil {
		return 0, err
	}
	stdout, stderr := o.Stdout, o.Stderr
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	return c.execInput(ctx, dir, p.Env, args, nil, stdout, stderr)
}

func (c *CLI) Ps(ctx context.Context, p Project) ([]Container, error) {
	out, errOut, exit, err := c.compose(ctx, p, "ps", "-a", "--format", "json")
	if err != nil {
		return nil, err
	}
	if exit != 0 {
		return nil, &CommandError{Op: "ps", Exit: exit, Tail: tailLines(errOut, logTailLines)}
	}
	return parsePs([]byte(out))
}

func (c *CLI) Logs(ctx context.Context, p Project, service string, lines int) (string, error) {
	out, errOut, exit, err := c.compose(ctx, p, "logs", "--no-color", "--no-log-prefix", "--tail", strconv.Itoa(lines), service)
	if err != nil {
		return "", err
	}
	if exit != 0 {
		return "", &CommandError{Op: "logs", Exit: exit, Tail: tailLines(errOut, logTailLines)}
	}
	return out, nil
}

func (c *CLI) Version(ctx context.Context) (EngineInfo, error) {
	if _, err := exec.LookPath("docker"); err != nil {
		return EngineInfo{}, &Problem{Kind: DockerMissing}
	}
	var out, errOut bytes.Buffer
	exit, err := c.exec(ctx, "", []string{"docker", "info", "--format", "{{.ServerVersion}}"}, &out, &errOut)
	if err != nil {
		return EngineInfo{}, err
	}
	info := EngineInfo{Docker: strings.TrimSpace(out.String())}
	if exit != 0 || info.Docker == "" {
		return EngineInfo{}, &Problem{Kind: EngineUnreachable, Detail: lastLine(errOut.String())}
	}

	out.Reset()
	errOut.Reset()
	exit, err = c.exec(ctx, "", []string{"docker", "compose", "version", "--short"}, &out, &errOut)
	if err != nil {
		return EngineInfo{}, err
	}
	if exit != 0 {
		return EngineInfo{}, &Problem{Kind: ComposeMissing, Detail: lastLine(errOut.String())}
	}
	info.Compose = strings.TrimPrefix(strings.TrimSpace(out.String()), "v")
	major, ok := majorOf(info.Compose)
	if !ok {
		return EngineInfo{}, &Problem{Kind: ComposeMissing, Detail: fmt.Sprintf("unreadable version %q", info.Compose)}
	}
	if major < minComposeMajor {
		return EngineInfo{}, &Problem{Kind: ComposeTooOld, Detail: fmt.Sprintf("found %s, need 2 or newer", info.Compose)}
	}
	return info, nil
}

func (c *CLI) compose(ctx context.Context, p Project, verb string, rest ...string) (stdout, stderr string, exit int, err error) {
	args, dir, err := composeArgs(p, verb, rest...)
	if err != nil {
		return "", "", 0, err
	}
	var out, errOut bytes.Buffer
	exit, err = c.execInput(ctx, dir, p.Env, args, nil, &out, &errOut)
	return out.String(), errOut.String(), exit, err
}

func composeArgs(p Project, verb string, rest ...string) (args []string, dir string, err error) {
	if p.Name == "" {
		return nil, "", errors.New("stack: project name is empty")
	}
	if len(p.Files) == 0 {
		return nil, "", errors.New("stack: project has no compose files")
	}
	args = []string{"docker", "compose", "-p", p.Name}
	for _, f := range p.Files {
		if !filepath.IsAbs(f) {
			return nil, "", fmt.Errorf("stack: compose file %q is not an absolute path", f)
		}
		args = append(args, "-f", f)
	}
	for _, prof := range p.Profiles {
		args = append(args, "--profile", prof)
	}
	args = append(args, "--progress", "plain", verb)
	args = append(args, rest...)
	return args, filepath.Dir(p.Files[0]), nil
}

func (c *CLI) exec(ctx context.Context, dir string, args []string, stdout, stderr io.Writer) (int, error) {
	return c.execInput(ctx, dir, nil, args, nil, stdout, stderr)
}

func (c *CLI) execInput(ctx context.Context, dir string, env, args []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if c.verbose != nil {
		fmt.Fprintln(c.verbose, envPrefix(env)+shellLine(args))
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	// docker runs compose as a child, which keeps the output pipes open after docker is killed.
	cmd.WaitDelay = waitDelay
	cmd.Dir = dir
	cmd.Env = append(slices.Clip(c.environ), env...)
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	if err == nil {
		return 0, nil
	}
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() >= 0 {
		return ee.ExitCode(), nil
	}
	return 0, fmt.Errorf("cannot run docker: %w", err)
}

func shellLine(args []string) string {
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = shellQuote(a)
	}
	return strings.Join(parts, " ")
}

func envPrefix(env []string) string {
	var b strings.Builder
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		b.WriteString(name + "=" + shellQuote(value) + " ")
	}
	return b.String()
}

func shellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-./:=,@%+") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func majorOf(v string) (int, bool) {
	end := 0
	for end < len(v) && v[end] >= '0' && v[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(v[:end])
	return n, err == nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		return strings.TrimSpace(s[i+1:])
	}
	return s
}
