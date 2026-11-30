package codebox

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// testPrelude is the SDK's guest API as C1 writes it, with three tools.
const testPrelude = `"use strict";
class ToolError extends Error {
  constructor(tool, message) { super(tool + ": " + message); this.name = "ToolError"; this.tool = tool; }
}
const __answer = (tool, r) => {
  if (!r.ok) throw new ToolError(tool, r.error);
  try { return JSON.parse(r.text); } catch (_) { return r.text; }
};
const __bind = (tool) => (args) => __answer(tool, __call(tool, args === undefined ? {} : args));
const tools = Object.freeze({ echo: __bind("echo"), fail: __bind("fail"), slow: __bind("slow") });
`

// echoCaller answers every call with its arguments, and "fail" with a
// failure, counting the calls.
type echoCaller struct {
	calls []string
	sleep time.Duration
}

func (e *echoCaller) call(tool string, args json.RawMessage) (message, bool) {
	e.calls = append(e.calls, tool+" "+string(args))
	time.Sleep(e.sleep)
	if tool == "fail" {
		return message{Kind: kindResult, Err: "no such repo"}, true
	}
	return message{Kind: kindResult, OK: true, Text: string(args)}, true
}

func cellOf(src string) message {
	return message{Kind: kindCell, Cell: 1, Source: src, Prelude: testPrelude, Start: 1795800000000, Seed: 7, Compute: 10 * time.Second}
}

func run(t *testing.T, src string) message {
	t.Helper()
	e := &echoCaller{}
	return runCell(cellOf(src), e.call, make(chan struct{}))
}

func TestAScriptReturnsItsValueAndLogs(t *testing.T) {
	t.Parallel()

	got := run(t, `const r = await tools.echo({n: 2}); console.log("got", r, [1]); print("x"); return {twice: r.n * 2}`)
	if got.Status != agent.CellOK || string(got.Value) != `{"twice":4}` || got.Logs != "got {\"n\":2} [1]\nx\n" {
		t.Errorf("got %+v", got)
	}
	if got := run(t, `tools.echo()`); got.Status != agent.CellOK || got.Value != nil {
		t.Errorf("a script that returns nothing = %+v", got)
	}
}

func TestAScriptsErrorsSayWhatAndWhere(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		src, name, message, frame string
		status                    agent.CellStatus
	}{
		"thrown":    {src: "const a = 1;\nthrow new TypeError('boom')", name: "TypeError", message: "boom", frame: "line 2, column 7"},
		"null":      {src: "null.x", name: "TypeError", message: "Cannot read property 'x' of", frame: "line 1, column 6"},
		"a string":  {src: "throw 'just text'", name: "Error", message: "just text"},
		"syntax":    {src: "const a = 1;\nconst b = ;", name: "SyntaxError", message: "Unexpected token ;", frame: "line 2, column 11"},
		"recursion": {src: "function f() { return f() }\nf()", name: "RangeError", message: "Maximum call stack size exceeded", frame: "line 1, column 24"},
		"never":     {src: "await new Promise(() => {})", name: runtimeErrorName, message: "the script waited on something that never came"},
		"bigint":    {src: "return 1n", name: "TypeError"},
		"a tool":    {src: `await tools.fail({})`, name: "ToolError", message: "fail: no such repo", frame: "line 1, column 17"},
		"import":    {src: `return import("fs")`, name: "SyntaxError", frame: "line 1, column 8"},
		"huge":      {src: `return "x".repeat(2 << 20)`, name: limitErrorName, message: "a script returns 1048576 at most", status: agent.CellLimit},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := run(t, c.src)
			want := c.status
			if want == "" {
				want = agent.CellError
			}
			if got.Status != want || got.Error == nil || got.Error.Name != c.name ||
				!strings.Contains(got.Error.Message, c.message) || got.Error.Frame != c.frame {
				t.Errorf("got %s %+v", got.Status, got.Error)
			}
		})
	}
}

