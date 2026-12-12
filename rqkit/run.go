package rqkit

import (
	"io/fs"
	"os"
	"strings"

	"github.com/RubensCordeiro/rq/rqkit/internal/core"
)

type T = core.T

type P = core.P

type Requirement = core.Requirement

type Stage = core.Stage

type Tester struct {
	Manifest   []byte
	Files      fs.FS
	Messages   []Message
	Integrity  []Requirement
	Stages     []Stage
	AntiCheat  []Stage
	Extensions []Stage
}

func Main(tt Tester) {
	env := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	os.Exit(Run(tt, env, os.Args[1:]))
}

func Run(tt Tester, env map[string]string, args []string) int {
	return core.Run(config(tt, env, args))
}

func config(tt Tester, env map[string]string, args []string) core.Config {
	msgs := make([]core.Message, len(tt.Messages))
	for i, m := range tt.Messages {
		msgs[i] = m
	}
	return core.Config{
		Manifest:   tt.Manifest,
		Files:      tt.Files,
		Integrity:  tt.Integrity,
		Stages:     tt.Stages,
		AntiCheat:  tt.AntiCheat,
		Extensions: tt.Extensions,
		Messages:   msgs,
		Env:        env,
		Args:       args,
		Builtins: core.Builtins{
			Timeout:           MsgTimeout,
			TesterTimeout:     MsgTesterTimeout,
			TesterPanic:       MsgTesterPanic,
			ChannelUndeclared: MsgChannelUndeclared,
			NotRunBudget:      MsgNotRunBudget,
			NotRunEarlier:     MsgNotRunEarlierStage,
			NotRunMachine:     MsgNotRunMachine,
			NotRunIntegrity:   MsgNotRunIntegrity,
			MachineTooSlow:    MsgMachineTooSlow,
		},
	}
}
