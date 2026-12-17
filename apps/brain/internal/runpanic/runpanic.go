// Package runpanic keeps what an agent run panicked with out of everything
// but the log. The SDK fails a panicked run with an *agent.PanicError whose
// text is the panic's value, which can hold SQL, paths or tokens, and which
// unwraps to that value when it is an error, so it reads as any error the
// brain sorts runs by. Every place the brain stores or sorts a run's error
// seals it first.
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
// where, and returns ErrPanicked in its place. An err that is no panic comes
// back as it was.
func Seal(ctx context.Context, logger *slog.Logger, msg string, err error, attrs ...any) error {
	var pe *agent.PanicError
	if !errors.As(err, &pe) {
		return err
	}
	Log(ctx, logger, msg, pe.Value, pe.Stack, attrs...)
	return ErrPanicked
}

// Log logs a panic's value and the stack it was raised on, the one place
// either is kept.
func Log(ctx context.Context, logger *slog.Logger, msg string, value any, stack []byte, attrs ...any) {
	logger.ErrorContext(ctx, msg, append([]any{"panic", fmt.Sprint(value), "stack", string(stack)}, attrs...)...)
}
