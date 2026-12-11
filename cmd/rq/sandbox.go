package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack"
)

const defaultWaitSeconds = 60

func waitFlag(fs *flag.FlagSet, a *Args) {
	a.WaitTimeout = defaultWaitSeconds
	fs.Func("wait-timeout", "", func(v string) error {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return fmt.Errorf("--wait-timeout needs a number of seconds above 0")
		}
		a.WaitTimeout, a.WaitSet = n, true
		return nil
	})
}

var sandboxCommand = command{
	name:      "sandbox",
	summary:   "start, stop or reset the Quest's containers (rq sandbox up|down|reset)",
	needsRepo: true,
	needsLock: true,
	flags: func(fs *flag.FlagSet, a *Args) {
		waitFlag(fs, a)
		yesFlag(fs, a)
		unsafeFlag(fs, a)
	},
	run: runSandbox,
}

var startCommand = command{
	name:      "start",
	summary:   "start the Sandbox and your app",
	needsRepo: true,
	needsLock: true,
	flags: func(fs *flag.FlagSet, a *Args) {
		waitFlag(fs, a)
		unsafeFlag(fs, a)
	},
	run: runStart,
}

type questStack struct {
	quest    practice.Quest
	project  stack.Project
	sandbox  []string
	machines []practice.Machine
	hasApp   bool
	waitTime time.Duration
	waitSet  bool
}

func (q questStack) profiles(extra ...string) stack.Project {
	p := q.project
	p.Profiles = append(slices.Clone(q.sandbox), extra...)
	return p
}

func runSandbox(ctx context.Context, env Env, args Args) (Report, error) {
	if len(args.Pos) != 1 || !slices.Contains([]string{"up", "down", "reset"}, args.Pos[0]) {
		return Report{}, playerError("usage: rq sandbox up|down|reset")
	}
	if args.Pos[0] != "up" && args.WaitSet {
		return Report{}, playerError("--wait-timeout is for rq sandbox up and rq start")
	}
	if args.Pos[0] != "down" {
		if _, err := checkIntegrity(env, args); err != nil {
			return Report{}, err
		}
	}
	q, err := loadQuestStack(env, args)
	if err != nil {
		return Report{}, err
	}
	if args.Pos[0] == "reset" {
		return labReset(ctx, env, q, args)
	}
	if args.Pos[0] == "up" && len(q.machines) > 0 {
		return labUp(ctx, env, q)
	}
	if args.Pos[0] == "up" && len(q.sandbox) == 0 {
		return Report{Text: "This Quest has no Sandbox services.", Fields: q.fields("")}, nil
	}
	eng, err := readyEngine(ctx, env)
	if err != nil {
		return Report{}, err
	}
	if args.Pos[0] == "down" {
		extra := []string{}
		if q.hasApp {
			extra = []string{"app", "test"}
		}
		if err := eng.Down(ctx, q.profiles(extra...), false); err != nil {
			return Report{}, err
		}
		return Report{Text: "Sandbox is down.", Fields: q.fields("")}, nil
	}
	warnLowMemory(ctx, env, eng, q.quest)
	if err := newStack(env, eng, q).Up(ctx, q.profiles(), stack.UpOpts{WaitTimeout: q.waitTime}); err != nil {
		return Report{}, err
	}
	return Report{Text: "Sandbox is up.", Fields: q.fields("")}, nil
}

func runStart(ctx context.Context, env Env, args Args) (Report, error) {
	if len(args.Pos) != 0 {
		return Report{}, playerError("usage: rq start [--wait-timeout <s>]")
	}
	if _, err := checkIntegrity(env, args); err != nil {
		return Report{}, err
	}
	q, err := loadQuestStack(env, args)
	if err != nil {
		return Report{}, err
	}
	if len(q.machines) > 0 {
		r, err := labUp(ctx, env, q)
		if err == nil {
			r.Text += "\nYour code is in challenge/starter, mounted at /work. Run rq box for a shell."
		}
		return r, err
	}
	if !q.hasApp {
		return Report{}, playerError("quests/%s has no challenge folder, so there is no app to start", q.quest.Folder)
	}
	eng, err := readyEngine(ctx, env)
	if err != nil {
		return Report{}, err
	}
	warnLowMemory(ctx, env, eng, q.quest)
	if err := newStack(env, eng, q).MakeRoom(ctx, q.project.Name); err != nil {
		return Report{}, err
	}
	if len(q.sandbox) > 0 {
		fmt.Fprintln(env.Progress(), "Starting the Sandbox...")
		if err := eng.Up(ctx, q.profiles(), stack.UpOpts{WaitTimeout: q.waitTime}); err != nil {
			return Report{}, err
		}
	}
	fmt.Fprintln(env.Progress(), "Starting your app...")
	p := q.profiles("app")
	if err := eng.Up(ctx, p, stack.UpOpts{Services: []string{"app"}, WaitTimeout: q.waitTime}); err != nil {
		return Report{}, err
	}
	containers, err := eng.Ps(ctx, p)
	if err != nil {
		return Report{}, err
	}
	appURL := appURLOf(containers)
	text := "App is up."
	if appURL != "" {
		text = "App is up: " + appURL
	}
	return Report{Text: text, Fields: q.fields(appURL)}, nil
}

