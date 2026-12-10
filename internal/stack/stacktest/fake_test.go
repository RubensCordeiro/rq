package stacktest_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
)

func TestFakeRecordsCallsAndReturnsWhatItWasGiven(t *testing.T) {
	f := &stacktest.Fake{
		Containers: []stack.Container{{Service: "app", State: "running"}},
		RunFunc:    func(stack.RunOpts) (int, error) { return 2, nil },
	}
	p := stack.Project{Name: "rq-demo"}

	_ = f.Up(context.Background(), p, stack.UpOpts{Services: []string{"app"}})
	exit, _ := f.Run(context.Background(), p, stack.RunOpts{Service: "test"})
	got, _ := f.Ps(context.Background(), p)

	if exit != 2 || len(got) != 1 || got[0].Service != "app" {
		t.Fatalf("exit %d, containers %v", exit, got)
	}
	calls := f.Calls()
	if len(calls) != 3 || calls[0].Method != "Up" || calls[1].Run.Service != "test" || calls[2].Method != "Ps" {
		t.Fatalf("calls: %+v", calls)
	}
}

func TestFakeKeepsTheOrderOfLabCalls(t *testing.T) {
	var f stack.Engine = &stacktest.Fake{}
	ctx, p := context.Background(), stack.Project{Name: "rq-demo"}

	_ = f.Up(ctx, p, stack.UpOpts{ForceRecreate: true, Services: []string{"box"}})
	_ = f.Network(ctx, stack.NetDisconnect, "rq-demo_egress", "quest-box")
	_, _ = f.Exec(ctx, "quest-box", stack.ExecOpts{Cmd: []string{"id"}})
	_, _ = f.Inspect(ctx, "quest-box")
	_, _ = f.Projects(ctx)
	_ = f.Stop(ctx, p)

	calls := f.(*stacktest.Fake).Calls()
	var order []string
	for _, c := range calls {
		order = append(order, c.Method)
	}
	if want := []string{"Up", "Network", "Exec", "Inspect", "Projects", "Stop"}; !reflect.DeepEqual(order, want) {
		t.Fatalf("order %q, want %q", order, want)
	}
	if n := calls[1]; n.NetOp != stack.NetDisconnect || n.Network != "rq-demo_egress" || n.Container != "quest-box" {
		t.Errorf("network call: %+v", n)
	}
	if e := calls[2]; e.Container != "quest-box" || !reflect.DeepEqual(e.Exec.Cmd, []string{"id"}) {
		t.Errorf("exec call: %+v", e)
	}
	if calls[3].Container != "quest-box" || !calls[0].Up.ForceRecreate {
		t.Errorf("calls: %+v", calls)
	}
}

func TestFakeAnswersFromItsStateAndAnUnknownContainerIsAnError(t *testing.T) {
	f := &stacktest.Fake{
		Inspections: map[string]stack.ContainerInfo{"quest-box": {State: "exited", OOMKilled: true}},
		ProjectList: []stack.ProjectInfo{{Name: "rq-demo", Status: "running(1)"}},
		ExecFunc:    func(string, stack.ExecOpts) (int, error) { return 7, nil },
	}
	ctx := context.Background()

	info, err := f.Inspect(ctx, "quest-box")
	if err != nil || info.State != "exited" || !info.OOMKilled {
		t.Errorf("inspect: %+v, %v", info, err)
	}
	if _, err := f.Inspect(ctx, "quest-nosuch"); err == nil {
		t.Error("inspecting a container the fake does not have must be an error")
	}
	if got, _ := f.Projects(ctx); len(got) != 1 || got[0].Name != "rq-demo" {
		t.Errorf("projects: %+v", got)
	}
	if exit, _ := f.Exec(ctx, "quest-box", stack.ExecOpts{}); exit != 7 {
		t.Errorf("exec exit %d", exit)
	}
}
