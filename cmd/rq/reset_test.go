package main

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/internal/stack"
	"github.com/RubensCordeiro/rq/internal/stack/stacktest"
)

var bothResets = [][]string{{"sandbox", "reset"}, {"reset"}}

func TestResetWithoutYesInAPipeExitsOneAndAsksForYes(t *testing.T) {
	for _, args := range bothResets {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			h, _, eng := labQuest(t)
			h.env.Stdin = strings.NewReader("y\n")

			if code := h.run(args...); code != 1 {
				t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
			}

			got := h.stderr.String()
			if !strings.Contains(got, "--yes") || !strings.Contains(got, "open rq box shells will close") {
				t.Errorf("stderr %q", got)
			}
			if len(eng.Calls()) != 0 {
				t.Errorf("calls %+v", eng.Calls())
			}
		})
	}
}

func resetCalls(f *stacktest.Fake) []string {
	var out []string
	for _, c := range f.Calls() {
		switch c.Method {
		case "Up":
			if c.Up.ForceRecreate {
				out = append(out, "recreate")
			}
		case "Network":
			out = append(out, string(c.NetOp)+" "+c.Network)
		case "Down", "Run", "Stop":
			out = append(out, c.Method)
		}
	}
	return out
}

func TestResetWithYesRecreatesTheLabAndDisconnectsEgress(t *testing.T) {
	for _, args := range bothResets {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			h, _, eng := labQuest(t)

			if code := h.run(append(args, "--yes")...); code != 0 {
				t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
			}

			want := []string{"recreate", "disconnect " + labProject + "_egress"}
			if got := resetCalls(eng); !slices.Equal(got, want) {
				t.Errorf("calls %q, want %q", got, want)
			}
			if got := h.stdout.String(); got != "The lab is reset. The box has no internet until the next rq sandbox up.\n"+
				"That up recreates the box, so work done in it after this reset is lost.\n" {
				t.Errorf("stdout %q", got)
			}
		})
	}
}

func TestResetWithATerminalAsksOnceAndResetsOnlyOnYes(t *testing.T) {
	for _, args := range bothResets {
		for answer, wantExit := range map[string]int{"y\n": 0, "yes\n": 0, "n\n": 1, "\n": 1, "": 1} {
			t.Run(strings.Join(args, " ")+" "+strconv.Quote(answer), func(t *testing.T) {
				h, _, eng := labQuest(t)
				h.env.StdinTTY = true
				h.env.Stdin = strings.NewReader(answer)

				if code := h.run(args...); code != wantExit {
					t.Fatalf("exit %d, want %d: %s%s", code, wantExit, h.stdout.String(), h.stderr.String())
				}

				asked := h.stderr.String()
				if strings.Count(asked, "[y/N]") != 1 || !strings.Contains(asked, "open rq box shells will close") {
					t.Errorf("stderr %q", asked)
				}
				if reset := len(resetCalls(eng)) > 0; reset != (wantExit == 0) {
					t.Errorf("reset %v, calls %q", reset, resetCalls(eng))
				}
			})
		}
	}
}

func TestResetOfAServicesQuestSaysItIsNotBuiltYet(t *testing.T) {
	for _, args := range bothResets {
		for _, yes := range [][]string{nil, {"--yes"}} {
			args := slices.Concat(args, yes)
			t.Run(strings.Join(args, " "), func(t *testing.T) {
				h, _, eng := startedQuest(t, withDB)

				if code := h.run(args...); code != 1 {
					t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
				}

				if got := h.stderr.String(); got != "rq: reset is not built for this Quest kind yet\n" {
					t.Errorf("stderr %q", got)
				}
				if len(eng.Calls()) != 0 {
					t.Errorf("calls %+v", eng.Calls())
				}
			})
		}
	}
}

