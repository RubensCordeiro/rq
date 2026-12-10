package stack

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/RubensCordeiro/rq/internal/practice"
)

const resetBudget = 60 * time.Second

func (s Stack) Reset(ctx context.Context, p Project) error {
	p, err := s.prepareLab(p)
	if err != nil {
		return err
	}
	machines, err := s.quest.Machines()
	if err != nil {
		return err
	}
	egress, err := s.quest.NetworkName(p.Name, "egress")
	if err != nil {
		return err
	}
	limited, cancel := context.WithTimeout(ctx, s.ResetBudget)
	defer cancel()
	err = s.recreate(limited, p, machines, egress)
	if err != nil && ctx.Err() == nil && errors.Is(limited.Err(), context.DeadlineExceeded) {
		return s.tooSlow(ctx, p, machines)
	}
	return err
}

func (s Stack) recreate(ctx context.Context, p Project, machines []practice.Machine, egress string) error {
	var services []string
	for _, m := range machines {
		services = append(services, m.Name)
	}
	if err := s.engine.Up(ctx, p, UpOpts{Services: services, ForceRecreate: true, WaitTimeout: s.ResetBudget}); err != nil {
		return s.explainUpFailure(ctx, p, err)
	}
	if err := s.KnownHosts(ctx, keyMounted(machines)); err != nil {
		return err
	}
	return s.offline(ctx, egress)
}

func (s Stack) Offline(ctx context.Context, p Project) error {
	egress, err := s.quest.NetworkName(p.Name, "egress")
	if err != nil {
		return err
	}
	return s.offline(ctx, egress)
}

func (s Stack) offline(ctx context.Context, egress string) error {
	return s.engine.Network(ctx, NetDisconnect, egress, containerPrefix+"box")
}

func (s Stack) Running(ctx context.Context, p Project) (ready, none bool, err error) {
	machines, err := s.quest.Machines()
	if err != nil {
		return false, false, err
	}
	containers, err := s.engine.Ps(ctx, p)
	if err != nil {
		return false, false, err
	}
	ready = true
	for _, m := range machines {
		if !slices.ContainsFunc(containers, func(c Container) bool { return c.Service == m.Name && c.ready() }) {
			ready = false
		}
	}
	return ready, len(containers) == 0, nil
}

func (s Stack) tooSlow(ctx context.Context, p Project, machines []practice.Machine) error {
	// If ps fails, every machine counts as not ready.
	containers, _ := s.engine.Ps(ctx, p)
	var slow []string
	for _, m := range machines {
		if !slices.ContainsFunc(containers, func(c Container) bool { return c.Service == m.Name && c.ready() }) {
			slow = append(slow, m.Name)
		}
	}
	// With every machine ready, the time went into the steps on the box.
	if len(slow) == 0 {
		slow = []string{"box"}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "reset took longer than %g s: %s was too slow", s.ResetBudget.Seconds(), strings.Join(slow, ", "))
	for _, name := range slow {
		if logs, err := s.engine.Logs(ctx, p, name, logTailLines); err == nil {
			b.WriteString("\n\n" + name + ": " + logReport(p, name, logs))
		}
	}
	return errors.New(b.String())
}
