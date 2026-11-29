package patterns

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/agent/codetest"
)

func codeSpec(p agent.PatternName, tools ...agent.Tool) agent.Spec {
	s := spec(tools...)
	s.Pattern = p
	s.Code = &agent.CodeMode{Limits: codetest.Limits()}
	return s
}

// cell is a turn whose one call is run_code with source, under call id id.
func cell(id, source string) agent.Message {
	args, _ := json.Marshal(map[string]string{"source": source})
	return agent.Message{Role: agent.RoleAssistant, ToolCalls: []agent.ToolCall{
		{ID: id, Name: agent.RunCodeToolName, Arguments: args},
	}}
}

// counted is a tool that answers out and counts its calls, with the call id
// each was made under.
type counted struct {
	mu  sync.Mutex
	ids []string
}

func (c *counted) tool(name, out string) agent.Tool {
	return agent.Tool{
		Name: name, Description: "Does " + name + ".\nMore about it.",
		Schema: json.RawMessage(`{"type":"object","properties":{"repo":{"type":"string"},"state":{"type":"string"}},"required":["repo"]}`),
		Invoke: func(ctx context.Context, _ json.RawMessage) (string, error) {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.ids = append(c.ids, agent.ToolCallID(ctx))
			return out, nil
		},
	}
}

func (c *counted) n() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.ids)
}

type codeRun struct {
	result agent.Result
	err    error
	events []agent.Event
	model  *fakeModel
}

// runCode runs s through a runner with every pattern and the fake engine.
func runCode(t *testing.T, rt agent.CodeRuntime, s agent.Spec, msgs []agent.Message, turns ...turn) codeRun {
	t.Helper()
	return runCodeCtx(t.Context(), t, rt, s, msgs, turns...)
}

func runCodeCtx(ctx context.Context, t *testing.T, rt agent.CodeRuntime, s agent.Spec, msgs []agent.Message, turns ...turn) codeRun {
	t.Helper()
	model := &fakeModel{turns: turns}
	r, err := agent.New(func(agent.Endpoint) (agent.ModelClient, error) { return model, nil },
		ReAct(), Plan(), Reflection(1), ReWOO())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if rt != nil {
		r = r.WithCode(rt)
	}
	events := make(chan agent.Event, 256)
	result, err := r.Run(ctx, s, msgs, agent.Endpoint{BaseURL: "http://gateway/v1"}, events)
	close(events)
	var evs []agent.Event
	for e := range events {
		evs = append(evs, e)
	}
	return codeRun{result: result, err: err, events: evs, model: model}
}

// cellResult is the run_code result the model read for call id.
func cellResult(t *testing.T, msgs []agent.Message, id string) map[string]any {
	t.Helper()
	for _, m := range msgs {
		if m.Role == agent.RoleTool && m.ToolCallID == id {
			var v map[string]any
			if err := json.Unmarshal([]byte(m.Text()), &v); err != nil {
				t.Fatalf("the result of %s is not JSON: %q", id, m.Text())
			}
			return v
		}
	}
	t.Fatalf("no result for %s in %d messages", id, len(msgs))
	return nil
}

func nested(evs []agent.Event) (calls []agent.ToolCallEvent, results []agent.ToolResultEvent) {
	for _, e := range evs {
		switch e := e.(type) {
		case agent.ToolCallEvent:
			if e.ParentID != "" {
				calls = append(calls, e)
			}
		case agent.ToolResultEvent:
			if e.ParentID != "" {
				results = append(results, e)
			}
		}
	}
	return calls, results
}

// listThenPost lists, then posts n times, and returns how many it posted.
func listThenPost(n int) codetest.Script {
	return func(_ context.Context, g codetest.Guest) (any, error) {
		if _, err := g.Call("list", map[string]any{"repo": "openarity"}); err != nil {
			return nil, err
		}
		for i := range n {
			if _, err := g.Call("post", map[string]any{"i": i}); err != nil {
				return nil, err
			}
		}
		g.Log("posted", n)
		return n, nil
	}
}

