package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"strings"
	"syscall"

	"github.com/RubensCordeiro/rq/internal/practice"
	"github.com/RubensCordeiro/rq/internal/stack"
)

const (
	checkQuest     = "quest"
	checkResources = "resources"
	checkDisk      = "disk"
	checkCgroup    = "cgroup"
	checkKind      = "engine_kind"
	checkUv        = "uv"
	checkQuestDisk = "quest_disk"

	bytesPerGB = 1 << 30
	// Docker reports less than the Player gave it: a 4 GB setting shows about 3.8.
	memorySlack = 0.07
)

func activeRequires(env Env) (practice.Requires, error) {
	if env.Repo.Dir == "" {
		return practice.DefaultRequires(), nil
	}
	quest, err := env.Repo.ResolveQuest(env.Quest, env.Cwd)
	if err != nil {
		var none *practice.PlayerError
		if env.Quest == "" && errors.As(err, &none) {
			return practice.DefaultRequires(), nil
		}
		return practice.DefaultRequires(), err
	}
	need, err := quest.Requires()
	if err != nil {
		return practice.DefaultRequires(), err
	}
	return need, nil
}

// Rounds down so a warning never reads "has 4.0 GB, needs 4 GB".
func gigabytes(bytes int64) float64 {
	return math.Floor(float64(bytes)/bytesPerGB*10) / 10
}

func machineChecks(ctx context.Context, env Env, need practice.Requires, engineUp bool) []check {
	disk := diskCheck(env, need)
	skipped := func(why string) []check {
		skip := func(id string) check { return newCheck(id, statusWarn, "%s", why) }
		return []check{skip(checkResources), disk, skip(checkCgroup), skip(checkKind)}
	}
	if !engineUp {
		return skipped(dockerSkipped)
	}
	host, err := env.engine().Host(ctx)
	if err != nil {
		return skipped("Not checked: " + errorText(err))
	}
	return []check{
		resourcesCheck(host, need),
		disk,
		cgroupCheck(host, need),
		newCheck(checkKind, statusInfo, "%s", host.Kind),
	}
}

func resourcesCheck(host stack.HostInfo, need practice.Requires) check {
	have := gigabytes(host.MemTotal)
	status := statusOK
	if float64(host.MemTotal) < need.DockerMemoryGB*bytesPerGB*(1-memorySlack) {
		status = statusWarn
	}
	return newCheck(checkResources, status, "Docker has %.1f GB, Quest needs %g GB", have, need.DockerMemoryGB)
}

func cgroupCheck(host stack.HostInfo, need practice.Requires) check {
	have := "v" + host.CgroupVersion
	if host.CgroupVersion == "" {
		have = "version unknown"
	}
	if need.Cgroup == "v2" && have != need.Cgroup {
		return newCheck(checkCgroup, statusWarn, "cgroup %s, Quest needs %s", have, need.Cgroup)
	}
	return newCheck(checkCgroup, statusInfo, "cgroup %s", have)
}

func diskCheck(env Env, need practice.Requires) check {
	dir := env.Repo.Dir
	if dir == "" {
		dir = env.Cwd
	}
	measure := env.FreeDisk
	if measure == nil {
		measure = freeDisk
	}
	bytes, err := measure(dir)
	if err != nil {
		return newCheck(checkDisk, statusWarn, "Not checked: %v", err)
	}
	free := gigabytes(bytes)
	status := statusOK
	if free < need.DiskGB {
		status = statusWarn
	}
	return newCheck(checkDisk, status, "%.1f GB free, Quest needs %g GB", free, need.DiskGB)
}

func freeDisk(dir string) (int64, error) {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(dir, &fs); err != nil {
		return 0, err
	}
	return int64(fs.Bavail) * int64(fs.Bsize), nil
}

func uvCheck(env Env) check {
	look := env.LookPath
	if look == nil {
		look = exec.LookPath
	}
	path, err := look("uv")
	if err != nil {
		return newCheck(checkUv, statusWarn, "uv was not found on PATH. Install uv to run your code outside Docker.")
	}
	return newCheck(checkUv, statusOK, "%s", path)
}

func questDiskCheck(ctx context.Context, env Env, engineUp bool) check {
	var started []string
	if env.Repo.Dir != "" {
		started = env.Repo.Started()
	}
	if len(started) == 0 {
		return newCheck(checkQuestDisk, statusInfo, "no Quest yet")
	}
	if !engineUp {
		return newCheck(checkQuestDisk, statusWarn, dockerSkipped)
	}
	usage, err := env.engine().DiskUsage(ctx)
	if err != nil {
		return newCheck(checkQuestDisk, statusWarn, "Not checked: %s", errorText(err))
	}
	parts := make([]string, len(started))
	for i, folder := range started {
		parts[i] = folder + " " + dockerSize(usage[composeProject(folder)])
	}
	return newCheck(checkQuestDisk, statusInfo, "%s", strings.Join(parts, ", "))
}

// Decimal units, so the figure matches what docker system df prints.
func dockerSize(bytes int64) string {
	if bytes >= 1e9 {
		return fmt.Sprintf("%.1f GB", float64(bytes)/1e9)
	}
	return fmt.Sprintf("%.0f MB", float64(bytes)/1e6)
}

// A warning only: whatever cannot be read here is left for rq doctor to report.
func warnLowMemory(ctx context.Context, env Env, eng stack.Engine, quest practice.Quest) {
	need, err := quest.Requires()
	if err != nil {
		return
	}
	host, err := eng.Host(ctx)
	if err != nil {
		return
	}
	if c := resourcesCheck(host, need); c.Status == statusWarn {
		fmt.Fprintln(env.Progress(), c.line())
	}
}
