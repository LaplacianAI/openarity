package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

type funcRuntime func(ctx context.Context, c Cell, h CodeHost) (CellResult, error)

func (f funcRuntime) Run(ctx context.Context, c Cell, h CodeHost) (CellResult, error) {
	return f(ctx, c, h)
}

func testLimits() CodeLimits {
	return CodeLimits{
		Wall: time.Second, Compute: time.Second, Memory: 1 << 20,
		Source: 1024, Output: 1024, Bridge: 1024, CallsPerCell: 5, CallsPerRun: 10,
	}
}

// coded is spec with code mode on, through withCode, and its run_code.
func coded(t *testing.T, rt CodeRuntime, search string, tools ...Tool) (Spec, Tool) {
	t.Helper()
	s := Spec{Tools: tools, Code: &CodeMode{Limits: testLimits()}}
	out, err := withCode(s, search, rt, func(Event) {}, func(ts []Tool) []Tool { return ts })
	if err != nil {
		t.Fatalf("withCode: %v", err)
	}
	return out, out.Tools[len(out.Tools)-1]
}

func runCell(t *testing.T, run Tool, source string) (string, error) {
	t.Helper()
	args, _ := json.Marshal(map[string]string{"source": source})
	return run.Invoke(WithToolCallID(t.Context(), "c1"), args)
}

// A script that catches the suspension of its call still parks the run: the
// cell is over the moment a call asks to wait.
func TestASuspensionTheScriptCatchesStillParksTheRun(t *testing.T) {
	t.Parallel()

	waits := Tool{Name: "send", Invoke: func(context.Context, json.RawMessage) (string, error) {
		return "", Suspend("a person decides")
	}}
	made := false
	after := Tool{Name: "post", Invoke: func(context.Context, json.RawMessage) (string, error) {
		made = true
		return "posted", nil
	}}
	var second error
	rt := funcRuntime(func(ctx context.Context, _ Cell, h CodeHost) (CellResult, error) {
		_, _ = h.Call(ctx, "send", json.RawMessage(`{}`))
		_, second = h.Call(ctx, "post", json.RawMessage(`{}`))
		return CellResult{Status: CellOK, Value: json.RawMessage(`"swallowed"`)}, nil
	})
	_, run := coded(t, rt, "", waits, after)
	_, err := runCell(t, run, "x")
	if !errors.Is(err, ErrSuspended) {
		t.Errorf("err = %v, want the suspension", err)
	}
	if !errors.Is(second, ErrSuspended) || made {
		t.Errorf("a call after the suspension got %v, made %v; want it refused unmade", second, made)
	}
}