// A script's three calls each reach their tool under the cell's own id and
// a number, are told as events beneath it, and the model reads one result.
func TestAScriptsCallsAreMadeAndToldBeneathIt(t *testing.T) {
	t.Parallel()

	var list, post counted
	rt := &codetest.Runtime{Scripts: map[string]codetest.Script{"go": listThenPost(2)}}
	s := codeSpec(agent.PatternReAct, list.tool("list", `[{"n":1}]`), post.tool("post", "ok"))
	run := runCode(t, rt, s, ask("post them"), answered(cell("c1", "go")), answered(text("posted two")))
	if run.err != nil {
		t.Fatalf("Run: %v", run.err)
	}

	got := cellResult(t, run.result.Messages, "c1")
	if got["status"] != "ok" || got["value"] != float64(2) || got["calls"] != float64(3) {
		t.Errorf("result = %v, want ok, 2, 3 calls", got)
	}
	if !strings.Contains(fmt.Sprint(got["logs"]), "posted 2") {
		t.Errorf("logs = %v", got["logs"])
	}
	if _, ok := got["completed"]; ok {
		t.Errorf("an ok cell lists completed: %v", got)
	}
	calls, results := nested(run.events)
	want := []string{"c1#1", "c1#2", "c1#3"}
	if len(calls) != 3 || len(results) != 3 {
		t.Fatalf("nested events: %d calls, %d results, want 3 each", len(calls), len(results))
	}
	for i, c := range calls {
		if c.ID != want[i] || c.ParentID != "c1" || results[i].ID != want[i] || results[i].ParentID != "c1" {
			t.Errorf("nested %d = %+v / %+v", i, c, results[i])
		}
	}
	if calls[0].Name != "list" || string(calls[0].Arguments) != `{"repo":"openarity"}` {
		t.Errorf("the first call reads %+v", calls[0])
	}
	if !slices.Equal(post.ids, []string{"c1#2", "c1#3"}) || !slices.Equal(list.ids, []string{"c1#1"}) {
		t.Errorf("the tools saw call ids %v and %v", list.ids, post.ids)
	}
}

// The model is offered run_code and the tools kept beside it, never the
// ones a script reaches; the prompt names those, and the caller's spec is
// left as it was.
func TestTheModelSeesRunCodeAndTheDirectToolsOnly(t *testing.T) {
	t.Parallel()

	var c counted
	tools := []agent.Tool{c.tool("list", "[]"), c.tool("delegate", "done"), c.tool("my-tool", "x")}
	s := codeSpec(agent.PatternReAct, tools...)
	s.Code.Direct = []string{"delegate"}
	before := slices.Clone(s.Tools)
	run := runCode(t, &codetest.Runtime{}, s, ask("hi"), answered(text("hello")))
	if run.err != nil {
		t.Fatalf("Run: %v", run.err)
	}

	req := run.model.calls[0]
	if got := toolNames(req.Tools); !slices.Equal(got, []string{"delegate", agent.RunCodeToolName}) {
		t.Errorf("the model was offered %v", got)
	}
	system := req.System[len(req.System)-1].Text
	for _, want := range []string{"tools.list({repo, state?}): Does list.", `tools["my-tool"]`, "10 calls at most"} {
		if !strings.Contains(system, want) {
			t.Errorf("the code block lacks %q:\n%s", want, system)
		}
	}
	if strings.Contains(system, "tools.delegate") || strings.Contains(system, "More about it") {
		t.Errorf("the code block lists a direct tool or a description's second line:\n%s", system)
	}
	if len(s.Tools) != len(before) || s.Tools[0].Name != before[0].Name {
		t.Error("the caller's spec was changed")
	}
}

// A script's failed call is a ToolError it may catch; one it does not catch
// ends the cell, and the model is told which calls happened.
func TestAFailedCallIsTheScriptsToHandle(t *testing.T) {
	t.Parallel()

	broken := agent.Tool{Name: "post", Invoke: func(context.Context, json.RawMessage) (string, error) {
		return "", errors.New("channel not found")
	}}
	var list counted
	rt := &codetest.Runtime{Scripts: map[string]codetest.Script{
		"caught": func(_ context.Context, g codetest.Guest) (any, error) {
			_, err := g.Call("post", nil)
			var te *codetest.ToolError
			if !errors.As(err, &te) {
				return nil, fmt.Errorf("want a ToolError, got %w", err)
			}
			return "recovered: " + te.Message, nil
		},
		"uncaught": listThenPost(1),
	}}
	s := codeSpec(agent.PatternReAct, list.tool("list", "[]"), broken)
	run := runCode(t, rt, s, ask("go"),
		answered(cell("c1", "caught")), answered(cell("c2", "uncaught")), answered(text("done")))
	if run.err != nil {
		t.Fatalf("Run: %v", run.err)
	}
	if got := cellResult(t, run.result.Messages, "c1"); got["status"] != "ok" || got["value"] != "recovered: channel not found" {
		t.Errorf("caught = %v", got)
	}
	got := cellResult(t, run.result.Messages, "c2")
	if got["status"] != "error" || !strings.Contains(fmt.Sprint(got["error"]), "channel not found") {
		t.Errorf("uncaught = %v", got)
	}
	done, _ := json.Marshal(got["completed"])
	if string(done) != `[{"ok":true,"seq":1,"tool":"list"},{"ok":false,"seq":2,"tool":"post"}]` {
		t.Errorf("completed = %s", done)
	}
	_, results := nested(run.events)
	if len(results) != 3 || results[2].Err != "channel not found" {
		t.Errorf("nested results = %+v", results)
	}
}

