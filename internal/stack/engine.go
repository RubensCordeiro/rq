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
	RemoveProject(ctx context.Context, name string) error
	Run(ctx context.Context, p Project, o RunOpts) (exit int, err error)
	Ps(ctx context.Context, p Project) ([]Container, error)
	Logs(ctx context.Context, p Project, service string, lines int) (string, error)
	ContainerLogs(ctx context.Context, container string, lines int) (string, error)
	Version(ctx context.Context) (EngineInfo, error)
	Host(ctx context.Context) (HostInfo, error)
	DiskUsage(ctx context.Context) (map[string]int64, error)
	Exec(ctx context.Context, container string, o ExecOpts) (exit int, err error)
	Network(ctx context.Context, op NetOp, network, container string) error
	Inspect(ctx context.Context, container string) (ContainerInfo, error)
	Kill(ctx context.Context, container string) error
	Projects(ctx context.Context) ([]ProjectInfo, error)
	HasImage(ctx context.Context, ref string) (bool, error)
	ListMounted(ctx context.Context, image, dir string) (string, error)
	Networks(ctx context.Context) ([]NetworkInfo, error)
}

type Project struct {
	Name     string
	Files    []string
	Profiles []string
	Env      []string
}

type UpOpts struct {
	Services      []string
	WaitTimeout   time.Duration
	ForceRecreate bool
}

type RunOpts struct {
	Service string
	Name    string
	Args    []string
	Env     map[string]string
	Mounts  []string
	User    string
	Stdout  io.Writer
	Stderr  io.Writer
}

type ExecOpts struct {
	User    string
	Workdir string
	Cmd     []string
	Stdin   io.Reader
	TTY     bool
	Stdout  io.Writer
	Stderr  io.Writer
}

type NetOp string

const (
	NetConnect    NetOp = "connect"
	NetDisconnect NetOp = "disconnect"
)

type ContainerInfo struct {
	Image     string            `json:"image"`
	State     string            `json:"state"`
	OOMKilled bool              `json:"oomKilled"`
	Health    string            `json:"health"`
	Labels    map[string]string `json:"labels"`
}

type ProjectInfo struct {
	Name   string
	Status string
	Files  []string
}

type NetworkInfo struct {
	Name    string
	Project string
	Subnets []string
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
