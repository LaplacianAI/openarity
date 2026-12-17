package agent

import (
	"context"
	"errors"
	"io"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// panickingClient panics on its first request, once let go: a steer left
// while it holds the request is never applied.
type panickingClient struct {
	recordingClient
	value   any
	holding chan struct{}
	letGo   chan struct{}
}

func (c *panickingClient) Complete(context.Context, Request) (Response, error) {
	close(c.holding)
	<-c.letGo
	panic(c.value)
}

func panicking(value any) *panickingClient {
	return &panickingClient{value: value, holding: make(chan struct{}), letGo: make(chan struct{})}
}

// A model client that panics ends its run, not the process: Wait says what
// the panic was and where it was raised, a steer left meanwhile comes back
// unapplied, and the run takes no more.
func TestAPanicInTheModelClientFailsTheRunAndNotTheProcess(t *testing.T) {
	client := panicking("model broke")
	runner, err := New(func(Endpoint) (ModelClient, error) { return client, nil }, &echoPattern{})
	if err != nil {
		t.Fatalf("New() = %v", err)
	}

	run := runner.Start(t.Context(), Spec{Pattern: "echo", MaxSteps: 1}, nil, Endpoint{}, nil)
	<-client.holding
	if err := run.Steer("look in vault.go"); err != nil {
		t.Fatalf("Steer() = %v", err)
	}
	close(client.letGo)
	result, err := run.Wait()

	var p *PanicError
	if !errors.As(err, &p) {
		t.Fatalf("Wait() = %v; want a *PanicError", err)
	}
	if p.Value != "model broke" || !strings.Contains(string(p.Stack), "panic_test.go") {
		t.Errorf("PanicError = %v with stack\n%s\nwant the panic and the frame that raised it", p.Value, p.Stack)
	}
	if !slices.Equal(result.UnappliedSteers, []string{"look in vault.go"}) {
		t.Errorf("UnappliedSteers = %q; want the steer the run never read", result.UnappliedSteers)
	}
	if err := run.Steer("too late"); !errors.Is(err, ErrRunFinished) {
		t.Errorf("Steer() after the panic = %v; want ErrRunFinished", err)
	}
	if err := run.Note("too late"); !errors.Is(err, ErrRunFinished) {
		t.Errorf("Note() after the panic = %v; want ErrRunFinished", err)
	}
	if err := run.WrapUp("too late"); !errors.Is(err, ErrRunFinished) {
		t.Errorf("WrapUp() after the panic = %v; want ErrRunFinished", err)
	}
}

// exitingClient ends its goroutine under the run, as runtime.Goexit does.
type exitingClient struct{ recordingClient }

func (*exitingClient) Complete(context.Context, Request) (Response, error) {
	runtime.Goexit()
	return Response{}, nil
}

// A run whose goroutine is ended under it neither answered nor panicked:
// Wait says so rather than returning an empty answer, and the run takes no
// more steers.
func TestARunWhoseGoroutineIsEndedSaysSo(t *testing.T) {
	runner, err := New(func(Endpoint) (ModelClient, error) { return &exitingClient{}, nil }, &echoPattern{})
	if err != nil {
		t.Fatalf("New() = %v", err)
	}

	run := runner.Start(t.Context(), Spec{Pattern: "echo", MaxSteps: 1}, nil, Endpoint{}, nil)
	if _, err := run.Wait(); !errors.Is(err, ErrRunEnded) {
		t.Errorf("Wait() = %v; want ErrRunEnded", err)
	}
	for name, late := range map[string]func(string) error{"Steer": run.Steer, "Note": run.Note, "WrapUp": run.WrapUp} {
		if err := late("too late"); !errors.Is(err, ErrRunFinished) {
			t.Errorf("%s() after the run ended = %v; want ErrRunFinished", name, err)
		}
	}
}

// panickingPattern is a pattern of the caller's own that panics.
type panickingPattern struct{}

func (panickingPattern) Name() PatternName { return "panicking" }

func (panickingPattern) Run(context.Context, Input) (Result, error) { panic("pattern broke") }

// A pattern that panics ends its run as a model client that panics does.
func TestAPanicInThePatternFailsTheRun(t *testing.T) {
	runner, err := New(func(Endpoint) (ModelClient, error) { return &recordingClient{}, nil }, panickingPattern{})
	if err != nil {
		t.Fatalf("New() = %v", err)
	}

	_, err = runner.Run(t.Context(), Spec{Pattern: "panicking", MaxSteps: 1}, nil, Endpoint{}, nil)
	var p *PanicError
	if !errors.As(err, &p) || p.Value != "pattern broke" {
		t.Errorf("Run() = %v; want the pattern's panic as a *PanicError", err)
	}
}

// panic(nil) is a panic too: recover hands back a *runtime.PanicNilError,
// and the run ends with it rather than reading as a success.
func TestAPanicWithNilFailsTheRun(t *testing.T) {
	client := panicking(nil)
	close(client.letGo)
	runner, err := New(func(Endpoint) (ModelClient, error) { return client, nil }, &echoPattern{})
	if err != nil {
		t.Fatalf("New() = %v", err)
	}

	_, err = runner.Run(t.Context(), Spec{Pattern: "echo", MaxSteps: 1}, nil, Endpoint{}, nil)
	var nilPanic *runtime.PanicNilError
	if !errors.As(err, &nilPanic) {
		t.Errorf("Run() = %v; want a *PanicError around a *runtime.PanicNilError", err)
	}
}

// Runner.Run waits on Start, so it too returns a panic rather than raising it.
func TestRunReturnsAPanicAsAnError(t *testing.T) {
	client := panicking(io.ErrUnexpectedEOF)
	close(client.letGo)
	runner, err := New(func(Endpoint) (ModelClient, error) { return client, nil }, &echoPattern{})
	if err != nil {
		t.Fatalf("New() = %v", err)
	}

	_, err = runner.Run(t.Context(), Spec{Pattern: "echo", MaxSteps: 1}, nil, Endpoint{}, nil)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("Run() = %v; want the panicked error reachable with errors.Is", err)
	}
}

// What a panicked run says is the panic, never its stack: the error is read
// by people, the stack by a log.
func TestAPanicErrorSaysThePanicAndNotWhere(t *testing.T) {
	p := NewPanicError("index out of range")
	if got := p.Error(); got != "the run panicked: index out of range" {
		t.Errorf("Error() = %q", got)
	}
	if strings.Contains(p.Error(), "goroutine") || len(p.Stack) == 0 {
		t.Errorf("Error() = %q with a %d-byte stack; want the stack in Stack alone", p.Error(), len(p.Stack))
	}
	if p.Unwrap() != nil {
		t.Errorf("Unwrap() = %v; want nil for a panic that was no error", p.Unwrap())
	}
}

// A PanicError raised again on another goroutine is kept as it is, with the
// stack it was first raised on.
func TestAPanicRaisedAgainKeepsItsFirstStack(t *testing.T) {
	first := &PanicError{Value: "tool broke", Stack: []byte("the tool's own frames")}
	if got := NewPanicError(first); got != first {
		t.Errorf("NewPanicError() = %+v; want the PanicError as it was", got)
	}
}
