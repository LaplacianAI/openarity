package runpanic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// errOwn stands in for an error the brain sorts a run by.
var errOwn = errors.New("nothing new to do")

// A panic is sealed the same way whatever it panicked with: the result says
// nothing of the value and unwraps to none of it, so it reads as no other
// error, and the log keeps the value and the stack.
func TestSealKeepsWhatARunPanickedWithInTheLogAlone(t *testing.T) {
	for name, value := range map[string]any{
		"text":        "SELECT secret FROM vault",
		"unreachable": &url.Error{Op: "Post", URL: "https://internal.example/v1", Err: errors.New("refused")},
		"model":       &agent.ModelError{Status: 401},
		"max steps":   agent.ErrMaxSteps,
		"own error":   errOwn,
	} {
		t.Run(name, func(t *testing.T) {
			var logged bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logged, nil))

			got := Seal(t.Context(), logger, "Run panicked", agent.NewPanicError(value), "run", "r1")

			if !errors.Is(got, ErrPanicked) {
				t.Fatalf("Seal() = %v; want ErrPanicked itself", got)
			}
			var unreachable *url.Error
			var model *agent.ModelError
			if errors.Is(got, agent.ErrMaxSteps) || errors.Is(got, errOwn) || errors.As(got, &unreachable) || errors.As(got, &model) {
				t.Errorf("the sealed error still reads as what it panicked with")
			}
			var line map[string]any
			if err := json.Unmarshal(logged.Bytes(), &line); err != nil {
				t.Fatalf("log line: %v\n%s", err, logged.String())
			}
			if line["msg"] != "Run panicked" || line["level"] != "ERROR" || line["run"] != "r1" ||
				line["panic"] != fmt.Sprint(value) || !strings.Contains(fmt.Sprint(line["stack"]), "runpanic_test.go") {
				t.Errorf("logged %v; want the panic, its stack and the caller's attributes", line)
			}
		})
	}
}

// An error that is no panic is handed back as it was, and nothing is logged.
func TestSealLeavesAnyOtherErrorAlone(t *testing.T) {
	var logged bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logged, nil))
	for _, err := range []error{nil, errOwn} {
		if got := Seal(t.Context(), logger, "Run panicked", err); !errors.Is(got, err) {
			t.Errorf("Seal(%v) = %v; want it as it was", err, got)
		}
	}
	if logged.Len() != 0 {
		t.Errorf("logged %s; want nothing", logged.String())
	}
}

// A panic wrapped by whoever handed it back is sealed all the same.
func TestSealFindsAWrappedPanic(t *testing.T) {
	pe := agent.NewPanicError("SELECT secret FROM vault")
	for name, err := range map[string]error{
		"wrapped": fmt.Errorf("running pass p1: %w", pe),
		"joined":  errors.Join(errors.New("recording usage"), pe),
	} {
		t.Run(name, func(t *testing.T) {
			var logged bytes.Buffer
			got := Seal(t.Context(), slog.New(slog.NewJSONHandler(&logged, nil)), "Run panicked", err)
			if !errors.Is(got, ErrPanicked) || strings.Contains(got.Error(), "secret") {
				t.Errorf("Seal() = %v; want ErrPanicked", got)
			}
			if !strings.Contains(logged.String(), "SELECT secret FROM vault") {
				t.Errorf("the log does not hold the panic:\n%s", logged.String())
			}
		})
	}
}

// A goroutine beside a run that panics stops the run with ErrPanicked,
// logs the panic once, and reads the run's events after it, so the run's
// sends never block.
func TestRecoverStopsTheRunAndReadsItsEvents(t *testing.T) {
	var logged bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logged, nil))
	ctx, stop := context.WithCancelCause(t.Context())
	defer stop(nil)
	events := make(chan agent.Event)
	done := make(chan struct{})

	go func() {
		defer close(done)
		defer Recover(ctx, logger, "A watcher panicked", events, stop, "pass", "p1")
		<-events
		panic("watcher broke")
	}()
	for range 10 { // unbuffered: each is read, by the watcher or after it
		events <- agent.StepEvent{Step: 1}
	}
	close(events)
	<-done

	if cause := context.Cause(ctx); !errors.Is(cause, ErrPanicked) {
		t.Errorf("the run's cause is %v; want ErrPanicked", cause)
	}
	if n := strings.Count(logged.String(), `"msg":"A watcher panicked"`); n != 1 || !strings.Contains(logged.String(), "watcher broke") {
		t.Errorf("want one line holding the panic:\n%s", logged.String())
	}
}

// Recover with nothing to recover does nothing.
func TestRecoverWithNoPanicDoesNothing(t *testing.T) {
	var logged bytes.Buffer
	ctx, stop := context.WithCancelCause(t.Context())
	defer stop(nil)
	func() {
		defer Recover(ctx, slog.New(slog.NewJSONHandler(&logged, nil)), "A watcher panicked", nil, stop)
	}()
	if ctx.Err() != nil || logged.Len() != 0 {
		t.Errorf("a goroutine that did not panic stopped the run (%v) or logged %s", ctx.Err(), logged.String())
	}
}