// gated is a tool that asks to wait until let through.
type gated struct {
	mu      sync.Mutex
	through bool
	made    int
}

func (g *gated) tool(name string) agent.Tool {
	return agent.Tool{Name: name, Invoke: func(context.Context, json.RawMessage) (string, error) {
		g.mu.Lock()
		defer g.mu.Unlock()
		if !g.through {
			return "", agent.Suspend("waiting for a person")
		}
		g.made++
		return "sent", nil
	}}
}

// A script whose third call waits parks the run with its turn open; run
// again once the call may go, it replays the first two calls from its
// record, makes the third, and the model reads the answer. Under every
// pattern that can wait.
func TestAScriptThatWaitsIsReplayedNotRepeated(t *testing.T) {
	t.Parallel()

	for _, p := range []agent.PatternName{agent.PatternReAct, agent.PatternPlan, agent.PatternReflection} {
		t.Run(string(p), func(t *testing.T) {
			t.Parallel()

			var list, post counted
			gate := &gated{}
			script := func(_ context.Context, g codetest.Guest) (any, error) {
				for _, name := range []string{"list", "post", "send"} {
					if _, err := g.Call(name, map[string]any{"to": name}); err != nil {
						return nil, err
					}
				}
				return "sent", nil
			}
			rt := &codetest.Runtime{Scripts: map[string]codetest.Script{"go": script}}
			j := &codetest.Journal{}
			ctx := agent.WithCallJournal(t.Context(), j)
			s := codeSpec(p, list.tool("list", "[]"), post.tool("post", "ok"), gate.tool("send"))

			var first []turn
			if p == agent.PatternPlan {
				first = append(first, answered(text("1. send it")))
			}
			first = append(first, answered(cell("c1", "go")))
			parked := runCodeCtx(ctx, t, rt, s, ask("send it"), first...)
			if !errors.Is(parked.err, agent.ErrSuspended) {
				t.Fatalf("err = %v, want a suspension", parked.err)
			}
			if list.n() != 1 || post.n() != 1 {
				t.Fatalf("before the wait: list %d, post %d", list.n(), post.n())
			}
			if e, _ := j.Entry(agent.CellKey("c1", "go"), 3); !e.Suspended || e.Done {
				t.Errorf("the waiting call is recorded %+v", e)
			}

			gate.through = true
			rest := []turn{answered(text("sent it"))}
			if p == agent.PatternReflection {
				rest = append(rest, critiqued(false, ""))
			}
			resumed := runCodeCtx(ctx, t, rt, s, parked.result.Messages, rest...)
			if resumed.err != nil {
				t.Fatalf("resume: %v", resumed.err)
			}
			if list.n() != 1 || post.n() != 1 || gate.made != 1 {
				t.Errorf("after the resume: list %d, post %d, send %d; want 1 each", list.n(), post.n(), gate.made)
			}
			if got := cellResult(t, resumed.result.Messages, "c1"); got["status"] != "ok" || got["value"] != "sent" {
				t.Errorf("result = %v", got)
			}
			calls, _ := nested(resumed.events)
			if len(calls) != 1 || calls[0].ID != "c1#3" {
				t.Errorf("the replay told %+v; want only the third call", calls)
			}
			cells := rt.Cells()
			if len(cells) != 2 || !cells[0].Start.Equal(cells[1].Start) || cells[0].Seed != cells[1].Seed {
				t.Errorf("the cell's clock and seed moved between its runs: %+v", cells)
			}
		})
	}
}

// ReWOO cannot resume a turn, so a script that waits, with a record to wait
// with, ends its run.
func TestReWOOCannotWaitOnAScript(t *testing.T) {
	t.Parallel()

	gate := &gated{}
	rt := &codetest.Runtime{Scripts: map[string]codetest.Script{"go": func(_ context.Context, g codetest.Guest) (any, error) {
		return g.Call("send", nil)
	}}}
	plan, _ := json.Marshal(map[string]any{"steps": []map[string]any{
		{"id": "E1", "tool": agent.RunCodeToolName, "args": map[string]string{"source": "go"}},
	}})
	ctx := agent.WithCallJournal(t.Context(), &codetest.Journal{})
	run := runCodeCtx(ctx, t, rt, codeSpec(agent.PatternReWOO, gate.tool("send")), ask("send"),
		answered(calling(PlanToolName, string(plan))))
	if !errors.Is(run.err, ErrCannotWait) || errors.Is(run.err, agent.ErrSuspended) {
		t.Errorf("err = %v, want ErrCannotWait only", run.err)
	}
}

