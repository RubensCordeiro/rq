package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/RubensCordeiro/rq/internal/stack"
	"go.yaml.in/yaml/v3"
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
	summary:   "start or stop the Quest's containers (rq sandbox up|down)",
	needsRepo: true,
	needsLock: true,
	flags:     waitFlag,
	run:       runSandbox,
}

var startCommand = command{
	name:      "start",
	summary:   "start the Sandbox and your app",
	needsRepo: true,
	needsLock: true,
	flags:     waitFlag,
	run:       runStart,
}

type questStack struct {
	folder   string
	project  stack.Project
	sandbox  []string
	hasApp   bool
	waitTime time.Duration
}

func (q questStack) profiles(extra ...string) stack.Project {
	p := q.project
	p.Profiles = append(slices.Clone(q.sandbox), extra...)
	return p
}

func runSandbox(ctx context.Context, env Env, args Args) (Report, error) {
	if len(args.Pos) != 1 || (args.Pos[0] != "up" && args.Pos[0] != "down") {
		return Report{}, playerError("usage: rq sandbox up|down")
	}
	if args.Pos[0] == "down" && args.WaitSet {
		return Report{}, playerError("--wait-timeout is for rq sandbox up and rq start")
	}
	q, err := loadQuestStack(env, args)
	if err != nil {
		return Report{}, err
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
	if err := eng.Up(ctx, q.profiles(), stack.UpOpts{WaitTimeout: q.waitTime}); err != nil {
		return Report{}, err
	}
	return Report{Text: "Sandbox is up.", Fields: q.fields("")}, nil
}

func runStart(ctx context.Context, env Env, args Args) (Report, error) {
	if len(args.Pos) != 0 {
		return Report{}, playerError("usage: rq start [--wait-timeout <s>]")
	}
	q, err := loadQuestStack(env, args)
	if err != nil {
		return Report{}, err
	}
	if !q.hasApp {
		return Report{}, playerError("quests/%s has no challenge folder, so there is no app to start", q.folder)
	}
	eng, err := readyEngine(ctx, env)
	if err != nil {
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
			if host == "" || host == "0.0.0.0" {
				host = "127.0.0.1"
			} else if host == "::" {
				host = "::1"
			}
			return "http://" + net.JoinHostPort(host, strconv.Itoa(pub.PublishedPort))
		}
	}
	return ""
}

func loadQuestStack(env Env, args Args) (questStack, error) {
	folder, err := resolveQuestFolder(env)
	if err != nil {
		return questStack{}, err
	}
	dir := filepath.Join(env.RepoDir, "quests", folder)
	data, err := os.ReadFile(filepath.Join(dir, "quest.yml"))
	if err != nil {
		return questStack{}, &ExitError{Code: exitFault, Msg: fmt.Sprintf("cannot read quests/%s/quest.yml: %v", folder, err), Err: err}
	}
	var qy struct {
		Services []string `yaml:"services"`
	}
	if err := yaml.Unmarshal(data, &qy); err != nil {
		return questStack{}, &ExitError{Code: exitFault, Msg: fmt.Sprintf("quests/%s/quest.yml is not valid: %v", folder, err), Err: err}
	}
	info, err := os.Stat(filepath.Join(dir, "challenge"))
	return questStack{
		folder: folder,
		project: stack.Project{
			Name:  "rq-" + folder,
			Files: []string{filepath.Join(dir, "compose.yml")},
		},
		sandbox:  qy.Services,
		hasApp:   err == nil && info.IsDir(),
		waitTime: time.Duration(args.WaitTimeout) * time.Second,
	}, nil
}