// A failed call is a ToolError the script can catch, and go on.
func TestAFailedCallCanBeCaught(t *testing.T) {
	t.Parallel()

	got := run(t, `try { await tools.fail({}) } catch (e) { return [e.name, e.tool, e instanceof ToolError] }`)
	if string(got.Value) != `["ToolError","fail",true]` {
		t.Errorf("got %+v", got)
	}
}

// Arguments too large never leave the child: the script reads why.
func TestArgumentsPastTheLimitStayInTheChild(t *testing.T) {
	t.Parallel()

	e := &echoCaller{}
	m := cellOf(`try { await tools.echo({s: "x".repeat(5 << 20)}) } catch (e) { return e.message }`)
	m.Compute = 30 * time.Second // -race makes a 5 MiB string slow
	got := runCell(m, e.call, make(chan struct{}))
	if len(e.calls) != 0 || !strings.Contains(string(got.Value), "a call sends 4194304 at most") {
		t.Errorf("calls %d, got %s %+v %s", len(e.calls), got.Value, got.Error, got.Status)
	}
}

// A script that replaces JSON.stringify still has its value read.
func TestTheSandboxReadsWithItsOwnStringify(t *testing.T) {
	t.Parallel()

	e := &echoCaller{}
	got := runCell(cellOf(`JSON.stringify = () => "lies"; await tools.echo({a: 1}); return {b: 2}`), e.call, make(chan struct{}))
	if string(got.Value) != `{"b":2}` || len(e.calls) != 1 || e.calls[0] != `echo {"a":1}` {
		t.Errorf("got %s, calls %v", got.Value, e.calls)
	}
}

func TestComputeIsTheScriptsOwnTime(t *testing.T) {
	t.Parallel()

	m := cellOf(`while (true) {}`)
	m.Compute = 200 * time.Millisecond
	began := time.Now()
	got := runCell(m, (&echoCaller{}).call, make(chan struct{}))
	if got.Status != agent.CellTimeout || got.Error.Name != timeoutErrorName || time.Since(began) > 5*time.Second {
		t.Errorf("a busy loop = %+v after %s", got, time.Since(began))
	}

	// Two calls of more than its compute each: the script's own time is tiny.
	m = cellOf(`for (let i = 0; i < 2; i++) await tools.slow({i}); return "done"`)
	m.Compute = 500 * time.Millisecond
	slow := &echoCaller{sleep: 700 * time.Millisecond}
	if got := runCell(m, slow.call, make(chan struct{})); got.Status != agent.CellOK {
		t.Errorf("a script waiting on slow calls = %+v", got)
	}
}

func TestAStopEndsTheScript(t *testing.T) {
	t.Parallel()

	stop := make(chan struct{})
	time.AfterFunc(50*time.Millisecond, func() { close(stop) })
	m := cellOf(`while (true) {}`)
	m.Compute = 10 * time.Second
	if got := runCell(m, (&echoCaller{}).call, stop); got.Status != agent.CellTimeout || got.Error.Message != "the script was stopped" {
		t.Errorf("got %+v", got)
	}

	// Stopped while it waits on a call.
	waiting := func(string, json.RawMessage) (message, bool) { return message{}, false }
	if got := runCell(cellOf(`await tools.echo({}); return 1`), waiting, make(chan struct{})); got.Status != agent.CellTimeout {
		t.Errorf("stopped mid-call = %+v", got)
	}
}

// The same source and seed make the same calls, every time.
func TestAScriptIsTheSameEveryTime(t *testing.T) {
	t.Parallel()

	src := `const m = new Map(); for (let i = 0; i < 5; i++) m.set("k" + Math.floor(Math.random() * 100), i);
await tools.echo({keys: [...m.keys()], now: Date.now(), d: new Date().toISOString(), r: Math.random()});`
	var first string
	for i := range 1000 {
		e := &echoCaller{}
		runCell(cellOf(src), e.call, make(chan struct{}))
		if i == 0 {
			first = strings.Join(e.calls, "|")
			if !strings.Contains(first, `"now":1795800000000`) {
				t.Fatalf("Date is not the cell's start: %s", first)
			}
			continue
		}
		if got := strings.Join(e.calls, "|"); got != first {
			t.Fatalf("run %d made %s, not %s", i, got, first)
		}
	}
	other := cellOf(src)
	other.Seed = 8
	e := &echoCaller{}
	runCell(other, e.call, make(chan struct{}))
	if strings.Join(e.calls, "|") == first {
		t.Error("another seed made the same calls")
	}
}

