package stacktest

import (
	"context"
	"sync"

	"github.com/RubensCordeiro/rq/internal/stack"
)

type Call struct {
	Method  string
	Project stack.Project
	Up      stack.UpOpts
	Run     stack.RunOpts
	Volumes bool
	Stop    []string
}

type Fake struct {
	mu    sync.Mutex
	calls []Call

	UpErr      error
	DownErr    error
	StopErr    error
	RunFunc    func(stack.RunOpts) (int, error)
	RunHangs   bool
	Containers []stack.Container
	PsErr      error
	Info       stack.EngineInfo
	VersionErr error
	HostInfo   stack.HostInfo
	HostErr    error
	Usage      map[string]int64
	UsageErr   error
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

func (f *Fake) Up(_ context.Context, p stack.Project, o stack.UpOpts) error {
	f.record(Call{Method: "Up", Project: p, Up: o})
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

func (f *Fake) Run(ctx context.Context, p stack.Project, o stack.RunOpts) (int, error) {
	f.record(Call{Method: "Run", Project: p, Run: o})
	if f.RunHangs {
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
