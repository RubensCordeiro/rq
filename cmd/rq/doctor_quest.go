package main

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack"
)

const (
	checkRegistry  = "registry"
	checkBindMount = "bind_mount"
	checkLabSubnet = "lab_subnet"
	checkLabExec   = "lab_exec"
	checkTools     = "tools"

	registryHost = "127.0.0.1:5000"
	execTimeout  = 10 * time.Second
	noQuestYet   = "no Quest yet"
)

var localChecks = []string{checkRegistry, checkBindMount, checkLabSubnet, checkLabExec, checkTools}

func questChecks(ctx context.Context, env Env, engineUp bool) []check {
	noQuest := []check{newCheck(checkBindMount, statusInfo, noQuestYet)}
	if env.Repo.Dir == "" {
		return noQuest
	}
	q, err := loadQuestStack(env, Args{})
	if err != nil {
		return noQuest
	}
	images, err := q.quest.Images()
	if err != nil {
		return noQuest
	}
	var checks []check
	for _, ref := range images {
		if strings.HasPrefix(ref, registryHost+"/") {
			checks = append(checks, registryCheck(ctx, env))
			break
		}
	}
	lab := len(q.machines) > 0
	if !engineUp {
		ids := []string{checkBindMount}
		if lab {
			ids = append(ids, checkLabSubnet, checkLabExec)
		}
		for _, id := range ids {
			checks = append(checks, newCheck(id, statusWarn, dockerSkipped))
		}
		return checks
	}
	if !lab {
		return append(checks, bindMountCheck(ctx, env, images["app"]))
	}
	return append(checks, bindMountCheck(ctx, env, images["box"]), labSubnetCheck(ctx, env, q), labExecCheck(ctx, env, q))
}

func labSubnetCheck(ctx context.Context, env Env, q questStack) check {
	subnets, err := q.quest.LabNetworks()
	if err != nil {
		return newCheck(checkLabSubnet, statusWarn, "Not checked: %v", err)
	}
	networks, err := env.engine().Networks(ctx)
	if err != nil {
		return newCheck(checkLabSubnet, statusWarn, "Not checked: %s", errorText(err))
	}
	clashes, err := stack.Clashes(subnets, networks, q.project.Name)
	if err != nil {
		return newCheck(checkLabSubnet, statusWarn, "Not checked: %v", err)
	}
	if len(clashes) > 0 {
		var lines []string
		for _, c := range clashes {
			what := "the lab subnet " + c.Lab.Subnet
			if c.Lab.Name != practice.PrimaryNetwork {
				what = fmt.Sprintf("the subnet %s of the lab network %s", c.Lab.Subnet, c.Lab.Name)
			}
			lines = append(lines, fmt.Sprintf("The Docker network %s uses %s, which overlaps %s.", c.Other.Name, c.Subnet, what))
		}
		return newCheck(checkLabSubnet, statusFail, "%s A VPN may use this subnet too.", strings.Join(lines, " "))
	}
	var free []string
	for _, n := range subnets {
		free = append(free, n.Subnet)
	}
	verb := "is"
	if len(free) > 1 {
		verb = "are"
	}
	return newCheck(checkLabSubnet, statusOK, "%s %s free", strings.Join(free, ", "), verb)
}

func bindMountCheck(ctx context.Context, env Env, image string) check {
	eng := env.engine()
	if image == "" {
		return newCheck(checkBindMount, statusInfo, noQuestYet)
	}
	pulled, err := eng.HasImage(ctx, image)
	if err != nil {
		return newCheck(checkBindMount, statusWarn, "Not checked: %s", errorText(err))
	}
	if !pulled {
		return newCheck(checkBindMount, statusInfo, noQuestYet)
	}
	listing, err := eng.ListMounted(ctx, image, env.Repo.Dir)
	if err != nil {
		return newCheck(checkBindMount, statusFail, "Docker cannot see your folder %s: %s. Check that Docker may read it.", env.Repo.Dir, errorText(err))
	}
	if strings.TrimSpace(listing) == "" {
		return newCheck(checkBindMount, statusFail, "Docker cannot see your folder: the list of %s inside a container is empty. Check that Docker may read it.", env.Repo.Dir)
	}
	return newCheck(checkBindMount, statusOK, "Docker can see %s", env.Repo.Dir)
}

func registryCheck(ctx context.Context, env Env) check {
	base := env.Registry
	if base == "" {
		base = "http://" + registryHost
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v2/", nil)
	if err == nil {
		var res *http.Response
		if res, err = http.DefaultClient.Do(req); err == nil {
			_ = res.Body.Close()
			// On a Mac another program may hold port 5000, so any answer is not enough.
			if res.StatusCode == http.StatusOK {
				return newCheck(checkRegistry, statusOK, "%s answers", registryHost)
			}
		}
	}
	return newCheck(checkRegistry, statusFail, "Is the local registry running? make registry-up")
}

func labExecCheck(ctx context.Context, env Env, q questStack) check {
	eng := env.engine()
	containers, err := eng.Ps(ctx, q.profiles())
	if err != nil {
		return newCheck(checkLabExec, statusWarn, "Not checked: %s", errorText(err))
	}
	running := func(c stack.Container) bool { return c.Service == "box" && c.State == "running" }
	if !slices.ContainsFunc(containers, running) {
		return newCheck(checkLabExec, statusInfo, "skipped: the lab is down")
	}
	ctx, cancel := context.WithTimeout(ctx, execTimeout)
	defer cancel()
	exit, err := eng.Exec(ctx, "quest-box", stack.ExecOpts{Cmd: []string{"true"}})
	if err == nil && exit != 0 {
		err = fmt.Errorf("exit %d", exit)
	}
	if err != nil {
		return newCheck(checkLabExec, statusFail, "The box does not answer docker exec: %s. Run rq sandbox reset.", errorText(err))
	}
	return newCheck(checkLabExec, statusOK, "the box answers")
}
