package stack

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/RubensCordeiro/rq/internal/practice"
)

const (
	firstLabWait = 300 * time.Second
	labWait      = 60 * time.Second
)

func (s Stack) KnownHostsFile() string { return filepath.Join(s.keysDir(), "known_hosts") }

func (s Stack) UpLab(ctx context.Context, p Project, wait time.Duration) error {
	if err := s.MakeRoom(ctx, p.Name); err != nil {
		return err
	}
	p, err := s.prepareLab(p)
	if err != nil {
		return err
	}
	if wait <= 0 {
		wait = labWait
		if _, err := os.Stat(s.KnownHostsFile()); errors.Is(err, os.ErrNotExist) {
			wait = firstLabWait
		}
	}
	if err := s.engine.Up(ctx, p, UpOpts{WaitTimeout: wait}); err != nil {
		return s.explainUpFailure(ctx, p, err)
	}
	machines, err := s.quest.Machines()
	if err != nil {
		return err
	}
	return s.KnownHosts(ctx, keyMounted(machines))
}

func (s Stack) prepareLab(p Project) (Project, error) {
	if _, err := s.Keys(); err != nil {
		return p, err
	}
	env, err := s.ComposeEnv()
	if err != nil {
		return p, err
	}
	p.Env = append(slices.Clone(p.Env), env...)
	return p, nil
}

// Only the box mounts the key until peers can be marked testable.
func keyMounted(machines []practice.Machine) []practice.Machine {
	var out []practice.Machine
	for _, m := range machines {
		if m.Name == "box" {
			out = append(out, m)
		}
	}
	return out
}

func (c Container) ready() bool { return c.State == "running" && c.Health == "healthy" }

func (s Stack) explainUpFailure(ctx context.Context, p Project, upErr error) error {
	var ce *CommandError
	if errors.As(upErr, &ce) && strings.Contains(ce.Tail, "Pool overlaps") {
		subnet, err := s.quest.LabSubnet()
		if err != nil {
			return upErr
		}
		return fmt.Errorf("the lab subnet %s is taken: another network may be using it, such as another Docker network or a VPN", subnet)
	}
	containers, err := s.engine.Ps(ctx, p)
	if err != nil {
		return upErr
	}
	for _, c := range containers {
		if c.ready() {
			continue
		}
		logs, err := s.engine.Logs(ctx, p, c.Service, logTailLines)
		if err != nil {
			return upErr
		}
		return fmt.Errorf("%w\n\n%s did not turn healthy. %s", upErr, c.Service, logReport(p, c.Service, logs))
	}
	return upErr
}

func logReport(p Project, service, logs string) string {
	return fmt.Sprintf("Its last %d log lines:\n%s\n\nSee the logs:\n  docker compose -p %s logs %s",
		logTailLines, tailLines(logs, logTailLines), p.Name, service)
}