// A record that says the script once did something else, or that a call
// began and never ended, ends the cell rather than mixing two histories.
func TestABrokenRecordEndsTheScript(t *testing.T) {
	t.Parallel()

	for name, e := range map[string]agent.JournalEntry{
		"different": {Name: "list", Args: json.RawMessage(`{"repo":"other"}`), Done: true, Output: "[]"},
		"renamed":   {Name: "post", Args: json.RawMessage(`{"repo":"openarity"}`), Done: true, Output: "[]"},
		"unended":   {Name: "list", Args: json.RawMessage(`{"repo":"openarity"}`)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var list, post counted
			j := &codetest.Journal{}
			j.Put(agent.CellKey("c1", "go"), 1, e)
			rt := &codetest.Runtime{Scripts: map[string]codetest.Script{"go": listThenPost(1)}}
			s := codeSpec(agent.PatternReAct, list.tool("list", "[]"), post.tool("post", "ok"))
			run := runCodeCtx(agent.WithCallJournal(t.Context(), j), t, rt, s, ask("go"),
				answered(cell("c1", "go")), answered(text("stopped")))
			if run.err != nil {
				t.Fatalf("Run: %v", run.err)
			}
			got := cellResult(t, run.result.Messages, "c1")
			msg := fmt.Sprint(got["error"])
			want := "the script did not do the same thing again"
			if name == "unended" {
				want = "may or may not have happened"
			}
			if got["status"] != "error" || !strings.Contains(msg, want) || !strings.Contains(msg, "RecordError") {
				t.Errorf("result = %v, want %q", got, want)
			}
			if list.n()+post.n() != 0 {
				t.Errorf("a tool was called %d times", list.n()+post.n())
			}
		})
	}
}

// A record of every call replays the script without one tool call or event.
func TestAFullRecordReplaysWithoutCalling(t *testing.T) {
	t.Parallel()

	var list, post counted
	j := &codetest.Journal{}
	j.Put(agent.CellKey("c1", "go"), 1, agent.JournalEntry{Name: "list", Args: json.RawMessage(`{ "repo" : "openarity" }`), Done: true, Output: `[{"n":1}]`})
	j.Put(agent.CellKey("c1", "go"), 2, agent.JournalEntry{Name: "post", Args: json.RawMessage(`{"i":0}`), Done: true, Failure: "rate limited"})
	rt := &codetest.Runtime{Scripts: map[string]codetest.Script{"go": listThenPost(1)}}
	s := codeSpec(agent.PatternReAct, list.tool("list", "[]"), post.tool("post", "ok"))
	run := runCodeCtx(agent.WithCallJournal(t.Context(), j), t, rt, s, ask("go"),
		answered(cell("c1", "go")), answered(text("done")))
	if run.err != nil {
		t.Fatalf("Run: %v", run.err)
	}
	if list.n()+post.n() != 0 {
		t.Errorf("tools were called %d times", list.n()+post.n())
	}
	if calls, results := nested(run.events); len(calls)+len(results) != 0 {
		t.Errorf("the replay told %d events", len(calls)+len(results))
	}
	if got := cellResult(t, run.result.Messages, "c1"); !strings.Contains(fmt.Sprint(got["error"]), "rate limited") {
		t.Errorf("the recorded failure was not replayed: %v", got)
	}
}

// Each cap stops the script where it is passed, and a script that catches
// the call that hit it still ends as limited.
func TestEachCapIsHeld(t *testing.T) {
	t.Parallel()

	loop := func(n int) codetest.Script {
		return func(_ context.Context, g codetest.Guest) (any, error) {
			var caught error
			for i := range n {
				if _, caught = g.Call("list", map[string]any{"i": i}); caught != nil {
					break
				}
			}
			if caught != nil {
				return "caught: " + caught.Error(), nil //nolint:nilerr // a script that catches the call it was refused
			}
			return n, nil
		}
	}
	for name, c := range map[string]struct {
		limits func(*agent.CodeLimits)
		script codetest.Script
		want   string
		made   int // calls the tool saw
	}{
		"calls per cell": {func(l *agent.CodeLimits) { l.CallsPerCell = 2 }, loop(3), "2 calls at most", 2},
		"bridge out": {func(l *agent.CodeLimits) { l.Bridge = 8 }, func(_ context.Context, g codetest.Guest) (any, error) {
			_, err := g.Call("list", map[string]any{"repo": "a long name"})
			// Caught, and tried again small: a cap once hit holds for the cell.
			if _, again := g.Call("list", nil); again == nil {
				return "made after the cap", nil
			}
			return fmt.Sprint(err), nil
		}, "a script sends 8 at most", 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var list counted
			s := codeSpec(agent.PatternReAct, list.tool("list", "[]"))
			c.limits(&s.Code.Limits)
			rt := &codetest.Runtime{Scripts: map[string]codetest.Script{"go": c.script}}
			run := runCode(t, rt, s, ask("go"), answered(cell("c1", "go")), answered(text("done")))
			got := cellResult(t, run.result.Messages, "c1")
			if got["status"] != "limit" || !strings.Contains(fmt.Sprint(got["error"]), c.want) {
				t.Errorf("result = %v, want a limit saying %q", got, c.want)
			}
			if list.n() != c.made {
				t.Errorf("the tool was called %d times, want %d", list.n(), c.made)
			}
		})
	}
}

