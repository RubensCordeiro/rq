package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack"
)

var doctorCommand = command{
	name:     "doctor",
	summary:  "check the server, the catalog, your login and Docker",
	usesRepo: true,
	run:      runDoctor,
}

type check struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

const (
	checkVersion = "version"
	checkServer  = "server"
	checkCatalog = "catalog"
	checkLogin   = "login"
	checkDocker  = "docker"
	checkEngine  = "engine"
	checkCompose = "compose"
)

func newCheck(id, status, format string, args ...any) check {
	return check{ID: id, Status: status, Detail: fmt.Sprintf(format, args...)}
}

func (c check) line() string { return fmt.Sprintf("%-4s %-11s %s", c.Status, c.ID, c.Detail) }

const (
	statusOK   = "ok"
	statusWarn = "warn"
	statusFail = "fail"
	statusInfo = "info"
)

func runDoctor(ctx context.Context, env Env, _ Args) (Report, error) {
	need, questErr := activeRequires(env)
	var badInput *practice.PlayerError
	if errors.As(questErr, &badInput) {
		return Report{}, questErr
	}
	cfg, err := readConfig(env.ConfigDir)
	if err != nil {
		return Report{}, err
	}
	catalogURL := cfg.CatalogURL
	if catalogURL == "" {
		catalogURL = displayServer(env.Server) + "/kits/catalog.json"
	} else if _, err := parseServer(catalogURL); err != nil {
		return Report{}, playerError("catalog_url in %s is not usable: %v", filepath.Join(env.ConfigDir, "config.json"), err)
	}
	api := env.api()
	checks := []check{
		newCheck(checkVersion, statusOK, "rq %s (%s)", env.Build.Version, env.Build.Commit),
		newCheck(checkServer, statusOK, "%s (from %s)", displayServer(env.Server), env.ServerSrc),
		catalogCheck(ctx, api, catalogURL),
	}
	login, err := loginCheck(ctx, env, api)
	if err != nil {
		return Report{}, err
	}
	checks = append(checks, login)
	docker := dockerChecks(ctx, env)
	engineUp := slices.ContainsFunc(docker, func(c check) bool { return c.ID == checkEngine && c.Status == statusOK })
	checks = append(checks, docker...)
	if questErr != nil {
		checks = append(checks, newCheck(checkQuest, statusWarn, "%v. Using the defaults.", questErr))
	}
	checks = append(checks, machineChecks(ctx, env, need, engineUp)...)
	checks = append(checks, questChecks(ctx, env, engineUp)...)
	checks = append(checks, toolsChecks(env)...)
	checks = append(checks, uvCheck(env), questDiskCheck(ctx, env, engineUp))

	var text strings.Builder
	for _, c := range checks {
		fmt.Fprintln(&text, c.line())
	}
	code := doctorExit(checks)
	return Report{
		Text:   text.String(),
		Exit:   code,
		Fields: map[string]any{"server": displayServer(env.Server), "checks": checks},
	}, nil
}

func doctorExit(checks []check) int {
	code := exitOK
	for _, c := range checks {
		if c.Status != statusFail {
			continue
		}
		if slices.Contains(dockerStages, c.ID) || slices.Contains(localChecks, c.ID) {
			return exitFault
		}
		code = exitOffline
	}
	return code
}

func catalogCheck(ctx context.Context, api Server, url string) check {
	reply, err := api.FetchCatalog(ctx, url)
	if err != nil {
		return newCheck(checkCatalog, statusFail, "%s", errorText(err))
	}
	return newCheck(checkCatalog, statusOK, "%s answered %d in %d ms, sequence %d, generated_at %s",
		url, reply.Status, reply.Elapsed.Milliseconds(), reply.Catalog.Sequence, reply.Catalog.GeneratedAt)
}

func loginCheck(ctx context.Context, env Env, api Server) (check, error) {
	creds, err := readCredentials(env.ConfigDir)
	if err != nil {
		return check{}, err
	}
	cred, ok := creds[originOf(env.Server)]
	if !ok || cred.Token == "" {
		return newCheck(checkLogin, statusWarn, "Not logged in. Run rq login."), nil
	}
	who, err := api.Me(ctx, cred.Token)
	switch {
	case err == nil:
		return newCheck(checkLogin, statusOK, "Logged in as %s", who.Email), nil
	case errors.Is(err, errTokenRefused):
		return newCheck(checkLogin, statusWarn, "The site refused the stored token. Run rq login."), nil
	default:
		return newCheck(checkLogin, statusWarn, "Could not check the token: %s", errorText(err)), nil
	}
}

var dockerStages = []string{checkDocker, checkEngine, checkCompose}

const dockerSkipped = "Not checked: an earlier Docker check failed."

func dockerChecks(ctx context.Context, env Env) []check {
	info, err := env.engine().Version(ctx)
	passed := len(dockerStages)
	detail := ""
	if err != nil {
		detail = errorText(err)
		kind, _ := stack.ProblemKindOf(err)
		switch kind {
		case stack.DockerMissing:
			passed = 0
			detail = "docker was not found on PATH. Install Docker."
		case stack.ComposeMissing, stack.ComposeTooOld:
			passed = 2
		default:
			passed = 1
			if kind == stack.EngineUnreachable {
				detail += ". Start Docker."
			}
		}
	}
	okDetails := []string{"docker found on PATH", "Docker engine " + info.Docker, "Docker Compose " + info.Compose}
	checks := make([]check, len(dockerStages))
	for i, id := range dockerStages {
		switch {
		case i < passed:
			checks[i] = newCheck(id, statusOK, "%s", okDetails[i])
		case i == passed:
			checks[i] = newCheck(id, statusFail, "%s", detail)
		default:
			checks[i] = newCheck(id, statusWarn, dockerSkipped)
		}
	}
	return checks
}

func errorText(err error) string {
	var ee *ExitError
	if errors.As(err, &ee) {
		return ee.Msg
	}
	return err.Error()
}
