package patterns

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/agent/codetest"
)

// directNote is the line a direct call to the script's tool name ends with.
func directNote(name string) string {
	return "\n\n(" + name + " is a script's tool, called here directly. From run_code a script calls it as tools." +
		name + "(args), and can chain it with other calls.)"
}

// callingAs is a turn whose one call is to name, under call id id.
func callingAs(id, name, args string) agent.Message {
	m := calling(name, args)
	m.ToolCalls[0].ID = id
	return m
}

// resultEvent is the result event said for call id.
func resultEvent(t *testing.T, evs []agent.Event, id string) agent.ToolResultEvent {
	t.Helper()
	for _, e := range evs {
		if r, ok := e.(agent.ToolResultEvent); ok && r.ID == id {
			return r
		}
	}
	t.Fatalf("no result event for %s", id)
	return agent.ToolResultEvent{}
}

// A script's tool the model calls directly runs, once, as a direct call:
// under its own name, and its result ends with how a script calls it.
func TestADirectCallToAScriptsToolRunsIt(t *testing.T) {
	t.Parallel()

	for _, p := range []agent.PatternName{agent.PatternReAct, agent.PatternPlan} {
		t.Run(string(p), func(t *testing.T) {
			t.Parallel()
			var c counted
			var turns []turn
			if p == agent.PatternPlan {
				turns = append(turns, answered(text("1. look it up")))
			}
			turns = append(turns, answered(calling("lookup", `{"repo":"x"}`)), answered(text("done")))
			run := runCode(t, &codetest.Runtime{}, codeSpec(p, c.tool("lookup", "found")), ask("look"), turns...)
			if run.err != nil {
				t.Fatalf("Run: %v", run.err)
			}
			want := "found" + directNote("lookup")
			if got := toolText(run.result.Messages, "call_1"); got != want {
				t.Errorf("read %q, want %q", got, want)
			}
			if !slices.Equal(c.ids, []string{"call_1"}) {
				t.Errorf("lookup ran under %v, want once as call_1", c.ids)
			}
			if r := resultEvent(t, run.events, "call_1"); r.Name != "lookup" || r.Err != "" || r.Output != want {
				t.Errorf("result event = %+v", r)
			}
			if _, ok := toolNamed(run.model.calls[0].Tools, "lookup"); ok {
				t.Error("the script's tool is given to the model")
			}
		})
	}
}

// A script's tool that fails when called directly is read as failed, with
// the same line: the model fixes the call from the tool's own words.
func TestADirectCallToAScriptsToolThatFailsSaysSo(t *testing.T) {
	t.Parallel()

	failing := agent.Tool{Name: "lookup", Invoke: func(context.Context, json.RawMessage) (string, error) {
		return "", errors.New(`no repo named "x"`)
	}}
	run := runCode(t, &codetest.Runtime{}, codeSpec(agent.PatternReAct, failing), ask("look"),
		answered(calling("lookup", `{"repo":"x"}`)), answered(text("done")))
	if run.err != nil {
		t.Fatalf("Run: %v", run.err)
	}
	want := `no repo named "x"` + directNote("lookup")
	if got := toolText(run.result.Messages, "call_1"); got != want {
		t.Errorf("read %q, want %q", got, want)
	}
	if r := resultEvent(t, run.events, "call_1"); r.Err != want {
		t.Errorf("result event's failure = %q, want %q", r.Err, want)
	}
}

// A script's tool that suspends the run when called directly suspends it,
// as any direct call: no result is written for the model to read.
func TestADirectCallToAScriptsToolCanSuspendTheRun(t *testing.T) {
	t.Parallel()

	gate := &waiting{}
	run := runCode(t, &codetest.Runtime{}, codeSpec(agent.PatternReAct, gate.tool("send")), ask("send it"),
		answered(calling("send", `{}`)))
	if !errors.Is(run.err, agent.ErrSuspended) {
		t.Fatalf("err = %v, want a suspension", run.err)
	}
	if !slices.Equal(gate.asked, []string{"call_1"}) {
		t.Errorf("send was asked %v, want once as call_1", gate.asked)
	}
	for _, m := range run.result.Messages {
		if m.Role == agent.RoleTool && m.ToolCallID == "call_1" {
			t.Errorf("the suspended call has a result: %q", m.Text())
		}
	}
}

