package rqkit

import (
	"os"
	"strings"

	"github.com/RubensCordeiro/rq/rqkit/internal/core"
)

type T = core.T

type P = core.P

type Requirement = core.Requirement

type Stage = core.Stage

type Tester struct {
	Manifest []byte
	Stages   []Stage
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
	return core.Run(core.Config{Stages: tt.Stages, Env: env, RenderFallback: MsgTesterPanic})
}
