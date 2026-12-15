package patterns

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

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
