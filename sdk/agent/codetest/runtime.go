// Package codetest is a CodeRuntime for tests and examples: it runs a Go
// function in place of a script. It is never a sandbox.
package codetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// Runtime runs the Script registered under a cell's Source.
type Runtime struct {
	Scripts map[string]Script

	mu    sync.Mutex
	cells []agent.Cell
}

// Script is what a cell does, written in Go: its return value is the
// script's, and an error from Guest.Throw is its own uncaught error.
type Script func(ctx context.Context, g Guest) (any, error)

// Guest is what a script reaches, as the JavaScript API names it.
type Guest interface {
	// Call is tools.<name>(args): the result parsed when it is JSON, a
	// *ToolError when the call failed. A suspension ends the cell.
	Call(name string, args any) (any, error)
	Log(a ...any)
	// Throw is the script throwing an error it does not catch.
	Throw(name, message string) error
}

// ToolError is the error a script sees from a failed call.
type ToolError struct{ Tool, Message string }

func (e *ToolError) Error() string { return e.Tool + ": " + e.Message }

// Cells are the cells the runtime was given, in order.
func (r *Runtime) Cells() []agent.Cell {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]agent.Cell(nil), r.cells...)
}

// thrown is a script's own uncaught error.
type thrown struct{ name, message string }

func (t *thrown) Error() string { return t.name + ": " + t.message }

// stopped is a call the host ended the cell on: a suspension.
type stopped struct{ err error }

func (s *stopped) Error() string { return s.err.Error() }
func (s *stopped) Unwrap() error { return s.err }

func (r *Runtime) Run(ctx context.Context, c agent.Cell, h agent.CodeHost) (agent.CellResult, error) {
	r.mu.Lock()
	r.cells = append(r.cells, c)
	script, ok := r.Scripts[c.Source]
	r.mu.Unlock()
	if !ok {
		return agent.CellResult{
			Status: agent.CellError,
			Error:  &agent.ScriptError{Name: "SyntaxError", Message: "Unexpected token", Frame: "cell:1:1"},
		}, nil
	}

	g := &guest{ctx: ctx, host: h}
	v, err := script(ctx, g)
	logs := g.logs.String()

	var stop *stopped
	var th *thrown
	var te *ToolError
	switch {
	case errors.As(err, &stop):
		return agent.CellResult{Logs: logs}, stop.err
	case ctx.Err() != nil:
		return agent.CellResult{Logs: logs}, ctx.Err()
	case errors.As(err, &th):
		return agent.CellResult{
			Status: agent.CellError, Logs: logs,
			Error: &agent.ScriptError{Name: th.name, Message: th.message, Frame: "cell:1:1"},
		}, nil
	case errors.As(err, &te):
		return agent.CellResult{
			Status: agent.CellError, Logs: logs,
			Error: &agent.ScriptError{Name: "ToolError", Message: te.Error(), Frame: "cell:1:1"},
		}, nil
	case err != nil:
		return agent.CellResult{Logs: logs}, err
	}
	var value json.RawMessage
	if v != nil {
		b, err := json.Marshal(v)
		if err != nil {
			return agent.CellResult{Logs: logs}, fmt.Errorf("the script's value is not JSON: %w", err)
		}
		value = b
	}
	return agent.CellResult{Status: agent.CellOK, Value: value, Logs: logs}, nil
}

type guest struct {
	ctx  context.Context
	host agent.CodeHost
	logs strings.Builder
}

func (g *guest) Call(name string, args any) (any, error) {
	if args == nil {
		args = map[string]any{}
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, &ToolError{Tool: name, Message: err.Error()}
	}
	out, err := g.host.Call(g.ctx, name, raw)
	if errors.Is(err, agent.ErrSuspended) {
		return nil, &stopped{err: err}
	}
	if err != nil {
		return nil, &ToolError{Tool: name, Message: err.Error()}
	}
	var v any
	if json.Unmarshal([]byte(out), &v) == nil {
		return v, nil
	}
	return out, nil
}

func (g *guest) Log(a ...any) {
	g.logs.WriteString(strings.TrimSuffix(fmt.Sprintln(a...), "\n") + "\n")
}

func (g *guest) Throw(name, message string) error { return &thrown{name: name, message: message} }