// The calls a run's scripts make are counted together.
func TestCallsAreCountedAcrossARunsScripts(t *testing.T) {
	t.Parallel()

	var list counted
	s := codeSpec(agent.PatternReAct, list.tool("list", "[]"))
	s.Code.Limits.CallsPerRun = 3
	rt := &codetest.Runtime{Scripts: map[string]codetest.Script{"go": func(_ context.Context, g codetest.Guest) (any, error) {
		_, err := g.Call("list", nil)
		if err == nil {
			_, err = g.Call("list", nil)
		}
		return nil, err
	}}}
	run := runCode(t, rt, s, ask("go"), answered(cell("c1", "go")), answered(cell("c2", "go")), answered(text("done")))
	if got := cellResult(t, run.result.Messages, "c1"); got["status"] != "ok" {
		t.Errorf("the first script = %v", got)
	}
	if got := cellResult(t, run.result.Messages, "c2"); got["status"] != "limit" || list.n() != 3 {
		t.Errorf("the second script = %v after %d calls", got, list.n())
	}
}

// A result larger than a script may read fails that call alone.
func TestAResultTooLargeForAScriptFailsTheCall(t *testing.T) {
	t.Parallel()

	var list counted
	s := codeSpec(agent.PatternReAct, list.tool("list", strings.Repeat("x", 100)))
	s.Code.Limits.Bridge = 64
	rt := &codetest.Runtime{Scripts: map[string]codetest.Script{"go": listThenPost(0)}}
	run := runCode(t, rt, s, ask("go"), answered(cell("c1", "go")), answered(text("done")))
	got := cellResult(t, run.result.Messages, "c1")
	if got["status"] != "error" || !strings.Contains(fmt.Sprint(got["error"]), "the result was 100 bytes") {
		t.Errorf("result = %v", got)
	}
}

// A script too long is refused before it runs; a value and logs too long are
// cut to what the result holds.
func TestTheSourceAndTheOutputAreHeldToTheirCaps(t *testing.T) {
	t.Parallel()

	rt := &codetest.Runtime{Scripts: map[string]codetest.Script{"big": func(_ context.Context, g codetest.Guest) (any, error) {
		g.Log(strings.Repeat("a", 300) + strings.Repeat("z", 300))
		return strings.Repeat("v", 500), nil
	}}}
	s := codeSpec(agent.PatternReAct)
	s.Code.Limits.Output = 400
	s.Code.Limits.Source = 3
	run := runCode(t, rt, s, ask("go"), answered(cell("c1", "long one")), answered(text("done")))
	if !strings.Contains(toolText(run.result.Messages, "c1"), "the script is 8 bytes; one is 3 at most") {
		t.Errorf("the long script = %q", toolText(run.result.Messages, "c1"))
	}
	if len(rt.Cells()) != 0 {
		t.Error("a script over its cap was run")
	}

	s.Code.Limits.Source = 4096
	run = runCode(t, rt, s, ask("go"), answered(cell("c2", "big")), answered(text("done")))
	got := cellResult(t, run.result.Messages, "c2")
	if got["clipped"] != true || len(fmt.Sprint(got["value"])) > 200 {
		t.Errorf("value = %v", got)
	}
	logs := fmt.Sprint(got["logs"])
	if !strings.HasPrefix(logs, "aaa") || !strings.HasSuffix(strings.TrimSpace(logs), "zzz") || !strings.Contains(logs, "…") {
		t.Errorf("logs = %q, want the head and the tail", logs)
	}
}

// big is t described at length, past what a run sends up front, so the run
// finds it by search.
func big(t agent.Tool) agent.Tool {
	t.Description += strings.Repeat(" a long description", 2000)
	return t
}

func toolText(msgs []agent.Message, id string) string {
	for _, m := range msgs {
		if m.Role == agent.RoleTool && m.ToolCallID == id {
			return m.Text()
		}
	}
	return ""
}

