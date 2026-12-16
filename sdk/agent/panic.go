package agent

import (
	"fmt"
	"runtime/debug"
)

// PanicError is a run that ended because something in it panicked: its model
// client, its pattern, or one of its tools. The run is over and its process
// carries on. Error says what the panic was and never where; Stack is where it
// was raised, for a log rather than for a person.
type PanicError struct {
	Value any
	Stack []byte
}

func (p *PanicError) Error() string { return fmt.Sprintf("the run panicked: %v", p.Value) }

// Unwrap is the panic's value, when it panicked with an error.
func (p *PanicError) Unwrap() error {
	err, _ := p.Value.(error)
	return err
}

// Panicked is what a recovered value becomes: a *PanicError as it is, so a
// panic raised again on another goroutine keeps the stack it was first raised
// on, and anything else with the stack of the goroutine recovering it. Call it
// from the deferred function that recovered.
func Panicked(p any) *PanicError {
	if pe, ok := p.(*PanicError); ok {
		return pe
	}
	return &PanicError{Value: p, Stack: debug.Stack()}
}
