package stack

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

func (c *CLI) Host(ctx context.Context) (HostInfo, error) {
	out, err := c.output(ctx, "info", "--format", "{{json .}}")
	if err != nil {
		return HostInfo{}, err
	}
	var info struct {
		OperatingSystem string
		Name            string
		MemTotal        int64
		CgroupVersion   string
	}
	if err := json.Unmarshal([]byte(out), &info); err != nil {
		return HostInfo{}, fmt.Errorf("cannot read docker info: %w", err)
	}
	// An old docker has no contexts; the other fields still tell the engines apart.
	name, _ := c.output(ctx, "context", "show")
	return HostInfo{
		Kind:          engineKind(info.OperatingSystem, info.Name, strings.TrimSpace(name)),
		MemTotal:      info.MemTotal,
		CgroupVersion: info.CgroupVersion,
	}, nil
}

func engineKind(operatingSystem, hostName, contextName string) EngineKind {
	switch {
	case operatingSystem == string(DockerDesktop):
		return DockerDesktop
	case operatingSystem == string(OrbStack):
		return OrbStack
	case strings.HasPrefix(contextName, "colima"), strings.HasPrefix(hostName, "colima"):
		return Colima
	}
	return DockerEngine
}

func (c *CLI) output(ctx context.Context, args ...string) (string, error) {
	var out, errOut bytes.Buffer
	exit, err := c.exec(ctx, "", append([]string{"docker"}, args...), &out, &errOut)
	if err != nil {
		return "", err
	}
	if exit != 0 {
		return "", fmt.Errorf("docker %s failed (exit %d): %s", args[0], exit, lastLine(errOut.String()))
	}
	return out.String(), nil
}

const (
	ProjectLabel = "com.docker.compose.project"
	projectLabel = ProjectLabel + "="
)

func (c *CLI) DiskUsage(ctx context.Context) (map[string]int64, error) {
	out, err := c.output(ctx, "system", "df", "-v", "--format", "{{json .}}")
	if err != nil {
		return nil, err
	}
	type object struct{ Labels, Size string }
	var df struct{ Containers, Volumes []object }
	if err := json.Unmarshal([]byte(out), &df); err != nil {
		return nil, fmt.Errorf("cannot read docker system df: %w", err)
	}
	usage := map[string]int64{}
	for _, o := range append(df.Containers, df.Volumes...) {
		for _, label := range strings.Split(o.Labels, ",") {
			if project, ok := strings.CutPrefix(label, projectLabel); ok {
				usage[project] += parseSize(o.Size)
			}
		}
	}
	return usage, nil
}

// docker prints sizes as text such as "2.24MB (virtual 150MB)" or "N/A"; the latter counts as 0.
func parseSize(s string) int64 {
	s, _, _ = strings.Cut(s, " ")
	unit := strings.TrimLeft(s, "0123456789.")
	n, err := strconv.ParseFloat(strings.TrimSuffix(s, unit), 64)
	if err != nil {
		return 0
	}
	scale := map[string]float64{"B": 1, "kB": 1e3, "MB": 1e6, "GB": 1e9, "TB": 1e12}
	return int64(n * scale[unit])
}
