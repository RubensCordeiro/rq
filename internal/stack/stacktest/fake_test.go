package stacktest_test

import (
	"context"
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