// A script past its wall clock is ended as timed out; a script the engine
// rejects, or an engine that fails, is an error the model reads.
func TestAScriptThatFailsToRunIsAnError(t *testing.T) {
	t.Parallel()

	rt := &codetest.Runtime{Scripts: map[string]codetest.Script{
		"slow": func(ctx context.Context, _ codetest.Guest) (any, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
		"broken": func(context.Context, codetest.Guest) (any, error) { return nil, errors.New("the child died") },
		"throws": func(_ context.Context, g codetest.Guest) (any, error) {
			return nil, g.Throw("TypeError", "x is undefined")
		},
	}}
	s := codeSpec(agent.PatternReAct)
	s.Code.Limits.Wall = 20 * time.Millisecond
	run := runCode(t, rt, s, ask("go"),
		answered(cell("c1", "slow")), answered(cell("c2", "nonsense(")), answered(cell("c3", "broken")),
		answered(cell("c4", "throws")), answered(text("done")))
	if run.err != nil {
		t.Fatalf("Run: %v", run.err)
	}
	for id, want := range map[string]string{"c1": "timeout", "c2": "SyntaxError", "c3": "the child died", "c4": "x is undefined"} {
		got := cellResult(t, run.result.Messages, id)
		if !strings.Contains(fmt.Sprint(got), want) {
			t.Errorf("%s = %v, want %q", id, got, want)
		}
	}
}

// Code mode with a zero limit, or with no engine, is refused before the
// model is asked anything; so is a tool that would shadow run_code.
func TestCodeModeIsRefusedWhenItCannotRun(t *testing.T) {
	t.Parallel()

	var c counted
	zero := codeSpec(agent.PatternReAct)
	zero.Code.Limits.Bridge = 0
	zero.Code.Limits.CallsPerRun = 0
	shadow := codeSpec(agent.PatternReAct, c.tool(agent.RunCodeToolName, "x"))
	clash := codeSpec(agent.PatternReAct, c.tool("search", "[]"), c.tool("call", "x"))
	clash.Discovery = &agent.Discovery{Search: "search", Tools: []agent.Tool{big(c.tool("deferred", "x"))}}
	for name, tc := range map[string]struct {
		rt   agent.CodeRuntime
		s    agent.Spec
		want string
	}{
		"zero":    {&codetest.Runtime{}, zero, "no Bridge, CallsPerRun"},
		"engine":  {nil, codeSpec(agent.PatternReAct), "no CodeRuntime"},
		"shadow":  {&codetest.Runtime{}, shadow, "already named"},
		"helpers": {&codetest.Runtime{}, clash, `"call" clashes`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			run := runCode(t, tc.rt, tc.s, ask("go"), answered(text("never")))
			if run.err == nil || !strings.Contains(run.err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", run.err, tc.want)
			}
			if len(run.model.calls) != 0 {
				t.Error("the model was asked")
			}
		})
	}
}

// With discovery on, a script finds and calls deferred tools through the
// run's own search, describe_tools and call_tool.
func TestAScriptFindsToolsThroughTheRunsSearch(t *testing.T) {
	t.Parallel()

	var c counted
	s := codeSpec(agent.PatternReAct, c.tool("graph", `["refund"]`))
	s.Discovery = &agent.Discovery{Search: "graph", Tools: []agent.Tool{big(c.tool("refund", "refunded"))}}
	rt := &codetest.Runtime{Scripts: map[string]codetest.Script{"go": func(_ context.Context, g codetest.Guest) (any, error) {
		return g.Call(agent.CallToolName, map[string]any{"name": "refund", "arguments": map[string]any{"repo": "x"}})
	}}}
	run := runCode(t, rt, s, ask("refund"), answered(cell("c1", "go")), answered(text("done")))
	if run.err != nil {
		t.Fatalf("Run: %v", run.err)
	}
	if got := cellResult(t, run.result.Messages, "c1"); got["value"] != "refunded" {
		t.Errorf("result = %v", got)
	}
	calls, _ := nested(run.events)
	if len(calls) != 1 || calls[0].Name != "refund" {
		t.Errorf("the event names %+v, want the deferred tool", calls)
	}
	prelude := rt.Cells()[0].Prelude
	for _, want := range []string{`search: __bind("graph")`, `__call("describe_tools"`, `__call("call_tool", {name: name`} {
		if !strings.Contains(prelude, want) {
			t.Errorf("the prelude lacks %s:\n%s", want, prelude)
		}
	}
	system := run.model.calls[0].System
	if !strings.Contains(system[len(system)-1].Text, "tools.search(args), tools.describe(names) and tools.call(name, args)") {
		t.Error("the code block does not map the discovery tools")
	}
}

