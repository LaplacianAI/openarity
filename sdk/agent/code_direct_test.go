package agent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// ScriptTool finds a script's tool, and nothing else: not a direct one, not
// run_code, not a name no tool has, and nothing outside code mode.
func TestScriptToolIsAScriptsToolOnly(t *testing.T) {
	t.Parallel()

	answers := func(name string) Tool {
		return Tool{Name: name, Invoke: func(context.Context, json.RawMessage) (string, error) { return name, nil }}
	}
	s := Spec{Tools: []Tool{answers("delegate"), answers("list")}, Code: &CodeMode{Limits: testLimits(), Direct: []string{"delegate"}}}
	coded, err := withCode(s, "", funcRuntime(nil), func(Event) {}, func(ts []Tool) []Tool { return ts })
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"delegate", RunCodeToolName, "nope"} {
		if _, ok := coded.ScriptTool(name); ok {
			t.Errorf("ScriptTool(%q) found a tool", name)
		}
	}
	if _, ok := s.ScriptTool("list"); ok {
		t.Error("ScriptTool found a tool outside code mode")
	}
	step := coded
	step.Tools = []Tool{answers("delegate")}
	if _, ok := step.ScriptTool("list"); ok {
		t.Error("ScriptTool found a tool in a step without run_code")
	}
	list, ok := coded.ScriptTool("list")
	if !ok || list.Name != "list" {
		t.Fatalf("ScriptTool(list) = %+v, %v", list, ok)
	}
	r, callable, err := list.Call(t.Context(), json.RawMessage(`{}`))
	want := "list\n\n(list is a script's tool, called here directly. From run_code a script calls it as tools.list(args), " +
		"and can chain it with other calls.)"
	if !callable || err != nil || r.Output != want {
		t.Errorf("Call = %q, %v, %v; want %q", r.Output, callable, err, want)
	}
}

// A suspension passes through as it came, with no line; a failure keeps the
// tool's own error under the line; a tool with nothing to run stays so.
func TestADirectlyRunToolPassesOnWhatItIsNotTheLineFor(t *testing.T) {
	t.Parallel()

	wait := Suspend("waiting for a person")
	waiting := ranDirectly(Tool{Name: "send", Invoke: func(context.Context, json.RawMessage) (string, error) {
		return "", wait
	}}, "tools.send(args)")
	if _, _, err := waiting.Call(t.Context(), nil); !errors.Is(err, ErrSuspended) || err.Error() != wait.Error() {
		t.Errorf("a suspension came back as %v, want it as it came", err)
	}

	gone := errors.New("no repo")
	failing := ranDirectly(Tool{Name: "read", Invoke: func(context.Context, json.RawMessage) (string, error) {
		return "", gone
	}}, "tools.read(args)")
	if _, _, err := failing.Call(t.Context(), nil); !errors.Is(err, gone) || err.Error() == gone.Error() {
		t.Errorf("a failure came back as %v, want the tool's own with the line", err)
	}

	if _, callable, _ := ranDirectly(Tool{Name: "bare"}, "tools.bare(args)").Call(t.Context(), nil); callable {
		t.Error("a tool with nothing to run became callable")
	}
}