func TestNothingOutsideIsThere(t *testing.T) {
	t.Parallel()

	for _, name := range []string{
		"fetch", "require", "process", "setTimeout", "setInterval", "setImmediate", "queueMicrotask",
		"XMLHttpRequest", "WebSocket", "WebAssembly", "Deno", "Bun", "module", "exports", "global", "performance", "navigator", "crypto",
	} {
		if got := run(t, "return typeof "+name); string(got.Value) != `"undefined"` {
			t.Errorf("typeof %s = %s", name, got.Value)
		}
	}
}

func TestLogsKeepTheirHeadAndTail(t *testing.T) {
	t.Parallel()

	var l logBuffer
	l.write("start ")
	for range 100000 {
		l.write("é middle ")
	}
	l.write("the end")
	if held := len(l.head) + len(l.tail); held > 2*maxLogs {
		t.Errorf("the buffer holds %d bytes", held)
	}
	s := l.String()
	if len(s) > maxLogs+8 || !strings.HasPrefix(s, "start ") || !strings.HasSuffix(s, "the end") || !strings.Contains(s, "\n…\n") {
		t.Errorf("%d bytes, %q…%q", len(s), s[:20], s[len(s)-20:])
	}
	var short logBuffer
	short.write("a\n")
	if short.String() != "a\n" {
		t.Errorf("short logs = %q", short.String())
	}
}

// What a script throws is read safely, even when reading it runs the
// script's own code and that throws too.
func TestAThrowThatFightsBackIsStillTold(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ name, src, errName string }{
		{"a getter", `const e = new Error("x"); Object.defineProperty(e, "name", {get() { throw new Error("no") }}); throw e`, "Error"},
		{"a stack", `const e = new Error("x"); Object.defineProperty(e, "stack", {get() { throw 1 }}); throw e`, "Error"},
		{"a proxy", `throw new Proxy({}, {get() { throw new Error("trap") }})`, "Error"},
		{"a toString", `throw {toString() { throw new Error("nope") }}`, "Error"},
		{"a huge name", `const e = new Error("x"); e.name = "N".repeat(1 << 20); throw e`, strings.Repeat("N", maxName)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := run(t, tc.src)
			if got.Status != agent.CellError || got.Error == nil || got.Error.Name != tc.errName || len(got.Error.Message) > maxText {
				t.Errorf("got %s %+v", got.Status, got.Error)
			}
		})
	}
}

// A script's time is not something it can catch.
func TestARunawayCannotCatchItsTimeout(t *testing.T) {
	t.Parallel()

	m := cellOf(`try { while (true) {} } catch (e) { return "caught" } finally { return "finally" }`)
	m.Compute = 200 * time.Millisecond
	if got := runCell(m, (&echoCaller{}).call, make(chan struct{})); got.Status != agent.CellTimeout {
		t.Errorf("got %s %s", got.Status, got.Value)
	}
}

func TestEveryConsoleMethodIsALogLine(t *testing.T) {
	t.Parallel()

	got := run(t, `console.info("i"); console.warn("w"); console.error("e"); console.debug("d")`)
	if got.Logs != "i\nw\ne\nd\n" {
		t.Errorf("logs = %q", got.Logs)
	}
}

func TestAClipKeepsWholeRunes(t *testing.T) {
	t.Parallel()

	if clipText("héllo", 2) != "h" || clipText("ab", 5) != "ab" {
		t.Error("clipText cut a rune")
	}
}
