package agent

import (
	"context"
	"errors"
	"io"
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
	p := Panicked("index out of range")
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
	if got := Panicked(first); got != first {
		t.Errorf("Panicked() = %+v; want the PanicError as it was", got)
	}
}
