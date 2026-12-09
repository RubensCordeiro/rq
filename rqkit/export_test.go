package rqkit

import (
	"time"

	"github.com/RubensCordeiro/rq/rqkit/internal/core"
)

func RunGrace(tt Tester, env map[string]string, args []string, grace time.Duration) int {
	cfg := config(tt, env, args)
	cfg.Grace = grace
	return core.Run(cfg)
}
