package rqexec_test

import (
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/rqexec"
)

func TestTheServerSeesTheCommandWrappedForTheIdentityInAs(t *testing.T) {
	cases := []struct{ as, want string }{
		{"", `sudo -n -u player -H bash -lc 'echo hi'`},
		{"player", `sudo -n -u player -H bash -lc 'echo hi'`},
		{"tester", `bash -lc 'echo hi'`},
		{"root", `sudo -n bash -lc 'echo hi'`},
	}
	for _, c := range cases {
		lab := newLab(t)
		cmds := make(chan string, 1)
		s := startServer(t, lab, func(cmd string, _ io.Reader, _, _ io.Writer, _ <-chan struct{}) int {
			cmds <- cmd
			return 0
		})
		if err := lab.Add("box", s); err != nil {
			t.Fatal(err)
		}
		box := lab.Machines["box"]
		box.As = []string{"player", "root"}
		lab.Machines["box"] = box
		code, got := runCheck(t, lab, 5*time.Second, func(t *rqkit.T) {
			rqexec.On(t, "box").Run(rqexec.Cmd{Script: "echo hi", As: c.as})
		})
		if code != 0 || got.Status != results.Pass {
			t.Fatalf("as %q: exit %d requirement %+v", c.as, code, got)
		}
		if sent := <-cmds; sent != c.want {
			t.Errorf("as %q sent %q, want %q", c.as, sent, c.want)
		}
	}
}

func TestAnAsOutsideTheMachinesListEndsTheRunWithExecAsRefused(t *testing.T) {
	cases := []struct {
		list []string
		as   string
	}{
		{[]string{"player"}, "root"},
		{[]string{"root"}, "player"},
		{[]string{"root"}, ""},
		{nil, "player"},
		{[]string{"player", "admin"}, "admin"},
	}
	for _, c := range cases {
		lab := newLab(t)
		var ran atomic.Bool
		s := startServer(t, lab, func(string, io.Reader, io.Writer, io.Writer, <-chan struct{}) int {
			ran.Store(true)
			return 0
		})
		if err := lab.Add("box", s); err != nil {
			t.Fatal(err)
		}
		box := lab.Machines["box"]
		box.As = c.list
		lab.Machines["box"] = box
		code, got := runCheck(t, lab, 5*time.Second, func(t *rqkit.T) {
			rqexec.On(t, "box").Run(rqexec.Cmd{Script: "id", As: c.as})
		})
		asked := c.as
		if asked == "" {
			asked = "player"
		}
		if code != 2 || got.Status != results.Error || got.Code != "rq.error.exec_as_refused" || got.Params["machine"] != "box" || got.Params["as"] != asked {
			t.Errorf("list %v as %q: exit %d requirement %+v", c.list, c.as, code, got)
		}
		if ran.Load() {
			t.Errorf("list %v as %q: the command ran", c.list, c.as)
		}
	}
}

func TestTesterIsAllowedEvenWhenTheListIsEmpty(t *testing.T) {
	lab := newLab(t)
	s := startServer(t, lab, reply(0, ""))
	if err := lab.Add("box", s); err != nil {
		t.Fatal(err)
	}
	box := lab.Machines["box"]
	box.As = nil
	lab.Machines["box"] = box
	code, got := runCheck(t, lab, 5*time.Second, func(t *rqkit.T) {
		rqexec.On(t, "box").Run(rqexec.Cmd{Script: "id", As: "tester"})
	})
	if code != 0 || got.Status != results.Pass {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
}

func TestEnvIsSetWithEnvInFrontOfTheCommandAfterSudo(t *testing.T) {
	lab := newLab(t)
	cmds := make(chan string, 1)
	s := startServer(t, lab, func(cmd string, _ io.Reader, _, _ io.Writer, _ <-chan struct{}) int {
		cmds <- cmd
		return 0
	})
	if err := lab.Add("box", s); err != nil {
		t.Fatal(err)
	}
	code, got := runCheck(t, lab, 5*time.Second, func(t *rqkit.T) {
		rqexec.On(t, "box").Run(rqexec.Cmd{Script: "echo hi", Env: map[string]string{"B": "two words", "A": "1"}})
	})
	if code != 0 || got.Status != results.Pass {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
	want := `sudo -n -u player -H env 'A=1' 'B=two words' bash -lc 'echo hi'`
	if sent := <-cmds; sent != want {
		t.Errorf("sent %q, want %q", sent, want)
	}
}
