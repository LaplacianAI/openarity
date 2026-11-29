package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

// recordTimeout is how long writing a call's record may take, whatever is
// left of the script's time: a call that was made is written down.
const recordTimeout = 10 * time.Second

// host is one cell's door to the run's tools. Its calls are made one at a
// time, in the order they come, so the record's order is the script's.
type host struct {
	c       *coder
	cell    string // the run_code call's id: events and nested call ids
	key     string // the cell in the record
	journal CallJournal

	calling sync.Mutex // one call at a time

	mu        sync.Mutex
	seq       int
	completed []completedCall
	dropped   int
	limit     error // a cap passed: every later call fails, and the cell ends limited
	stop      error // a call that asked to wait, or a broken record: the cell is over
}

// stopError is a reason a cell is over, with the name the model reads it by.
type stopError struct {
	name string
	err  error
}

func (e *stopError) Error() string { return e.err.Error() }
func (e *stopError) Unwrap() error { return e.err }

// outcome is how a script's call ended.
type outcome struct {
	output    string
	failure   string
	files     int
	suspended error
}

func (h *host) Call(ctx context.Context, name string, args json.RawMessage) (string, error) {
	h.calling.Lock()
	defer h.calling.Unlock()

	h.mu.Lock()
	if over := cmpErr(h.stop, h.limit); over != nil {
		h.mu.Unlock()
		return "", over
	}
	if err := ctx.Err(); err != nil {
		// It waited behind a call the clock or a shutdown cut: nothing is begun.
		h.mu.Unlock()
		return "", err
	}
	h.seq++
	seq := h.seq
	h.mu.Unlock()

	switch {
	case !json.Valid(args):
		return "", errors.New("the arguments were not valid JSON")
	case seq > h.c.limits.CallsPerCell:
		return "", h.capped(fmt.Errorf("a script makes %d calls at most", h.c.limits.CallsPerCell))
	case len(args) > h.c.limits.Bridge:
		return "", h.capped(fmt.Errorf("a call's arguments were %d bytes; a script sends %d at most", len(args), h.c.limits.Bridge))
	}

	call := ToolCall{ID: fmt.Sprintf("%s#%d", h.cell, seq), Name: name, Arguments: args}
	shown := Inner(call)
	if h.journal != nil {
		if out, err, replayed := h.replay(ctx, seq, call); replayed {
			return out, err
		}
	}
	if err := h.c.spend(); err != nil {
		return "", h.capped(err)
	}
	if h.journal != nil {
		if err := h.record(ctx, func(ctx context.Context) error { return h.journal.Begin(ctx, h.key, seq, name, args) }); err != nil {
			return "", h.halt(recordErrorName, fmt.Errorf("call %d was not made: its record could not be written: %w", seq, err))
		}
	}

	h.c.emit(ToolCallEvent{ID: call.ID, Name: shown.Name, Arguments: shown.Arguments, ParentID: h.cell})
	started := time.Now()
	o := h.invoke(ctx, call)
	if o.suspended != nil {
		err := h.suspend(ctx, seq, call, o.suspended)
		if !errors.Is(err, ErrSuspended) {
			// The call is over, not waiting: its event is closed.
			h.c.emit(ToolResultEvent{ID: call.ID, Name: shown.Name, Err: err.Error(), Duration: time.Since(started), ParentID: h.cell})
		}
		return "", err
	}
	h.c.emit(ToolResultEvent{
		ID: call.ID, Name: shown.Name, Output: o.output, Err: o.failure,
		Duration: time.Since(started), ParentID: h.cell,
	})
	if h.journal != nil {
		if o.failure != "" && errors.Is(ctx.Err(), context.Canceled) {
			// A shutdown, not the clock, cut the call, which may or may not have
			// run: it stays begun, so the cell run again stops at it.
			return "", ctx.Err()
		}
		e := JournalEntry{Name: name, Args: args, Done: true, Output: o.output, Failure: o.failure, Files: o.files}
		if err := h.record(ctx, func(ctx context.Context) error { return h.journal.End(ctx, h.key, seq, e) }); err != nil {
			return "", h.halt(recordErrorName, fmt.Errorf("call %d was made, but its record could not be written: %w", seq, err))
		}
	}
	return h.finish(seq, shown.Name, o)
}