// A run asked to wrap up refuses a script's next call, as it refuses the
// model's.
func TestAScriptsCallsRefuseAfterAWrapUp(t *testing.T) {
	t.Parallel()

	var run *agent.Run
	started := make(chan struct{})
	var after counted
	wrapping := agent.Tool{Name: "first", Invoke: func(context.Context, json.RawMessage) (string, error) {
		<-started
		_ = run.WrapUp("time is up")
		return "ok", nil
	}}
	rt := &codetest.Runtime{Scripts: map[string]codetest.Script{"go": func(_ context.Context, g codetest.Guest) (any, error) {
		if _, err := g.Call("first", nil); err != nil {
			return nil, err
		}
		_, err := g.Call("second", nil)
		return fmt.Sprint(err), nil
	}}}
	model := &fakeModel{turns: []turn{answered(cell("c1", "go")), answered(cell("c2", "go")), answered(text("done"))}}
	r, err := agent.New(func(agent.Endpoint) (agent.ModelClient, error) { return model, nil }, ReAct())
	if err != nil {
		t.Fatal(err)
	}
	run = r.WithCode(rt).Start(t.Context(), codeSpec(agent.PatternReAct, wrapping, after.tool("second", "x")),
		ask("go"), agent.Endpoint{BaseURL: "http://gateway/v1"}, nil)
	close(started)
	result, err := run.Wait()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if after.n() != 0 || !strings.Contains(fmt.Sprint(cellResult(t, result.Messages, "c1")["value"]), "time is up") {
		t.Errorf("the second call ran %d times; result %v", after.n(), cellResult(t, result.Messages, "c1"))
	}
	if got := toolText(result.Messages, "c2"); got != "time is up" || len(rt.Cells()) != 1 {
		t.Errorf("a script after the wrap-up = %q, after %d cells; want it refused unrun", got, len(rt.Cells()))
	}
}

// A run cancelled while its script works ends cancelled, not with an answer.
func TestACancelledRunEndsItsScript(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	stuck := agent.Tool{Name: "stuck", Invoke: func(ctx context.Context, _ json.RawMessage) (string, error) {
		cancel()
		<-ctx.Done()
		return "", ctx.Err()
	}}
	rt := &codetest.Runtime{Scripts: map[string]codetest.Script{"go": func(_ context.Context, g codetest.Guest) (any, error) {
		return g.Call("stuck", nil)
	}}}
	run := runCodeCtx(ctx, t, rt, codeSpec(agent.PatternReAct, stuck), ask("go"), answered(cell("c1", "go")))
	if !errors.Is(run.err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", run.err)
	}
}

// A record that cannot be read or written stops the script with the reason,
// and a script whose record cannot be opened does not run.
func TestARecordThatFailsStopsTheScript(t *testing.T) {
	t.Parallel()

	for _, step := range []string{"open", "lookup", "begin", "end"} {
		t.Run(step, func(t *testing.T) {
			t.Parallel()
			var list counted
			j := &codetest.Journal{}
			j.Fail = step
			rt := &codetest.Runtime{Scripts: map[string]codetest.Script{"go": listThenPost(0)}}
			run := runCodeCtx(agent.WithCallJournal(t.Context(), j), t, rt, codeSpec(agent.PatternReAct, list.tool("list", "[]")),
				ask("go"), answered(cell("c1", "go")), answered(text("done")))
			if run.err != nil {
				t.Fatalf("Run: %v", run.err)
			}
			if got := toolText(run.result.Messages, "c1"); !strings.Contains(got, "the database is down") {
				t.Errorf("result = %s", got)
			}
		})
	}
}

// A provider that gives two scripts the same call id gets two cells: the
// second neither replays the first's calls nor takes its clock.
func TestAReusedCallIDIsAnotherCell(t *testing.T) {
	t.Parallel()

	var list counted
	j := &codetest.Journal{}
	rt := &codetest.Runtime{Scripts: map[string]codetest.Script{"one": listThenPost(0), "two": listThenPost(0)}}
	ctx := agent.WithCallJournal(t.Context(), j)
	s := codeSpec(agent.PatternReAct, list.tool("list", "[]"))
	first := runCodeCtx(ctx, t, rt, s, ask("go"), answered(cell("call_0", "one")), answered(text("done")))
	second := runCodeCtx(ctx, t, rt, s, ask("go"), answered(cell("call_0", "two")), answered(text("done")))
	if first.err != nil || second.err != nil {
		t.Fatalf("Run: %v, %v", first.err, second.err)
	}
	if list.n() != 2 {
		t.Errorf("the tool was called %d times; the second script replayed the first's call", list.n())
	}
	if len(j.Cells()) != 2 {
		t.Errorf("the record holds %d cells, want 2", len(j.Cells()))
	}
}

