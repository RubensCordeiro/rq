package rqfacts

import (
	"encoding/json"
	"slices"
	"strings"
)

type Inspect struct {
	Containers []Container `json:"containers"`
	Images     []Image     `json:"images"`
	Networks   []Network   `json:"networks"`
	Volumes    []Volume    `json:"volumes"`
}

type Container struct {
	Name           string            `json:"name"`
	Service        string            `json:"service"`
	Image          string            `json:"image"`
	ImageID        string            `json:"image_id"`
	Labels         map[string]string `json:"labels"`
	User           string            `json:"user"`
	ReadOnlyRootFS bool              `json:"read_only_rootfs"`
	Privileged     bool              `json:"privileged"`
	CapAdd         []string          `json:"cap_add"`
	CapDrop        []string          `json:"cap_drop"`
	SecurityOpt    []string          `json:"security_opt"`
	RestartPolicy  string            `json:"restart_policy"`
	RestartCount   int               `json:"restart_count"`
	MemLimitBytes  int64             `json:"mem_limit_bytes"`
	NanoCPUs       int64             `json:"nano_cpus"`
	PidsLimit      int64             `json:"pids_limit"`
	Networks       []string          `json:"networks"`
	Ports          []Port            `json:"ports"`
	Mounts         []Mount           `json:"mounts"`
	EnvKeys        []string          `json:"env_keys"`
	Healthcheck    json.RawMessage   `json:"healthcheck"`
	State          ContainerState    `json:"state"`
	Entrypoint     []string          `json:"entrypoint"`
	Cmd            []string          `json:"cmd"`
	StopTimeoutS   int               `json:"stop_timeout_s"`
}

type Port struct {
	Container int    `json:"container"`
	Proto     string `json:"proto"`
	HostIP    string `json:"host_ip"`
	HostPort  int    `json:"host_port"`
}

type Mount struct {
	Type        string `json:"type"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	RW          bool   `json:"rw"`
}

type ContainerState struct {
	Status    string `json:"status"`
	ExitCode  int    `json:"exit_code"`
	OOMKilled bool   `json:"oom_killed"`
	StartedAt string `json:"started_at"`
}

type Image struct {
	ID           string            `json:"id"`
	Tags         []string          `json:"tags"`
	SizeBytes    int64             `json:"size_bytes"`
	User         string            `json:"user"`
	Entrypoint   []string          `json:"entrypoint"`
	Cmd          []string          `json:"cmd"`
	ExposedPorts []string          `json:"exposed_ports"`
	Labels       map[string]string `json:"labels"`
	EnvKeys      []string          `json:"env_keys"`
	Architecture string            `json:"architecture"`
}

type Network struct {
	Name     string `json:"name"`
	Driver   string `json:"driver"`
	Internal bool   `json:"internal"`
}

type Volume struct {
	Name   string `json:"name"`
	Driver string `json:"driver"`
}

func (i Inspect) Container(service string) (Container, bool) {
	k := slices.IndexFunc(i.Containers, func(c Container) bool { return c.Service == service })
	if k < 0 {
		return Container{}, false
	}
	return i.Containers[k], true
}

func (i Inspect) Image(nameOrID string) (Image, bool) {
	k := slices.IndexFunc(i.Images, func(im Image) bool {
		return im.ID == nameOrID || slices.ContainsFunc(im.Tags, func(tag string) bool {
			return tag == nameOrID || strings.TrimSuffix(tag, ":latest") == nameOrID
		})
	})
	if k < 0 {
		return Image{}, false
	}
	return i.Images[k], true
}
