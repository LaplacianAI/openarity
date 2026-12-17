// Package runpanic keeps what an agent run panicked with out of everything
// but the log. The SDK fails a panicked run with an *agent.PanicError whose
// text is the panic's value, which can hold SQL, paths or tokens, and which
// unwraps to that value when it is an error, so it reads as any error the
// brain sorts runs by. Every place the brain runs an agent.Runner seals the
// error it gets back, and recovers on any goroutine it starts beside the run.
package runpanic

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// ErrPanicked is what a sealed panic becomes: a constant, kept on a run, a
// replay or a pass, that unwraps to nothing.
var ErrPanicked = errors.New("the run stopped on an internal error")

// Seal logs at Error, as msg with attrs, what err's run panicked with and
// where, and returns ErrPanicked in its place, however deep in err the panic
// is. An err that is no panic comes back as it was.
func Seal(ctx context.Context, logger *slog.Logger, msg string, err error, attrs ...any) error {
	var pe *agent.PanicError
	if !errors.As(err, &pe) {
		return err
	}
	logger.ErrorContext(ctx, msg, append([]any{"panic", fmt.Sprint(pe.Value), "stack", string(pe.Stack)}, attrs...)...)
	return ErrPanicked
}

// Recover is deferred at the top of a goroutine that reads a run's events, as
// defer Recover(...): a panic there no longer ends the worker. It is logged
// as Seal logs one, the run is stopped with ErrPanicked as its cause, and the
// rest of events are read and dropped, so the run never blocks sending them.
func Recover(ctx context.Context, logger *slog.Logger, msg string, events <-chan agent.Event,
	stop context.CancelCauseFunc, attrs ...any,
) {
	p := recover()
	if p == nil {
		return
	}
	_ = Seal(ctx, logger, msg, agent.NewPanicError(p), attrs...)
	stop(ErrPanicked)
	for range events { //nolint:revive // read only so the run's sends never block
	}
}
