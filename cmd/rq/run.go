package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/RubensCordeiro/rq/internal/practice"
)

type command struct {
	name      string
	summary   string
	needsRepo bool
	needsLock bool
	usesRepo  bool
	flags     func(fs *flag.FlagSet, a *Args)
	run       func(ctx context.Context, env Env, args Args) (Report, error)
}

var commands = []command{versionCommand, initCommand, loginCommand, logoutCommand, doctorCommand, questCommand, sandboxCommand, startCommand, boxCommand, resetCommand, cleanCommand, testCommand, qualityCommand, submitCommand, statusCommand, toolCommand}

type globals struct {
	server  string
	repo    string
	quest   string
	json    bool
	verbose bool
	noColor bool
	help    bool
	version bool
}

func (g *globals) register(fs *flag.FlagSet) {
	fs.StringVar(&g.server, "server", g.server, "")
	fs.StringVar(&g.repo, "repo", g.repo, "")
	fs.StringVar(&g.quest, "quest", g.quest, "")
	fs.BoolVar(&g.json, "json", g.json, "")
	fs.BoolVar(&g.verbose, "v", g.verbose, "")
	fs.BoolVar(&g.verbose, "verbose", g.verbose, "")
	fs.BoolVar(&g.noColor, "no-color", g.noColor, "")
	fs.BoolVar(&g.help, "help", g.help, "")
	fs.BoolVar(&g.help, "h", g.help, "")
	fs.BoolVar(&g.version, "version", g.version, "")
}

func newFlagSet() *flag.FlagSet {
	fs := flag.NewFlagSet("rq", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

type parsed struct {
	g    globals
	name string
	rest []string
	args Args
	err  error
}

func parseArgs(args []string) parsed {
	var p parsed
	fs := newFlagSet()
	p.g.register(fs)
	if err := fs.Parse(args); err != nil {
		p.err = playerError("%v", err)
		return p
	}
	rest := fs.Args()
	switch {
	case p.g.version:
		p.name = "version"
	case len(rest) == 0 || rest[0] == "help":
		p.g.help = true
		return p
	default:
		p.name, rest = rest[0], rest[1:]
	}
	fs = newFlagSet()
	p.g.register(fs)
	if cmd := findCommand(p.name); cmd != nil && cmd.flags != nil {
		cmd.flags(fs, &p.args)
	}
	var tail []string
	if i := slices.Index(rest, "--"); i >= 0 {
		rest, tail = rest[:i], rest[i+1:]
	}
	for {
		if err := fs.Parse(rest); err != nil {
			p.err = playerError("%v", err)
			return p
		}
		more := fs.Args()
		if len(more) == 0 {
			p.rest = append(p.rest, tail...)
			return p
		}
		p.rest = append(p.rest, more[0])
		rest = more[1:]
	}
}

func run(ctx context.Context, args []string, env Env) int {
	p := parseArgs(args)
	env.JSON = p.g.json
	env.stopped = new([]string)
	env.modified = new([]string)
	if p.err != nil {
		return finish(ctx, env, Report{}, p.err)
	}
	if p.g.help {
		return finish(ctx, env, Report{Text: usage()}, nil)
	}
	cmd := findCommand(p.name)
	if cmd == nil {
		return finish(ctx, env, Report{}, playerError("unknown command %q\n\n%s", p.name, commandList()))
	}
	p.args.Pos = p.rest
	report, err := execute(ctx, env, p.g, cmd, p.args)
	return finish(ctx, env, report, err)
}

func execute(ctx context.Context, env Env, g globals, cmd *command, args Args) (Report, error) {
	env.Verbose = g.verbose
	env.NoColor = g.noColor || env.Getenv("NO_COLOR") != "" || !env.StdoutTTY
	env.ConfigDir = dirOrDefault(env.Getenv("RQ_CONFIG_DIR"), env.Home, ".config", "rq")
	env.CacheDir = dirOrDefault(env.Getenv("RQ_CACHE_DIR"), env.Home, ".cache", "rq")

	server, source, err := resolveServer(env, g.server)
	if err != nil {
		return Report{}, err
	}
	env.Server = server
	env.Quest = g.quest
	env.ServerSrc = source

	if cmd.needsRepo || cmd.needsLock {
		repo, err := practice.Find(env.Cwd, g.repo)
		if err != nil {
			return Report{}, err
		}
		env.Repo = repo
	} else if cmd.usesRepo {
		if repo, err := practice.Find(env.Cwd, g.repo); err == nil {
			env.Repo = repo
		}
	}
	if cmd.needsLock {
		release, err := env.Repo.Lock(env.Pid)
		if err != nil {
			return Report{}, err
		}
		defer release()
	}
	return cmd.run(ctx, env, args)
}

func finish(ctx context.Context, env Env, report Report, err error) int {
	code := exitOK
	var msg string
	if err != nil {
		code, msg = exitCodeOf(ctx, err)
	} else if ctx.Err() != nil {
		code, msg = exitInterrupted, "interrupted"
	} else if report.Exit != 0 {
		code = report.Exit
	}

	if env.JSON {
		obj := map[string]any{}
		for k, v := range report.Fields {
			obj[k] = v
		}
		if len(*env.stopped) > 0 {
			obj["stopped"] = *env.stopped
		}
		addIntegrity(obj, *env.modified)
		obj["ok"] = code == exitOK
		obj["exit"] = code
		if msg != "" {
			obj["error"] = msg
		}
		enc := json.NewEncoder(env.Stdout)
		_ = enc.Encode(obj)
		return code
	}
	if msg != "" {
		fmt.Fprintf(env.Stderr, "rq: %s\n", msg)
		return code
	}
	if report.Text != "" {
		fmt.Fprintln(env.Stdout, strings.TrimRight(report.Text, "\n"))
	}
	return code
}

func findCommand(name string) *command {
	for i := range commands {
		if commands[i].name == name {
			return &commands[i]
		}
	}
	return nil
}

func commandList() string {
	var b strings.Builder
	b.WriteString("Commands:\n")
	for _, c := range commands {
		if c.summary == "" {
			continue
		}
		fmt.Fprintf(&b, "  %-10s %s\n", c.name, c.summary)
	}
	return strings.TrimRight(b.String(), "\n")
}

func usage() string {
	return "Usage: rq [flags] <command>\n\n" + commandList() + `

Flags:
  --server <url>   the site (default http://localhost:3100)
  --repo <dir>     the Practice repo (default: the nearest folder with rq.yml)
  --quest <id>     the Quest, when the current folder does not say
  --json           print one JSON object on stdout; progress goes to stderr
  -v, --verbose    print the commands rq runs
  --no-color       turn colour off
  --help           show this help
  --version        same as rq version`
}
