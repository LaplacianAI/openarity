package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
)

// echoes is a tool that answers its own name.
func echoes(name string) Tool {
	return Tool{Name: name, Invoke: func(context.Context, json.RawMessage) (string, error) { return name, nil }}
}

// noteFor is the line a direct call to name ends with.
func noteFor(name string) string {
	return fmt.Sprintf(directNote, name, RunCodeToolName, "tools."+name+"(args)")
}

// ScriptTool finds a script's tool, and nothing else.
func TestScriptToolFindsAScriptsToolOnly(t *testing.T) {
	t.Parallel()

	plain := Spec{
		Tools: []Tool{echoes("delegate"), echoes("list")},
		Code:  &CodeMode{Limits: testLimits(), Direct: []string{"delegate"}},
	}
	coded, err := withCode(plain, "", funcRuntime(nil), func(Event) {}, func(ts []Tool) []Tool { return ts })
	if err != nil {
		t.Fatal(err)
	}
	searching := Spec{
		Tools: []Tool{echoes("graph"), echoes(DescribeToolsName), echoes(CallToolName), echoes("list")},
		Code:  &CodeMode{Limits: testLimits(), Direct: []string{"graph"}},
	}
	found, err := withCode(searching, "graph", funcRuntime(nil), func(Event) {}, func(ts []Tool) []Tool { return ts })
	if err != nil {
		t.Fatal(err)
	}
	noScripts := coded
	noScripts.Tools = []Tool{echoes("delegate")}

	for _, tc := range []struct {
		name string
		spec Spec
		tool string
		want bool
	}{
		{"a script's tool", coded, "list", true},
		{"a script's tool, in a run that finds tools", found, "list", true},
		{"a direct tool", coded, "delegate", false},
		{"run_code", coded, RunCodeToolName, false},
		{"a name no tool has", coded, "nope", false},
		{"outside code mode", plain, "list", false},
		{"a step without run_code", noScripts, "list", false},
		{"describe_tools", found, DescribeToolsName, false},
		{"call_tool", found, CallToolName, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, ok := tc.spec.ScriptTool(tc.tool); ok != tc.want {
				t.Errorf("ScriptTool(%q) = %v, want %v", tc.tool, ok, tc.want)
			}
		})
	}
}

// What a direct call reads: a result or a failure with the line after it, a
// silent failure said as one, a suspension as it came, and a tool with
// nothing to run still with nothing to run.
func TestADirectToolEndsWhatItSaysWithTheLine(t *testing.T) {
	t.Parallel()

	call := func(invoke InvokeFunc) (ToolResult, bool, error) {
		return directTool(Tool{Name: "read", Invoke: invoke}, "tools.read(args)").Call(context.Background(), nil)
	}

	if r, _, err := call(func(context.Context, json.RawMessage) (string, error) { return "text", nil }); err != nil || r.Output != "text"+noteFor("read") {
		t.Errorf("a result = %q, %v", r.Output, err)
	}

	gone := errors.New("no repo")
	if _, _, err := call(func(context.Context, json.RawMessage) (string, error) { return "", gone }); !errors.Is(err, gone) ||
		err.Error() != "no repo"+noteFor("read") {
		t.Errorf("a failure = %v", err)
	}

	if _, _, err := call(func(context.Context, json.RawMessage) (string, error) { return "", errors.New("") }); err == nil ||
		err.Error() != silentFailure+noteFor("read") {
		t.Errorf("a silent failure = %v", err)
	}

	wait := Suspend("waiting for a person")
	if _, _, err := call(func(context.Context, json.RawMessage) (string, error) { return "", wait }); !errors.Is(err, ErrSuspended) ||
		err.Error() != wait.Error() {
		t.Errorf("a suspension = %v, want it as it came", err)
	}

	if _, callable, _ := directTool(Tool{Name: "bare"}, "tools.bare(args)").Call(context.Background(), nil); callable {
		t.Error("a tool with nothing to run became callable")
	}
}