// A run asked to wrap up refuses a direct call to a script's tool, as it
// refuses a script's call to it.
func TestADirectCallToAScriptsToolRefusesAfterAWrapUp(t *testing.T) {
	t.Parallel()

	var run *agent.Run
	started := make(chan struct{})
	var after counted
	wrapping := agent.Tool{Name: "first", Invoke: func(context.Context, json.RawMessage) (string, error) {
		<-started
		_ = run.WrapUp("time is up")
		return "ok", nil
	}}
	model := &fakeModel{turns: []turn{
		answered(callingAs("call_1", "first", `{}`)), answered(callingAs("call_2", "second", `{"repo":"x"}`)), answered(text("done")),
	}}
	r, err := agent.New(func(agent.Endpoint) (agent.ModelClient, error) { return model, nil }, ReAct())
	if err != nil {
		t.Fatal(err)
	}
	run = r.WithCode(&codetest.Runtime{}).Start(t.Context(),
		codeSpec(agent.PatternReAct, wrapping, after.tool("second", "x")),
		ask("go"), agent.Endpoint{BaseURL: "http://gateway/v1"}, nil)
	close(started)
	result, err := run.Wait()
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got, want := toolText(result.Messages, "call_1"), "ok"+directNote("first"); got != want {
		t.Errorf("first read %q, want %q", got, want)
	}
	if got, want := toolText(result.Messages, "call_2"), "time is up"+directNote("second"); got != want || after.n() != 0 {
		t.Errorf("second read %q after %d calls, want %q, unrun", got, after.n(), want)
	}
}

// A turn of several calls, each to its own id.
func callingMany(calls ...agent.ToolCall) agent.Message {
	return agent.Message{Role: agent.RoleAssistant, ToolCalls: calls}
}

// Two direct calls in one turn both run, each with its own line; two of a
// script's tools that run concurrently run beside each other, as they would
// if the model had them.
func TestTwoDirectCallsInOneTurnRunAndCanRunTogether(t *testing.T) {
	t.Parallel()

	started := make(chan string, 2)
	both := make(chan struct{})
	together := func(name string) agent.Tool {
		return agent.Tool{Name: name, Concurrent: true, Invoke: func(ctx context.Context, _ json.RawMessage) (string, error) {
			started <- name
			select {
			case <-both:
				return name + " ran", nil
			case <-time.After(5 * time.Second):
				return "", errors.New(name + " ran alone")
			}
		}}
	}
	go func() {
		for range 2 {
			select {
			case <-started:
			case <-t.Context().Done():
				return
			}
		}
		close(both)
	}()
	run := runCode(t, &codetest.Runtime{}, codeSpec(agent.PatternReAct, together("Read"), together("Grep")), ask("look"),
		answered(callingMany(
			agent.ToolCall{ID: "c1", Name: "Read", Arguments: json.RawMessage(`{}`)},
			agent.ToolCall{ID: "c2", Name: "Grep", Arguments: json.RawMessage(`{}`)},
		)), answered(text("done")))
	if run.err != nil {
		t.Fatalf("Run: %v", run.err)
	}
	for id, name := range map[string]string{"c1": "Read", "c2": "Grep"} {
		if got, want := toolText(run.result.Messages, id), name+" ran"+directNote(name); got != want {
			t.Errorf("%s read %q, want %q", id, got, want)
		}
	}
}

// What a script's tool attaches when called directly reaches the model, as
// a direct tool's does; the line goes on its text only.
func TestADirectCallKeepsWhatTheToolAttaches(t *testing.T) {
	t.Parallel()

	run := runCode(t, &codetest.Runtime{},
		codeSpec(agent.PatternReAct, attaching("read_attachment", "screen.png, 300 KB", image("a2"))), ask("look"),
		answered(callingAs("c1", "read_attachment", `{}`)), answered(text("done")))
	if run.err != nil {
		t.Fatalf("Run: %v", run.err)
	}
	if got, want := toolText(run.result.Messages, "c1"), "screen.png, 300 KB"+directNote("read_attachment"); got != want {
		t.Errorf("read %q, want %q", got, want)
	}
	msgs := run.model.calls[1].Messages
	files := msgs[len(msgs)-1]
	if files.Role != agent.RoleUser || len(files.Content) != 2 || files.Content[1].Blob == nil || files.Content[1].Blob.Ref != "a2" {
		t.Errorf("the files went as %+v", files)
	}
}

