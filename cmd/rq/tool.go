package main

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/RubensCordeiro/rq/internal/kits"
	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack"
)

var toolCommand = command{
	name:      "tool",
	summary:   "run, fetch and list the host tools a Quest pins",
	needsRepo: true,
	run:       runTool,
}

const (
	toolUsage = "usage: rq tool list | rq tool fetch [<name>] | rq tool <name> [-- <args>...]"
	noTools   = "This Quest pins no host tools."
)

func runTool(ctx context.Context, env Env, args Args) (Report, error) {
	switch {
	case len(args.Pos) == 1 && args.Pos[0] == "list":
		return toolList(env)
	case len(args.Pos) >= 1 && len(args.Pos) <= 2 && args.Pos[0] == "fetch":
		return toolFetch(ctx, env, args.Pos[1:])
	}
	if len(args.Pos) >= 1 && args.Pos[0] != "list" && args.Pos[0] != "fetch" {
		return toolRun(ctx, env, args.Pos[0], args.Pos[1:])
	}
	return Report{}, playerError(toolUsage)
}

func toolRun(ctx context.Context, env Env, name string, toolArgs []string) (Report, error) {
	if env.JSON {
		return Report{}, playerError("rq tool %s has no --json output", name)
	}
	quest, err := env.Repo.ResolveQuest(env.Quest, env.Cwd)
	if err != nil {
		return Report{}, err
	}
	pin, err := kits.FindPin(quest, name)
	if err != nil {
		return Report{}, kitsError(err)
	}
	if engine, err := quest.IsEngine(); err != nil {
		return Report{}, err
	} else if engine {
		release, err := env.Repo.Lock(env.Pid)
		if err != nil {
			return Report{}, err
		}
		defer release()
	}
	build, err := pin.Build()
	if err != nil {
		return Report{}, kitsError(err)
	}
	path := kits.CachePath(env.CacheDir, pin.Name, build)
	switch state, err := kits.Cached(env.CacheDir, pin); {
	case err != nil:
		return Report{}, kitsError(err)
	case state == kits.StateNotFetched:
		return Report{}, &ExitError{Code: exitOffline, Msg: fmt.Sprintf("%s %s is not fetched; run rq tool fetch while online", pin.Name, pin.Version)}
	case state == kits.StateMismatch:
		return Report{}, &ExitError{Code: exitFault, Msg: fmt.Sprintf("the cached %s %s does not match its pin; run rq tool fetch", pin.Name, pin.Version)}
	}
	endpoint, err := stack.Endpoint(ctx, env.Getenv)
	if err != nil {
		return Report{}, err
	}
	if env.Verbose {
		fmt.Fprintf(env.Stderr, "DOCKER_HOST=%s\n", endpoint)
	}
	exit, err := stack.RunHost(ctx, stack.HostCmd{
		Path:       path,
		Args:       toolArgs,
		Dir:        toolDir(quest, env.Cwd),
		DockerHost: endpoint,
		Home:       env.Home,
		Terminal:   env.StdinTTY,
		Stdin:      env.Stdin,
		Stdout:     env.Stdout,
		Stderr:     env.Stderr,
	})
	if err != nil {
		if ctx.Err() != nil {
			return Report{}, nil
		}
		return Report{}, err
	}
	return Report{Exit: exit}, nil
}

func toolDir(quest practice.Quest, cwd string) string {
	if rel, err := filepath.Rel(quest.Dir, cwd); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return cwd
	}
	return filepath.Join(quest.Dir, "challenge", "starter")
}

func toolList(env Env) (Report, error) {
	quest, err := env.Repo.ResolveQuest(env.Quest, env.Cwd)
	if err != nil {
		return Report{}, err
	}
	pins, err := kits.Pins(quest)
	if err != nil {
		return Report{}, kitsError(err)
	}
	tools := []map[string]any{}
	var text strings.Builder
	for _, p := range pins {
		status := toolStatus(env, p)
		tools = append(tools, map[string]any{"name": p.Name, "version": p.Version, "status": status})
		fmt.Fprintf(&text, "%-8s %-10s %s\n", p.Name, p.Version, status)
	}
	if len(pins) == 0 {
		text.WriteString(noTools)
	}
	return Report{Text: text.String(), Fields: map[string]any{"quest": quest.Folder, "tools": tools}}, nil
}

func toolStatus(env Env, p kits.Pin) string {
	state, err := kits.Cached(env.CacheDir, p)
	if err != nil {
		return errorText(kitsError(err))
	}
	return string(state)
}

func toolFetch(ctx context.Context, env Env, names []string) (Report, error) {
	release, err := env.Repo.Lock(env.Pid)
	if err != nil {
		return Report{}, err
	}
	defer release()
	quest, err := env.Repo.ResolveQuest(env.Quest, env.Cwd)
	if err != nil {
		return Report{}, err
	}
	if len(names) == 0 {
		pins, err := kits.Pins(quest)
		if err != nil {
			return Report{}, kitsError(err)
		}
		for _, p := range pins {
			names = append(names, p.Name)
		}
	}
	if len(names) == 0 {
		return Report{Text: noTools, Fields: map[string]any{"quest": quest.Folder, "tools": []map[string]any{}}}, nil
	}
	var log io.Writer
	if env.Verbose {
		log = env.Stderr
	}
	tools := []map[string]any{}
	var text strings.Builder
	for _, name := range names {
		bin, err := kits.Tool(ctx, kits.ToolOptions{CacheDir: env.CacheDir, Quest: quest, Name: name, Log: log})
		if err != nil {
			return Report{}, kitsError(err)
		}
		tools = append(tools, map[string]any{"name": bin.Name, "version": bin.Version, "sha256": bin.SHA256, "path": bin.Path, "result": bin.Result})
		fmt.Fprintln(&text, bin.Message)
	}
	return Report{Text: text.String(), Fields: map[string]any{"quest": quest.Folder, "tools": tools}}, nil
}

func toolsChecks(env Env) []check {
	if env.Repo.Dir == "" {
		return nil
	}
	quest, err := env.Repo.ResolveQuest(env.Quest, env.Cwd)
	if err != nil {
		return nil
	}
	pins, err := kits.Pins(quest)
	if err != nil {
		return []check{newCheck(checkTools, statusFail, "%s", errorText(kitsError(err)))}
	}
	if len(pins) == 0 {
		return nil
	}
	status := statusOK
	var details []string
	worse := func(s string) {
		if s == statusFail || status == statusOK {
			status = s
		}
	}
	for _, p := range pins {
		state, err := kits.Cached(env.CacheDir, p)
		switch {
		case err != nil:
			worse(statusFail)
			details = append(details, fmt.Sprintf("%s %s: %s", p.Name, p.Version, errorText(kitsError(err))))
		case state == kits.StateCached:
			details = append(details, fmt.Sprintf("%s %s is cached", p.Name, p.Version))
		case state == kits.StateNotFetched:
			worse(statusWarn)
			details = append(details, fmt.Sprintf("%s %s is not fetched yet. Run rq tool fetch.", p.Name, p.Version))
		default:
			worse(statusFail)
			details = append(details, fmt.Sprintf("%s %s does not match its pin. Run rq tool fetch.", p.Name, p.Version))
		}
	}
	return []check{newCheck(checkTools, status, "%s", strings.Join(details, " "))}
}