// Every way a script's call can fail at the tool is a failure the script
// reads, and a tool's files are dropped and counted.
func TestAScriptsCallFailsAsAToolWould(t *testing.T) {
	t.Parallel()

	tools := []Tool{
		{Name: "silent", Invoke: func(context.Context, json.RawMessage) (string, error) { return "", errors.New("") }},
		{Name: "bare"},
		{Name: "files", Result: func(context.Context, json.RawMessage) (ToolResult, error) {
			return ToolResult{Output: "seen", Attach: []Content{{Type: ContentText, Text: "a"}, {Type: ContentText, Text: "b"}}}, nil
		}},
	}
	var got []string
	rt := funcRuntime(func(ctx context.Context, _ Cell, h CodeHost) (CellResult, error) {
		for _, name := range []string{"silent", "bare", "missing", "files"} {
			out, err := h.Call(ctx, name, json.RawMessage(`{}`))
			got = append(got, out+"|"+errString(err))
		}
		return CellResult{Status: CellOK}, nil
	})
	_, run := coded(t, rt, "", tools...)
	out, err := runCell(t, run, "x")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"|the tool failed and said nothing about it",
		`|the tool "bare" cannot be called here`,
		`|there is no tool named "missing" a script can call`,
		"seen|",
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("call %d = %q, want %q", i+1, got[i], want[i])
		}
	}
	if !strings.Contains(out, `"files_dropped":2`) {
		t.Errorf("result = %s, want two files dropped", out)
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// run_code refuses arguments it cannot read and a script with nothing in it,
// before anything runs.
func TestRunCodeRefusesWhatIsNotAScript(t *testing.T) {
	t.Parallel()

	ran := false
	rt := funcRuntime(func(context.Context, Cell, CodeHost) (CellResult, error) {
		ran = true
		return CellResult{}, nil
	})
	_, run := coded(t, rt, "")
	if _, err := run.Invoke(t.Context(), json.RawMessage(`{"source": 3}`)); err == nil || !strings.Contains(err.Error(), "a source") {
		t.Errorf("bad arguments: %v", err)
	}
	if _, err := runCell(t, run, "  \n "); err == nil || !strings.Contains(err.Error(), "no script") {
		t.Errorf("an empty script: %v", err)
	}
	if ran {
		t.Error("the runtime ran")
	}
}

// A runtime that reports no status is read as an error, not as success.
func TestACellWithNoStatusIsAnError(t *testing.T) {
	t.Parallel()

	rt := funcRuntime(func(context.Context, Cell, CodeHost) (CellResult, error) { return CellResult{}, nil })
	_, run := coded(t, rt, "")
	if out, _ := runCell(t, run, "x"); !strings.Contains(out, `"status":"error"`) {
		t.Errorf("result = %s", out)
	}
}

// Discovery named but not in effect, because every tool was sent, gives a
// script no helpers, and no tool's name clashes with them.
func TestHelpersExistOnlyWhenTheRunSearches(t *testing.T) {
	t.Parallel()

	call := Tool{Name: "call", Invoke: func(context.Context, json.RawMessage) (string, error) { return "", nil }}
	var p string
	rt := funcRuntime(func(_ context.Context, c Cell, _ CodeHost) (CellResult, error) {
		p = c.Prelude
		return CellResult{Status: CellOK}, nil
	})
	_, run := coded(t, rt, "", call)
	if _, err := runCell(t, run, "x"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(p, "search:") || strings.Contains(p, "describe:") || !strings.Contains(p, `"call": __bind("call")`) {
		t.Errorf("prelude = %s", p)
	}
	for _, tc := range []struct {
		name, search string
		clash        bool
	}{{"search", "search", false}, {"search", "graph", true}, {"describe", "graph", true}, {"call", "", false}, {"list", "graph", false}} {
		if got := clashes(tc.name, tc.search); got != tc.clash {
			t.Errorf("clashes(%q, %q) = %v", tc.name, tc.search, got)
		}
	}
}

// The prompt lists what fits, and says how many more there are.
func TestTheCodeBlockSaysWhatItLeftOut(t *testing.T) {
	t.Parallel()

	var tools []Tool
	for i := range 200 {
		tools = append(tools, Tool{Name: "tool_" + strings.Repeat("x", 30) + string(rune('a'+i%26)), Description: strings.Repeat("d", 100)})
	}
	for _, search := range []string{"", "graph"} {
		text := codeBlock(tools, search, testLimits()).Text
		if !strings.Contains(text, "more") || len(text) > codeListMax+1500 {
			t.Errorf("search %q: %d bytes, %q", search, len(text), text[len(text)-400:])
		}
		if has := strings.Contains(text, "tools.describe([name]) shows what one takes"); has != (search != "") {
			t.Errorf("search %q: the describe hint is %v", search, has)
		}
	}
}

func TestTheSmallHelpers(t *testing.T) {
	t.Parallel()

	for s, want := range map[string]bool{"list": true, "_a1": true, "$x": true, "": false, "1a": false, "a-b": false, "a.b": false} {
		if got := isIdentifier(s); got != want {
			t.Errorf("isIdentifier(%q) = %v", s, got)
		}
	}
	for schema, want := range map[string]string{
		`{"properties":{"b":{},"a":{},"c":{}},"required":["c"]}`: "{c, a?, b?}",
		`{"properties":{"a":{},"b":{}},"required":["b","a"]}`:    "{a, b}",
		`not json`: "",
		`{}`:       "",
	} {
		if got := argNames(json.RawMessage(schema)); got != want {
			t.Errorf("argNames(%s) = %q, want %q", schema, got, want)
		}
	}
	if !sameJSON(json.RawMessage(`{"a":1,"b":2}`), json.RawMessage(`{ "b":2, "a":1 }`)) {
		t.Error("the same object in another order differs")
	}
	if sameJSON(json.RawMessage(`{"a":1}`), json.RawMessage(`{"a":2}`)) {
		t.Error("two values compare equal")
	}
	if !sameJSON(json.RawMessage(`not`), json.RawMessage(`not`)) || sameJSON(json.RawMessage(`not`), json.RawMessage(`{}`)) {
		t.Error("text that is not JSON is compared wrongly")
	}
	if got := headTail("abcdefghij", 3); got != "abc" {
		t.Errorf("headTail with no room for the gap = %q", got)
	}
	if got := headTail("ééééééééééééé", 13); !strings.Contains(got, "…") || strings.ContainsRune(got, '�') {
		t.Errorf("headTail cut a rune: %q", got)
	}
	a, again := seedOf("c1"), seedOf("c1")
	if a != again || a == seedOf("c2") || a < 0 {
		t.Error("the seed is not a stable, non-negative hash of the cell")
	}
}

// Skill, SkillResource and read_output stay beside run_code, as do the tools
// a caller names, and nothing else does.
func TestTheToolsThatChangeWhatTheModelReadsStayDirect(t *testing.T) {
	t.Parallel()

	var tools []Tool
	for _, n := range []string{SkillToolName, SkillResourceToolName, ReadOutputToolName, "delegate", "list"} {
		tools = append(tools, Tool{Name: n})
	}
	s := Spec{Tools: tools, Code: &CodeMode{Limits: testLimits(), Direct: []string{"delegate"}}}
	out, err := withCode(s, "", funcRuntime(nil), func(Event) {}, func(ts []Tool) []Tool { return ts })
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range out.Tools {
		names = append(names, tl.Name)
	}
	if strings.Join(names, ",") != SkillToolName+","+SkillResourceToolName+","+ReadOutputToolName+",delegate,"+RunCodeToolName {
		t.Errorf("the model is offered %v", names)
	}
}

// A deferred tool cannot be named run_code either.
func TestADeferredToolCannotBeNamedRunCode(t *testing.T) {
	t.Parallel()

	search := Tool{Name: "graph"}
	deferred := Tool{Name: RunCodeToolName, Invoke: func(context.Context, json.RawMessage) (string, error) { return "", nil }}
	err := checkDiscovery([]Tool{search}, &Discovery{Search: "graph", Tools: []Tool{deferred}})
	if err == nil || !strings.Contains(err.Error(), "a name the run gives its own tools") {
		t.Errorf("err = %v", err)
	}
}
