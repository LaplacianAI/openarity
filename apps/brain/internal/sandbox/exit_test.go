package sandbox_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox"
)

// Error says how the command ended and never its output, which only Detail
// adds: an error reaches a run's guests.
func TestAnExitErrorSaysItsCodeAndOnlyDetailItsOutput(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		exit         sandbox.Exit
		err, details string
	}{
		{sandbox.Exit{Code: 1}, "the command in the sandbox room exited as it started (exit code 1)", ""},
		{sandbox.Exit{Code: 137, OutOfMemory: true}, "the command in the sandbox room exited as it started, out of memory (exit code 137)", ""},
		{sandbox.Exit{Code: 2, Output: "a\nb"}, "the command in the sandbox room exited as it started (exit code 2)", ". Its last output:\na\nb"},
		{sandbox.Exit{NoCode: true, Output: "c"}, "the command in the sandbox room exited as it started", ". Its last output:\nc"},
	} {
		e := &sandbox.ExitError{Exit: tc.exit}
		if got := e.Error(); got != tc.err {
			t.Errorf("Error() = %q, want %q", got, tc.err)
		}
		if got := e.Detail(); got != tc.err+tc.details {
			t.Errorf("Detail() = %q, want %q", got, tc.err+tc.details)
		}
	}
}

// Wrapped as the keeper's callers wrap it, it is still ErrExited, and not a
// refusal anyone waits out.
func TestAnExitErrorIsErrExitedAndNotWaitedOn(t *testing.T) {
	t.Parallel()
	err := fmt.Errorf("making the room: %w", &sandbox.ExitError{Exit: sandbox.Exit{Code: 1}})
	var e *sandbox.ExitError
	if !errors.Is(err, sandbox.ErrExited) || !errors.As(err, &e) || e.Code != 1 {
		t.Fatalf("%v is not ErrExited with its code", err)
	}
	if sandbox.Waitable(err) || errors.Is(err, sandbox.ErrNotReady) {
		t.Fatal("an exited command is waited on, or read as a slow one")
	}
}
