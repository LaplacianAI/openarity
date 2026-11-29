package codetest

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

type hostFunc func(ctx context.Context, name string, args json.RawMessage) (string, error)

func (f hostFunc) Call(ctx context.Context, name string, args json.RawMessage) (string, error) {
	return f(ctx, name, args)
}

// A call that suspends ends the cell with the suspension, whatever the script
// does with it; a failed call is a ToolError; a result that is JSON comes
// back parsed, and one that is not, as text.
func TestTheFakeAnswersAsAScriptWouldBeAnswered(t *testing.T) {
	t.Parallel()

	h := hostFunc(func(_ context.Context, name string, _ json.RawMessage) (string, error) {
		switch name {
		case "wait":
			return "", agent.Suspend("a person decides")
		case "fail":
			return "", errors.New("no such channel")
		case "json":
			return `{"n":1}`, nil
		}
		return "plain text", nil
	})
	var parsed, plain any
	var failed error
	rt := &Runtime{Scripts: map[string]Script{
		"calls": func(_ context.Context, g Guest) (any, error) {
			parsed, _ = g.Call("json", nil)
			plain, _ = g.Call("text", map[string]any{"a": 1})
			_, failed = g.Call("fail", nil)
			g.Log("seen", 2)
			return map[string]any{"ok": true}, nil
		},
		"waits": func(_ context.Context, g Guest) (any, error) {
			_, err := g.Call("wait", nil)
			return nil, err
		},
		"unjson": func(context.Context, Guest) (any, error) { return func() {}, nil },
	}}

	res, err := rt.Run(t.Context(), agent.Cell{Source: "calls"}, h)
	if err != nil || res.Status != agent.CellOK || string(res.Value) != `{"ok":true}` || res.Logs != "seen 2\n" {
		t.Errorf("calls = %+v, %v", res, err)
	}
	var te *ToolError
	if m, ok := parsed.(map[string]any); !ok || m["n"] != float64(1) || plain != "plain text" ||
		!errors.As(failed, &te) || te.Error() != "fail: no such channel" {
		t.Errorf("parsed %v, plain %v, failed %v", parsed, plain, failed)
	}
	if _, err := rt.Run(t.Context(), agent.Cell{Source: "waits"}, h); !errors.Is(err, agent.ErrSuspended) {
		t.Errorf("waits: err = %v, want the suspension", err)
	}
	if _, err := rt.Run(t.Context(), agent.Cell{Source: "unjson"}, h); err == nil {
		t.Error("a value that is not JSON was accepted")
	}
	if len(rt.Cells()) != 3 {
		t.Errorf("Cells = %d", len(rt.Cells()))
	}
}

// A script's own uncaught error, an uncaught ToolError, a cancelled context
// and a script that fails some other way each end the cell as a runtime
// reports them.
func TestTheFakeEndsACellAsARuntimeWould(t *testing.T) {
	t.Parallel()

	failing := hostFunc(func(context.Context, string, json.RawMessage) (string, error) { return "", errors.New("down") })
	ctx, cancel := context.WithCancel(t.Context())
	rt := &Runtime{Scripts: map[string]Script{
		"throws":  func(_ context.Context, g Guest) (any, error) { return nil, g.Throw("TypeError", "x is undefined") },
		"tool":    func(_ context.Context, g Guest) (any, error) { _, err := g.Call("list", nil); return nil, err },
		"cancel":  func(context.Context, Guest) (any, error) { cancel(); return nil, nil },
		"broken":  func(context.Context, Guest) (any, error) { return nil, errors.New("the engine broke") },
		"nothing": func(context.Context, Guest) (any, error) { return nil, nil },
	}}
	for src, want := range map[string]string{"throws": "TypeError", "tool": "ToolError"} {
		res, err := rt.Run(t.Context(), agent.Cell{Source: src}, failing)
		if err != nil || res.Status != agent.CellError || res.Error.Name != want {
			t.Errorf("%s = %+v, %v; want a %s", src, res, err, want)
		}
	}
	if _, err := rt.Run(ctx, agent.Cell{Source: "cancel"}, failing); !errors.Is(err, context.Canceled) {
		t.Errorf("cancel: err = %v", err)
	}
	if _, err := rt.Run(t.Context(), agent.Cell{Source: "broken"}, failing); err == nil || err.Error() != "the engine broke" {
		t.Errorf("broken: err = %v", err)
	}
	if res, err := rt.Run(t.Context(), agent.Cell{Source: "nothing"}, failing); err != nil || res.Status != agent.CellOK || res.Value != nil {
		t.Errorf("nothing = %+v, %v", res, err)
	}
	if res, _ := rt.Run(t.Context(), agent.Cell{Source: "unknown"}, failing); res.Error == nil || res.Error.Name != "SyntaxError" {
		t.Errorf("an unknown script = %+v", res)
	}
}

// The journal refuses a write whose context is done, and the step Fail names.
func TestTheJournalFailsAsADatabaseWould(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	j := &Journal{}
	if err := j.Begin(ctx, "c", 1, "list", nil); !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled Begin: %v", err)
	}
	j.Fail = "lookup"
	if _, _, err := j.Lookup(t.Context(), "c", 1); !errors.Is(err, ErrJournal) {
		t.Errorf("a failing Lookup: %v", err)
	}
	j.Fail = ""
	first, _ := j.Open(t.Context(), "c", time.Unix(10, 0))
	again, _ := j.Open(t.Context(), "c", time.Unix(20, 0))
	if !first.Equal(again) {
		t.Errorf("Open moved the cell's start: %v, %v", first, again)
	}
}