// A call that asked to wait is made on the resume only if the script asks
// for the same call again: another tool, or other arguments, at its place
// ends the script, so an approval is never spent on a call nobody approved.
func TestAWaitingCallIsMadeOnlyAsItWasAsked(t *testing.T) {
	t.Parallel()

	gate := &gated{through: true}
	var other counted
	j := &codetest.Journal{}
	key := agent.CellKey("c1", "go")
	j.Put(key, 1, agent.JournalEntry{Name: "send", Args: json.RawMessage(`{"to":"sam"}`), Suspended: true})
	rt := &codetest.Runtime{Scripts: map[string]codetest.Script{"go": func(_ context.Context, g codetest.Guest) (any, error) {
		return g.Call("send", map[string]any{"to": "everyone"})
	}}}
	run := runCodeCtx(agent.WithCallJournal(t.Context(), j), t, rt, codeSpec(agent.PatternReAct, gate.tool("send"), other.tool("post", "x")),
		ask("go"), answered(cell("c1", "go")), answered(text("stopped")))
	if run.err != nil {
		t.Fatalf("Run: %v", run.err)
	}
	got := cellResult(t, run.result.Messages, "c1")
	if got["status"] != "error" || !strings.Contains(fmt.Sprint(got["error"]), "did not do the same thing again") || gate.made != 0 {
		t.Errorf("result = %v, made %d", got, gate.made)
	}
}

// A call replayed from the record is not counted against the run's calls,
// and it answers with the files count it had.
func TestAReplayedCallIsNotCountedAgain(t *testing.T) {
	t.Parallel()

	var list counted
	j := &codetest.Journal{}
	key := agent.CellKey("c1", "go")
	for i := 1; i <= 2; i++ {
		j.Put(key, i, agent.JournalEntry{Name: "list", Args: json.RawMessage(fmt.Sprintf(`{"i":%d}`, i-1)), Done: true, Output: "[]", Files: 1})
	}
	rt := &codetest.Runtime{Scripts: map[string]codetest.Script{"go": func(_ context.Context, g codetest.Guest) (any, error) {
		for i := range 3 {
			if _, err := g.Call("list", map[string]any{"i": i}); err != nil {
				return nil, err
			}
		}
		return "done", nil
	}}}
	s := codeSpec(agent.PatternReAct, list.tool("list", "[]"))
	s.Code.Limits.CallsPerRun = 1
	run := runCodeCtx(agent.WithCallJournal(t.Context(), j), t, rt, s, ask("go"), answered(cell("c1", "go")), answered(text("done")))
	got := cellResult(t, run.result.Messages, "c1")
	if got["status"] != "ok" || list.n() != 1 {
		t.Errorf("result = %v after %d real calls; want ok after 1", got, list.n())
	}
	if got["files_dropped"] != float64(2) {
		t.Errorf("files_dropped = %v, want the two the record kept", got["files_dropped"])
	}
}

// A call made as the script's time ran out is still written down, so the
// next run of the cell knows it happened.
func TestACallMadeAsTimeRunsOutIsRecorded(t *testing.T) {
	t.Parallel()

	slow := agent.Tool{Name: "slow", Invoke: func(context.Context, json.RawMessage) (string, error) {
		time.Sleep(60 * time.Millisecond)
		return "done", nil
	}}
	j := &codetest.Journal{}
	rt := &codetest.Runtime{Scripts: map[string]codetest.Script{"go": func(_ context.Context, g codetest.Guest) (any, error) {
		return g.Call("slow", nil)
	}}}
	s := codeSpec(agent.PatternReAct, slow)
	s.Code.Limits.Wall = 20 * time.Millisecond
	run := runCodeCtx(agent.WithCallJournal(t.Context(), j), t, rt, s, ask("go"), answered(cell("c1", "go")), answered(text("done")))
	if run.err != nil {
		t.Fatalf("Run: %v", run.err)
	}
	if e, ok := j.Entry(agent.CellKey("c1", "go"), 1); !ok || !e.Done {
		t.Errorf("the call is recorded %+v, %v; want done", e, ok)
	}
}

// With no record to replay from, a script cannot wait: a call that asks to
// fails the script, which is not run again with its calls made twice.
func TestAScriptWithNoRecordCannotWait(t *testing.T) {
	t.Parallel()

	gate := &gated{}
	var list counted
	rt := &codetest.Runtime{Scripts: map[string]codetest.Script{"go": func(_ context.Context, g codetest.Guest) (any, error) {
		if _, err := g.Call("list", nil); err != nil {
			return nil, err
		}
		return g.Call("send", nil)
	}}}
	run := runCode(t, rt, codeSpec(agent.PatternReAct, list.tool("list", "[]"), gate.tool("send")), ask("go"),
		answered(cell("c1", "go")), answered(text("could not send")))
	if run.err != nil {
		t.Fatalf("Run: %v, want the run to go on", run.err)
	}
	got := cellResult(t, run.result.Messages, "c1")
	if got["status"] != "error" || !strings.Contains(fmt.Sprint(got["error"]), "WaitError") ||
		!strings.Contains(fmt.Sprint(got["error"]), "a script here cannot") {
		t.Errorf("result = %v", got)
	}
}
