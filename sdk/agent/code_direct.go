package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// ranDirectly is a script's tool as a direct call runs it: what it says ends
// with a line on how a script calls it, so the model still learns the script
// form. A suspension is not a result, and is passed on as it came; a tool
// with nothing to run is left as it is, for the pattern to say so.
func ranDirectly(t Tool, access string) Tool {
	if t.Invoke == nil && t.Result == nil {
		return t
	}
	note := fmt.Sprintf("\n\n(%s is a script's tool, called here directly. From %s a script calls it as %s, "+
		"and can chain it with other calls.)", t.Name, RunCodeToolName, access)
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

func (e notedError) Error() string { return e.err.Error() + e.note }
func (e notedError) Unwrap() error { return e.err }
