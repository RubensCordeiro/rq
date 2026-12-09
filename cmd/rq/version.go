package main

import (
	"context"
	"fmt"
)

var versionCommand = command{
	name:    "version",
	summary: "print the rq version",
	run: func(_ context.Context, env Env, _ Args) (Report, error) {
		b := env.Build
		return Report{
			Text: fmt.Sprintf("rq %s (%s)\n%s", b.Version, b.Commit, b.Go),
			Fields: map[string]any{
				"version": b.Version,
				"commit":  b.Commit,
				"go":      b.Go,
			},
		}, nil
	},
}
