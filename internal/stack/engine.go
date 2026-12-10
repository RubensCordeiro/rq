package stack

import (
	"context"
	"io"
	"time"
)

type Engine interface {
	Up(ctx context.Context, p Project, o UpOpts) error
	Down(ctx context.Context, p Project, volumes bool) error
	Stop(ctx context.Context, p Project, services ...string) error
	Run(ctx context.Context, p Project, o RunOpts) (exit int, err error)
	Ps(ctx context.Context, p Project) ([]Container, error)
	Version(ctx context.Context) (EngineInfo, error)
	Host(ctx context.Context) (HostInfo, error)
	DiskUsage(ctx context.Context) (map[string]int64, error)
}

type Project struct {
	Name     string
	Files    []string
	Profiles []string
}

type UpOpts struct {
	Services    []string
	WaitTimeout time.Duration
}

type RunOpts struct {
	Service string
	Args    []string
	Env     map[string]string
	Mounts  []string
	User    string
	Stdout  io.Writer
	Stderr  io.Writer
}

type Container struct {
	ID       string `json:"ID"`
	Name     string `json:"Name"`
	Service  string `json:"Service"`
	State    string `json:"State"`
	Health   string `json:"Health"`
	ExitCode int    `json:"ExitCode"`

	Publishers []Publisher `json:"Publishers"`
}

type Publisher struct {
	URL           string `json:"URL"`
	TargetPort    int    `json:"TargetPort"`
	PublishedPort int    `json:"PublishedPort"`
	Protocol      string `json:"Protocol"`
}

type EngineInfo struct {
	Docker  string
	Compose string
}

type HostInfo struct {
	Kind          EngineKind
	MemTotal      int64
	CgroupVersion string
}

type EngineKind string

const (
	DockerDesktop EngineKind = "Docker Desktop"
	OrbStack      EngineKind = "OrbStack"
	Colima        EngineKind = "Colima"
	DockerEngine  EngineKind = "Docker Engine"
)