func labUp(ctx context.Context, env Env, q questStack) (Report, error) {
	eng, err := readyEngine(ctx, env)
	if err != nil {
		return Report{}, err
	}
	warnLowMemory(ctx, env, eng, q.quest)
	s := newStack(env, eng, q)
	var wait time.Duration
	if q.waitSet {
		wait = q.waitTime
	}
	if err := s.UpLab(ctx, q.profiles(), wait); err != nil {
		return Report{}, err
	}
	networks, err := q.quest.LabNetworks()
	if err != nil {
		return Report{}, err
	}
	var lines []string
	machines := []map[string]any{}
	for _, m := range q.machines {
		line, addresses, first := m.Name+" up", map[string]string{}, ""
		for _, a := range m.Addresses() {
			line += " " + a.IP
			addresses[a.Network] = a.IP
			if first == "" {
				first = a.IP
			}
		}
		lines = append(lines, line)
		machines = append(machines, map[string]any{"name": m.Name, "address": first, "addresses": addresses, "status": "up", "door": stack.HasDoor(m)})
	}
	nets := []map[string]string{}
	for _, n := range networks {
		nets = append(nets, map[string]string{"name": n.Name, "subnet": n.Subnet})
	}
	fields := map[string]any{"project": q.project.Name, "networks": nets, "machines": machines, "known_hosts": s.KnownHostsFile()}
	return Report{Text: strings.Join(lines, "\n"), Fields: fields}, nil
}

func newStack(env Env, eng stack.Engine, q questStack) stack.Stack {
	s := stack.NewStack(eng, env.Repo, q.quest)
	s.Removed = func(project string) {
		*env.stopped = append(*env.stopped, project)
		fmt.Fprintf(env.Progress(), "Removed the containers of %s to make room. Its volumes are kept.\n", project)
	}
	if env.ResetBudget > 0 {
		s.ResetBudget = env.ResetBudget
	}
	return s
}

func readyEngine(ctx context.Context, env Env) (stack.Engine, error) {
	eng := env.engine()
	if _, err := eng.Version(ctx); err != nil {
		return nil, err
	}
	return eng, nil
}

func (q questStack) fields(appURL string) map[string]any {
	return map[string]any{"project": q.project.Name, "app_url": appURL}
}

func appURLOf(containers []stack.Container) string {
	for _, c := range containers {
		if c.Service != "app" {
			continue
		}
		for _, pub := range c.Publishers {
			if pub.PublishedPort == 0 {
				continue
			}
			host := pub.URL
			switch host {
			case "", "0.0.0.0":
				host = "127.0.0.1"
			case "::":
				host = "::1"
			}
			return "http://" + net.JoinHostPort(host, strconv.Itoa(pub.PublishedPort))
		}
	}
	return ""
}

func composeProject(folder string) string { return "rq-" + folder }

func loadQuestStack(env Env, args Args) (questStack, error) {
	quest, err := env.Repo.ResolveQuest(env.Quest, env.Cwd)
	if err != nil {
		return questStack{}, err
	}
	services, err := quest.Services()
	if err != nil {
		return questStack{}, err
	}
	machines, err := quest.Machines()
	if err != nil {
		return questStack{}, err
	}
	return questStack{
		quest: quest,
		project: stack.Project{
			Name:  composeProject(quest.Folder),
			Files: []string{quest.ComposeFile()},
		},
		sandbox:  services,
		machines: machines,
		hasApp:   quest.HasChallenge(),
		waitTime: time.Duration(args.WaitTimeout) * time.Second,
		waitSet:  args.WaitSet,
	}, nil
}