func TestAResetThatTakesOverSixtySecondsExitsTwoNamingTheSlowMachine(t *testing.T) {
	h, _, eng := labQuest(t)
	h.env.ResetBudget = 20 * time.Millisecond
	eng.UpHangs = true
	eng.Containers = []stack.Container{
		{Service: "box", State: "running", Health: "healthy"},
		{Service: "datasrv", State: "running", Health: "starting"},
	}
	var logs []string
	for i := 1; i <= 30; i++ {
		logs = append(logs, fmt.Sprintf("datasrv log %02d", i))
	}
	eng.LogsOf = map[string]string{"datasrv": strings.Join(logs, "\n") + "\n", "box": "box log\n"}

	if code := h.run("sandbox", "reset", "--yes"); code != 2 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	if up := upCalls(eng)[0].Up; up.WaitTimeout != 20*time.Millisecond {
		t.Errorf("compose waits %v, want the reset budget", up.WaitTimeout)
	}
	got := h.stderr.String()
	if !strings.Contains(got, "reset took longer than 0.02 s") || !strings.Contains(got, "datasrv") || strings.Contains(got, "box") {
		t.Errorf("stderr %q", got)
	}
	if !strings.Contains(got, "datasrv log 11\n") || !strings.Contains(got, "datasrv log 30") || strings.Contains(got, "datasrv log 10") {
		t.Errorf("want datasrv log lines 11 to 30:\n%s", got)
	}
}

func TestAMachineThatStaysUnhealthyAfterAResetExitsTwoWithItsLastTwentyLogLines(t *testing.T) {
	var logs []string
	for i := 1; i <= 30; i++ {
		logs = append(logs, fmt.Sprintf("datasrv log %02d", i))
	}
	ps := `{"Service":"box","State":"running","Health":"healthy"}` + "\n" + `{"Service":"datasrv","State":"running","Health":"unhealthy"}` + "\n"
	h, _, _ := labQuest(t)
	h.env.Engine = nil
	h.env.Getenv = func(k string) string { return h.vars[k] }
	fake := stacktest.FakeDocker(t, map[string]stacktest.Reply{
		"info":            {Stdout: "27.0.1\n"},
		"compose_version": {Stdout: "2.29.0\n"},
		"compose_up":      {Stderr: "container quest-datasrv is unhealthy\n", Exit: 1},
		"compose_ps":      {Stdout: ps},
		"compose_logs":    {Stdout: strings.Join(logs, "\n") + "\n"},
	})

	if code := h.run("reset", "--yes"); code != 2 {
		t.Fatalf("exit %d: %s%s", code, h.stdout.String(), h.stderr.String())
	}

	got := h.stderr.String()
	if !strings.Contains(got, "datasrv log 11\n") || !strings.Contains(got, "datasrv log 30") || strings.Contains(got, "datasrv log 10") {
		t.Errorf("want datasrv log lines 11 to 30:\n%s", got)
	}
	for _, c := range fake.Calls(t) {
		if slices.Contains(c.Args, "disconnect") {
			t.Errorf("the box was disconnected after a failed recreate: %q", c.Args)
		}
	}
}

// /dev/null passes the character device check, so it looks like a terminal with no input.
func TestResetThatGetsNoAnswerAtAllAsksForYes(t *testing.T) {
	h, _, eng := labQuest(t)
	h.env.StdinTTY = true

	if code := h.run("reset"); code != 1 {
		t.Fatalf("exit %d", code)
	}

	if got := h.stderr.String(); !strings.Contains(got, "--yes") {
		t.Errorf("stderr %q", got)
	}
	if len(resetCalls(eng)) != 0 {
		t.Errorf("calls %q", resetCalls(eng))
	}
}

type cancelOnRead struct {
	cancel context.CancelFunc
	block  chan struct{}
}

func (r cancelOnRead) Read([]byte) (int, error) {
	r.cancel()
	<-r.block
	return 0, io.EOF
}

func TestCtrlCAtTheResetPromptExitsWithoutResetting(t *testing.T) {
	h, _, eng := labQuest(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	block := make(chan struct{})
	defer close(block)
	h.env.StdinTTY = true
	h.env.Stdin = cancelOnRead{cancel: cancel, block: block}

	done := make(chan int, 1)
	go func() { done <- run(ctx, []string{"reset"}, h.env) }()

	select {
	case code := <-done:
		if code != 130 {
			t.Errorf("exit %d: %s", code, h.stderr.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("rq is still waiting for an answer")
	}
	if len(eng.Calls()) != 0 {
		t.Errorf("calls %+v", eng.Calls())
	}
}
