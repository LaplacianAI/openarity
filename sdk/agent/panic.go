package agent

import (
	"errors"
	"fmt"
	"runtime/debug"
)

// PanicError is the error of a run that ended because something in it
// panicked: its model client, its pattern, or one of its tools. The run is
// over and its process carries on. Error says what the panic was and never
// where; Stack is where it was raised, for a log rather than for a person.
// Unwrap reaches what it panicked with when that was an error, so a caller
// that sorts errors should look for a PanicError first.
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

// ErrRunEnded is what Wait returns for a run whose goroutine was ended under
// it, by runtime.Goexit, before it finished: it neither answered nor panicked.
var ErrRunEnded = errors.New("the run's goroutine was ended before the run finished")

// NewPanicError is the PanicError for a value recover returned, and is never
// nil. A *PanicError is kept as it is, so a panic raised again on another
// goroutine keeps the stack it was first raised on; any other value gets the
// stack of the goroutine recovering it, so call it from the deferred function
// that recovered.
func NewPanicError(recovered any) *PanicError {
	if pe, ok := recovered.(*PanicError); ok {
		return pe
	}
	return &PanicError{Value: recovered, Stack: debug.Stack()}
}
