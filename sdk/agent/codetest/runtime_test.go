package codetest

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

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
