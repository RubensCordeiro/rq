package stack

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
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
		return s.explainClash(ctx, p, ce.Tail, upErr)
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

func (s Stack) explainClash(ctx context.Context, p Project, tail string, upErr error) error {
	subnets, err := s.quest.LabNetworks()
	if err != nil || len(subnets) == 0 {
		return upErr
	}
	if existing, err := s.engine.Networks(ctx); err == nil {
		if clashes, err := Clashes(subnets, existing, p.Name); err == nil && len(clashes) > 0 {
			c := firstNamed(clashes, func(c Clash) string { return p.Name + "_" + c.Lab.Name }, tail)
			return fmt.Errorf("the lab subnet %s is taken by the Docker network %s, which uses %s. A VPN may use it too", c.Lab.Subnet, c.Other.Name, c.Subnet)
		}
	}
	taken := firstNamed(subnets, func(n practice.LabNetwork) string { return p.Name + "_" + n.Name }, tail)
	return fmt.Errorf("the lab subnet %s is taken: another network may be using it, such as another Docker network or a VPN", taken.Subnet)
}

func firstNamed[T any](items []T, network func(T) string, tail string) T {
	for _, item := range items {
		if errorNamesNetwork(tail, network(item)) {
			return item
		}
	}
	return items[0]
}

func errorNamesNetwork(tail, network string) bool {
	return regexp.MustCompile(`(^|[^\w-])` + regexp.QuoteMeta(network) + `($|[^\w-])`).MatchString(tail)
}

type Clash struct {
	Lab    practice.LabNetwork
	Other  NetworkInfo
	Subnet string
}

func Clashes(lab []practice.LabNetwork, existing []NetworkInfo, project string) ([]Clash, error) {
	var out []Clash
	for _, l := range lab {
		mine, err := netip.ParsePrefix(l.Subnet)
		if err != nil {
			return nil, fmt.Errorf("the subnet %q of the lab network %s is not a subnet", l.Subnet, l.Name)
		}
		for _, n := range existing {
			if n.Project == project {
				continue
			}
			for _, sub := range n.Subnets {
				if other, err := netip.ParsePrefix(sub); err == nil && other.Overlaps(mine) {
					out = append(out, Clash{Lab: l, Other: n, Subnet: sub})
				}
			}
		}
	}
	return out, nil
}

func logReport(p Project, service, logs string) string {
	return fmt.Sprintf("Its last %d log lines:\n%s\n\nSee the logs:\n  docker compose -p %s logs %s",
		logTailLines, tailLines(logs, logTailLines), p.Name, service)
}
