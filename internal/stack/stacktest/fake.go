package stacktest

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/RubensCordeiro/rq/internal/stack"
)

type Call struct {
	Method    string
	Project   stack.Project
	Up        stack.UpOpts
	Run       stack.RunOpts
	Volumes   bool
	Stop      []string
	Container string
	Image     string
	Dir       string
	Exec      stack.ExecOpts
	NetOp     stack.NetOp
	Network   string
}

type Fake struct {
	mu    sync.Mutex
	calls []Call

	UpErr      error
	UpFunc     func(stack.Project, stack.UpOpts) error
	UpHangs    bool
	DownErr    error
	StopErr    error
	RunFunc    func(stack.RunOpts) (int, error)
	RunHangs   bool
	RunHangsOn func(stack.RunOpts) bool
	Containers []stack.Container
	PsErr      error
	LogsOf     map[string]string
	Info       stack.EngineInfo
	VersionErr error
	HostInfo   stack.HostInfo
	HostErr    error
	Usage      map[string]int64
	UsageErr   error

	ExecFunc    func(container string, o stack.ExecOpts) (int, error)
	NetworkErr  error
	Inspections map[string]stack.ContainerInfo
	InspectErr  error
	KillErr     error
	ProjectList []stack.ProjectInfo
	ProjectsErr error

	Pulled   []string
	ImageErr error
	Listing  string
	ListErr  error

	NetworkList []stack.NetworkInfo
	NetworksErr error
}

var _ stack.Engine = (*Fake)(nil)

func (f *Fake) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Call(nil), f.calls...)
}

func (f *Fake) record(c Call) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c)
}

func (f *Fake) Up(ctx context.Context, p stack.Project, o stack.UpOpts) error {
	f.record(Call{Method: "Up", Project: p, Up: o})
	if f.UpHangs {
		<-ctx.Done()
		return ctx.Err()
	}
	if f.UpFunc != nil {
		return f.UpFunc(p, o)
	}
	return f.UpErr
}

func (f *Fake) Down(_ context.Context, p stack.Project, volumes bool) error {
	f.record(Call{Method: "Down", Project: p, Volumes: volumes})
	return f.DownErr
}

func (f *Fake) Stop(_ context.Context, p stack.Project, services ...string) error {
	f.record(Call{Method: "Stop", Project: p, Stop: services})
	return f.StopErr
}

func (f *Fake) RemoveProject(_ context.Context, name string) error {
	f.record(Call{Method: "RemoveProject", Project: stack.Project{Name: name}})
	return f.DownErr
}

func (f *Fake) Run(ctx context.Context, p stack.Project, o stack.RunOpts) (int, error) {
	f.record(Call{Method: "Run", Project: p, Run: o})
	if (f.RunHangs && len(o.Args) == 0) || (f.RunHangsOn != nil && f.RunHangsOn(o)) {
		<-ctx.Done()
		return 0, ctx.Err()
	}
	if f.RunFunc != nil {
		return f.RunFunc(o)
	}
	return 0, nil
}

func (f *Fake) Ps(_ context.Context, p stack.Project) ([]stack.Container, error) {
	f.record(Call{Method: "Ps", Project: p})
	return f.Containers, f.PsErr
}

func (f *Fake) Logs(_ context.Context, p stack.Project, service string, _ int) (string, error) {
	f.record(Call{Method: "Logs", Project: p, Container: service})
	return f.LogsOf[service], nil
}

func (f *Fake) ContainerLogs(_ context.Context, container string, _ int) (string, error) {
	f.record(Call{Method: "ContainerLogs", Container: container})
	return f.LogsOf[container], nil
}

func (f *Fake) Version(context.Context) (stack.EngineInfo, error) {
	f.record(Call{Method: "Version"})
	return f.Info, f.VersionErr
}

func (f *Fake) Host(context.Context) (stack.HostInfo, error) {
	f.record(Call{Method: "Host"})
	return f.HostInfo, f.HostErr
}

func (f *Fake) DiskUsage(context.Context) (map[string]int64, error) {
	f.record(Call{Method: "DiskUsage"})
	return f.Usage, f.UsageErr
}

func (f *Fake) Exec(_ context.Context, container string, o stack.ExecOpts) (int, error) {
	f.record(Call{Method: "Exec", Container: container, Exec: o})
	if f.ExecFunc != nil {
		return f.ExecFunc(container, o)
	}
	return 0, nil
}

func (f *Fake) Network(_ context.Context, op stack.NetOp, network, container string) error {
	f.record(Call{Method: "Network", NetOp: op, Network: network, Container: container})
	return f.NetworkErr
}

func (f *Fake) Inspect(_ context.Context, container string) (stack.ContainerInfo, error) {
	f.record(Call{Method: "Inspect", Container: container})
	if f.InspectErr != nil {
		return stack.ContainerInfo{}, f.InspectErr
	}
	info, ok := f.Inspections[container]
	if !ok {
		return stack.ContainerInfo{}, fmt.Errorf("no such container: %s", container)
	}
	return info, nil
}

func (f *Fake) Kill(_ context.Context, container string) error {
	f.record(Call{Method: "Kill", Container: container})
	return f.KillErr
}

func (f *Fake) Projects(context.Context) ([]stack.ProjectInfo, error) {
	f.record(Call{Method: "Projects"})
	return f.ProjectList, f.ProjectsErr
}

func (f *Fake) HasImage(_ context.Context, ref string) (bool, error) {
	f.record(Call{Method: "HasImage", Image: ref})
	return slices.Contains(f.Pulled, ref), f.ImageErr
}

func (f *Fake) ListMounted(_ context.Context, image, dir string) (string, error) {
	f.record(Call{Method: "ListMounted", Image: image, Dir: dir})
	return f.Listing, f.ListErr
}

func (f *Fake) Networks(context.Context) ([]stack.NetworkInfo, error) {
	f.record(Call{Method: "Networks"})
	return f.NetworkList, f.NetworksErr
}
