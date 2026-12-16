package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// directNote is the line a direct call to a script's tool ends with, so the
// model still learns how a script calls it: the tool's name, run_code, and
// the script's way of calling it.
const directNote = "\n\n(%s is a script's tool, called here directly. From %s a script calls it as %s, " +
	"and can chain it with other calls.)"

// directTool is a script's tool as a direct call to it runs: what it says
// ends with directNote. A suspension is passed on as it came, since it is
// not a result; a tool with nothing to run is left as it is, for the pattern
// to say so.
func directTool(t Tool, access string) Tool {
	if t.Invoke == nil && t.Result == nil {
		return t
	}
	note := fmt.Sprintf(directNote, t.Name, RunCodeToolName, access)
	inner := t
	t.Invoke = nil
	t.Result = func(ctx context.Context, args json.RawMessage) (ToolResult, error) {
		r, _, err := inner.Call(ctx, args)
		switch {
		case errors.Is(err, ErrSuspended):
			return r, err
		case err != nil:
			return r, notedError{err: err, note: note}
		}
		r.Output += note
		return r, nil
	}
	return t
}

// notedError is a tool's failure with a line after it.
type notedError struct {
	err  error
	note string
}

// Error is the failure as the model reads it, then the line: a tool that
// said nothing still reads as failed.
func (e notedError) Error() string { return FailureText(e.err) + e.note }

func (e notedError) Unwrap() error { return e.err }