// replay answers a call from the record, when the record holds it: what it
// returned, or why the script cannot go on. False when the call is to be
// made, never having been, or having asked to wait.
func (h *host) replay(ctx context.Context, seq int, call ToolCall) (string, error, bool) {
	e, found, err := h.journal.Lookup(ctx, h.key, seq)
	switch {
	case err != nil:
		return "", h.halt(recordErrorName, fmt.Errorf("the script's record could not be read at call %d: %w", seq, err)), true
	case !found:
		return "", nil, false
	case e.Name != call.Name || !sameJSON(e.Args, call.Arguments):
		return "", h.halt(recordErrorName, fmt.Errorf("call %d is %s, but this script's record says %s: the script did not do the same thing again",
			seq, Inner(call).Name, Inner(ToolCall{Name: e.Name, Arguments: e.Args}).Name)), true
	case e.Done:
		out, err := h.finish(seq, Inner(call).Name, outcome{output: e.Output, failure: e.Failure, files: e.Files})
		return out, err, true
	case e.Suspended:
		return "", nil, false
	}
	return "", h.halt(recordErrorName, fmt.Errorf("call %d (%s) may or may not have happened: the worker stopped during it",
		seq, Inner(call).Name)), true
}

// suspend ends the cell on a call that asked to wait. With a record, the
// cell is run again once it may go on; without one, running it again would
// make its calls twice, so the script fails instead.
func (h *host) suspend(ctx context.Context, seq int, call ToolCall, why error) error {
	if h.journal == nil {
		// Its text, not the suspension itself: this script ends, the run does not.
		return h.halt(waitErrorName, fmt.Errorf("%s asked to wait (%s), and a script here cannot: it would make its calls again",
			Inner(call).Name, why.Error()))
	}
	e := JournalEntry{Name: call.Name, Args: call.Arguments, Suspended: true}
	if err := h.record(ctx, func(ctx context.Context) error { return h.journal.End(ctx, h.key, seq, e) }); err != nil {
		return h.halt(recordErrorName, fmt.Errorf("call %d asked to wait, and its record could not be written: %w", seq, err))
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stop = why
	return why
}

// record writes to the journal under its own deadline, so a script that ran
// out of time still has its last call written down.
func (h *host) record(ctx context.Context, write func(context.Context) error) error {
	rec, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	return write(rec)
}

func (h *host) capped(err error) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.limit = err
	return err
}

func (h *host) halt(name string, err error) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stop = &stopError{name: name, err: err}
	return h.stop
}

// finish counts a call that ended, made or replayed, and answers the script.
func (h *host) finish(seq int, name string, o outcome) (string, error) {
	h.mu.Lock()
	h.dropped += o.files
	h.completed = append(h.completed, completedCall{Seq: seq, Tool: name, OK: o.failure == ""})
	h.mu.Unlock()
	if o.failure != "" {
		return "", errors.New(o.failure)
	}
	return o.output, nil
}

func (h *host) stopped() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stop
}

func (h *host) limited() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.limit
}

// report is what the host knows of the cell for its result.
func (h *host) report(status CellStatus) cellOut {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := cellOut{Status: status, Calls: h.seq, Dropped: h.dropped}
	if status != CellOK {
		out.Completed = slices.Clone(h.completed)
	}
	return out
}

// invoke makes one of the script's calls, as a pattern makes the model's.
func (h *host) invoke(ctx context.Context, call ToolCall) outcome {
	t, ok := h.c.byName[call.Name]
	if !ok {
		return outcome{failure: fmt.Sprintf("there is no tool named %q a script can call", call.Name)}
	}
	r, callable, err := t.Call(WithToolCallID(ctx, call.ID), call.Arguments)
	switch {
	case !callable:
		return outcome{failure: fmt.Sprintf("the tool %q cannot be called here", call.Name)}
	case errors.Is(err, ErrSuspended):
		return outcome{suspended: err}
	case err != nil:
		if s := err.Error(); s != "" {
			return outcome{failure: s}
		}
		return outcome{failure: "the tool failed and said nothing about it"}
	case len(r.Output) > h.c.limits.Bridge:
		return outcome{failure: fmt.Sprintf("the result was %d bytes; a script reads %d at most", len(r.Output), h.c.limits.Bridge)}
	}
	return outcome{output: r.Output, files: len(r.Attach)}
}

// cmpErr is the first error that is not nil.
func cmpErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// sameJSON is whether two arguments say the same, whatever their spacing or
// key order; numbers are compared as written, not as floats.
func sameJSON(a, b json.RawMessage) bool {
	x, okA := canonical(a)
	y, okB := canonical(b)
	if !okA || !okB {
		return bytes.Equal(a, b)
	}
	return x == y
}

func canonical(raw json.RawMessage) (string, bool) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return "", false
	}
	b, err := json.Marshal(v)
	return string(b), err == nil
}