// A direct call whose arguments are not JSON runs nothing, and reads as any
// such call does, with no line.
func TestADirectCallWithBrokenArgumentsRunsNothing(t *testing.T) {
	t.Parallel()

	var c counted
	run := runCode(t, &codetest.Runtime{}, codeSpec(agent.PatternReAct, c.tool("lookup", "found")), ask("look"),
		answered(calling("lookup", `{bad`)), answered(text("done")))
	if run.err != nil {
		t.Fatalf("Run: %v", run.err)
	}
	if got := toolText(run.result.Messages, "call_1"); got != "the arguments were not valid JSON; call the tool again with corrected arguments" || c.n() != 0 {
		t.Errorf("read %q after %d calls", got, c.n())
	}
}

// Direct calls are not a script's: a run whose scripts may make one call
// makes two directly, and its script still makes its one.
func TestDirectCallsDoNotCountTowardsAScriptsCalls(t *testing.T) {
	t.Parallel()

	var c counted
	s := codeSpec(agent.PatternReAct, c.tool("lookup", "found"))
	s.Code.Limits.CallsPerRun = 1
	rt := &codetest.Runtime{Scripts: map[string]codetest.Script{"go": func(_ context.Context, g codetest.Guest) (any, error) {
		return g.Call("lookup", map[string]any{"repo": "x"})
	}}}
	run := runCode(t, rt, s, ask("look"),
		answered(callingAs("d1", "lookup", `{"repo":"x"}`)), answered(callingAs("d2", "lookup", `{"repo":"x"}`)),
		answered(cell("c1", "go")), answered(text("done")))
	if run.err != nil {
		t.Fatalf("Run: %v", run.err)
	}
	if got := cellResult(t, run.result.Messages, "c1"); got["status"] != "ok" || c.n() != 3 {
		t.Errorf("the script read %v after %d calls, want ok after 3", got, c.n())
	}
}

// A run parked on a direct call to a script's tool makes that call again
// on resume, and reads its result with the line.
func TestADirectCallThatParkedIsMadeOnResume(t *testing.T) {
	t.Parallel()

	gate := &waiting{}
	s := codeSpec(agent.PatternReAct, gate.tool("send"))
	parked := runCode(t, &codetest.Runtime{}, s, ask("send it"), answered(calling("send", `{}`)))
	if !errors.Is(parked.err, agent.ErrSuspended) {
		t.Fatalf("err = %v, want a suspension", parked.err)
	}
	gate.through = true
	resumed := runCode(t, &codetest.Runtime{}, s, parked.result.Messages, answered(text("sent it")))
	if resumed.err != nil {
		t.Fatalf("resume: %v", resumed.err)
	}
	if got, want := toolText(resumed.result.Messages, "call_1"), "sent"+directNote("send"); got != want {
		t.Errorf("read %q, want %q", got, want)
	}
	if !slices.Equal(gate.asked, []string{"call_1", "call_1"}) {
		t.Errorf("send was asked %v, want once before the park and once after", gate.asked)
	}
}

