package stack

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	probePrefix = "rq-doctor-"
	probeTarget = "/rq-probe"
)

func (c *CLI) HasImage(ctx context.Context, ref string) (bool, error) {
	_, err := c.output(ctx, "image", "inspect", "--format", "{{.Id}}", ref)
	if err != nil && strings.Contains(err.Error(), "No such image") {
		return false, nil
	}
	return err == nil, err
}

func (c *CLI) ListMounted(ctx context.Context, image, dir string) (listing string, err error) {
	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		return "", err
	}
	name := fmt.Sprintf("%s%x", probePrefix, suffix)
	// Not --rm: the container must also go when Ctrl-C kills the docker command.
	defer func() {
		_, rmErr := c.output(context.WithoutCancel(ctx), "rm", "-f", "-v", name)
		if err == nil && rmErr != nil {
			err = fmt.Errorf("cannot remove the container %s: %w", name, rmErr)
		}
	}()
	return c.output(ctx, "run", "--name", name, "--pull", "never", "--network", "none",
		"-v", dir+":"+probeTarget+":ro", "--entrypoint", "ls", image, "-A", probeTarget)
}

func (c *CLI) Networks(ctx context.Context) ([]NetworkInfo, error) {
	out, err := c.output(ctx, "network", "ls", "-q")
	if err != nil {
		return nil, err
	}
	ids := strings.Fields(out)
	if len(ids) == 0 {
		return nil, nil
	}
	if out, err = c.output(ctx, append([]string{"network", "inspect"}, ids...)...); err != nil {
		return nil, err
	}
	var inspected []struct {
		Name   string
		Labels map[string]string
		IPAM   struct{ Config []struct{ Subnet string } }
	}
	if err := json.Unmarshal([]byte(out), &inspected); err != nil {
		return nil, fmt.Errorf("cannot read docker network inspect: %w", err)
	}
	var networks []NetworkInfo
	for _, n := range inspected {
		info := NetworkInfo{Name: n.Name, Project: n.Labels["com.docker.compose.project"]}
		for _, c := range n.IPAM.Config {
			info.Subnets = append(info.Subnets, c.Subnet)
		}
		networks = append(networks, info)
	}
	return networks, nil
}
