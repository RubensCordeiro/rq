package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/RubensCordeiro/rq/internal/practice"
)

const (
	exitOK          = 0
	exitPlayer      = 1
	exitFault       = 2
	exitOffline     = 3
	exitInterrupted = 130
)

type ExitError struct {
	Code int
	Msg  string
	Err  error
}

func (e *ExitError) Error() string { return e.Msg }

func (e *ExitError) Unwrap() error { return e.Err }

func playerError(format string, args ...any) error {
	return &ExitError{Code: exitPlayer, Msg: fmt.Sprintf(format, args...)}
}

func exitCodeOf(ctx context.Context, err error) (int, string) {
	var ee *ExitError
	var pe *practice.PlayerError
	switch {
	case errors.As(err, &ee):
		return ee.Code, ee.Msg
	case errors.As(err, &pe):
		return exitPlayer, pe.Msg
	case ctx.Err() != nil || errors.Is(err, context.Canceled):
		return exitInterrupted, "interrupted"
	default:
		return exitFault, err.Error()
	}
}