// A ReWOO plan is not a direct call: a step naming a tool the plan was not
// offered, a script's or none at all, runs nothing, and its evidence says
// where the tool is, with no line. The step is still said as a call and its
// refusal, in code mode and out of it.
func TestAPlanStepNamingAToolItWasNotOfferedRunsNothing(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, tool, want string
		code             bool
	}{
		{name: "a script's tool", tool: "lookup", code: true, want: "lookup is not called directly here: call it from run_code"},
		{name: "no tool, out of code mode", tool: "deploy", want: `there is no tool named "deploy" available in this step`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var c counted
			s := rewooSpec(c.tool("lookup", "found"))
			var rt agent.CodeRuntime
			if tc.code {
				s, rt = codeSpec(agent.PatternReWOO, c.tool("lookup", "found")), &codetest.Runtime{}
			}
			run := runCode(t, rt, s, ask("look"),
				submitted(`[{"tool":"`+tc.tool+`","args":{"repo":"x"},"why":"a"}]`), answered(text("could not")))
			if run.err != nil {
				t.Fatalf("Run: %v", run.err)
			}
			evidence := lastToolMessage(t, run.model.calls[1].Messages)
			if c.n() != 0 || !strings.Contains(evidence, tc.want) || strings.Contains(evidence, "called here directly") {
				t.Errorf("lookup ran %d times; evidence:\n%s", c.n(), evidence)
			}
			said := false
			for _, e := range run.events {
				if call, ok := e.(agent.ToolCallEvent); ok && call.ID == "#E1" && call.Name == tc.tool {
					said = true
				}
			}
			if r := resultEvent(t, run.events, "#E1"); !said || r.Name != tc.tool || r.Err != "unknown tool" {
				t.Errorf("the step was said %v, its result %+v; want a call and an unknown-tool result", said, r)
			}
		})
	}
}

// A person who denies a parked direct call is read as the tool's refusal,
// with the line, and the run carries on.
func TestADirectCallDeniedOnResumeReadsTheRefusal(t *testing.T) {
	t.Parallel()

	denied := false
	gate := agent.Tool{Name: "send", Invoke: func(context.Context, json.RawMessage) (string, error) {
		if !denied {
			return "", agent.Suspend("waiting for a person")
		}
		return "", errors.New("a person declined it")
	}}
	s := codeSpec(agent.PatternReAct, gate)
	parked := runCode(t, &codetest.Runtime{}, s, ask("send it"), answered(calling("send", `{}`)))
	if !errors.Is(parked.err, agent.ErrSuspended) {
		t.Fatalf("err = %v, want a suspension", parked.err)
	}
	denied = true
	resumed := runCode(t, &codetest.Runtime{}, s, parked.result.Messages, answered(text("not sent")))
	if resumed.err != nil {
		t.Fatalf("resume: %v", resumed.err)
	}
	if got, want := toolText(resumed.result.Messages, "call_1"), "a person declined it"+directNote("send"); got != want {
		t.Errorf("read %q, want %q", got, want)
	}
}

// One turn may mix a direct call to a script's tool, a script, and a name
// no one has: each is answered as it would be alone, in call order.
func TestATurnMixingDirectCallsScriptsAndUnknownNames(t *testing.T) {
	t.Parallel()

	var c counted
	rt := &codetest.Runtime{Scripts: map[string]codetest.Script{"go": func(_ context.Context, g codetest.Guest) (any, error) {
		return g.Call("lookup", map[string]any{"repo": "y"})
	}}}
	source, _ := json.Marshal(map[string]string{"source": "go"})
	run := runCode(t, rt, codeSpec(agent.PatternReAct, c.tool("lookup", "found")), ask("look"),
		answered(callingMany(
			agent.ToolCall{ID: "d1", Name: "lookup", Arguments: json.RawMessage(`{"repo":"x"}`)},
			agent.ToolCall{ID: "c1", Name: agent.RunCodeToolName, Arguments: source},
			agent.ToolCall{ID: "u1", Name: "nope", Arguments: json.RawMessage(`{}`)},
		)), answered(text("done")))
	if run.err != nil {
		t.Fatalf("Run: %v", run.err)
	}
	if got := toolText(run.result.Messages, "d1"); got != "found"+directNote("lookup") {
		t.Errorf("the direct call read %q", got)
	}
	if got := cellResult(t, run.result.Messages, "c1"); got["status"] != "ok" {
		t.Errorf("the script read %v", got)
	}
	if got := toolText(run.result.Messages, "u1"); got != `there is no tool named "nope" among your tools or a script's` {
		t.Errorf("the unknown name read %q", got)
	}
	if c.n() != 2 || c.ids[0] != "d1" {
		t.Errorf("lookup ran under %v, want the direct call first, then the script's", c.ids)
	}
}
