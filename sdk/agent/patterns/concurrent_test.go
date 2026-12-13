package patterns

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// askedFor is a turn that calls each named tool once, as c1, c2, … in order.
func askedFor(names ...string) agent.Message {
	msg := agent.Message{Role: agent.RoleAssistant}
	for i, name := range names {
		msg.ToolCalls = append(msg.ToolCalls, agent.ToolCall{
			ID: fmt.Sprintf("c%d", i+1), Name: name, Arguments: json.RawMessage(`{}`),
		})
	}
	return msg
}

// concurrent is a Concurrent tool that runs do.
func concurrent(name string, do func(ctx context.Context) (string, error)) agent.Tool {
	return agent.Tool{
		Name:       name,
		Schema:     json.RawMessage(`{"type":"object"}`),
		Concurrent: true,
		Invoke:     func(ctx context.Context, _ json.RawMessage) (string, error) { return do(ctx) },
	}
}

// journal is what happened, in the order it happened, across goroutines.
type journal struct {
	mu    sync.Mutex
	lines []string
}

func (j *journal) add(s string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.lines = append(j.lines, s)
}

func (j *journal) at(s string) int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Index(j.lines, s)
}

// meet waits until n callers have arrived, or a second has passed: false
// then, as a call made alone never meets the one after it.
func meet(arrived *sync.WaitGroup) bool {
	done := make(chan struct{})
	go func() {
		arrived.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(time.Second):
		return false
	}
}

func toolResults(msgs []agent.Message) []string {
	var out []string
	for _, m := range msgs {
		if m.Role == agent.RoleTool {
			out = append(out, m.ToolCallID+"="+m.Text())
		}
	}
	return out
}

// Two Concurrent calls of one turn are both running before either ends,
// and both are said to have started before either is said to have ended.
func TestConcurrentCallsOfATurnRunTogether(t *testing.T) {
	t.Parallel()

	var arrived sync.WaitGroup
	arrived.Add(2)
	both := func(context.Context) (string, error) {
		arrived.Done()
		if !meet(&arrived) {
			return "alone", nil
		}
		return "together", nil
	}
	events := make(chan agent.Event, 32)
	model := &fakeModel{turns: []turn{answered(askedFor("a", "b")), answered(text("done"))}}
	got, err := ReAct().Run(t.Context(), agent.Input{
		Spec: spec(concurrent("a", both), concurrent("b", both)), Messages: ask("go"), Model: model, Events: events,
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"c1=together", "c2=together"}; !slices.Equal(toolResults(got.Messages), want) {
		t.Errorf("results = %q, want %q", toolResults(got.Messages), want)
	}

	close(events)
	var kinds []string
	for e := range events {
		switch e.(type) {
		case agent.ToolCallEvent:
			kinds = append(kinds, "call")
		case agent.ToolResultEvent:
			kinds = append(kinds, "result")
		}
	}
	if want := []string{"call", "call", "result", "result"}; !slices.Equal(kinds, want) {
		t.Errorf("events = %q, want both calls said before either result", kinds)
	}
}

// A call whose tool is not Concurrent keeps its place: it starts once the
// batch before it has ended, and the batch after it starts once it has.
func TestASerialCallWaitsForTheBatchBeforeIt(t *testing.T) {
	t.Parallel()

	var j journal
	var arrived sync.WaitGroup
	arrived.Add(2)
	pair := func(name string) agent.Tool {
		return concurrent(name, func(context.Context) (string, error) {
			j.add(name + " start")
			arrived.Done()
			meet(&arrived)
			time.Sleep(20 * time.Millisecond)
			j.add(name + " end")
			return name, nil
		})
	}
	serial := agent.Tool{
		Name: "s", Schema: json.RawMessage(`{"type":"object"}`),
		Invoke: func(context.Context, json.RawMessage) (string, error) {
			j.add("s start")
			j.add("s end")
			return "s", nil
		},
	}
	after := concurrent("c", func(context.Context) (string, error) {
		j.add("c start")
		return "c", nil
	})

	model := &fakeModel{turns: []turn{answered(askedFor("a", "b", "s", "c")), answered(text("done"))}}
	got, err := ReAct().Run(t.Context(), agent.Input{
		Spec: spec(pair("a"), pair("b"), serial, after), Messages: ask("go"), Model: model,
	})
	if err != nil {
		t.Fatal(err)
	}
	if j.at("s start") < j.at("a end") || j.at("s start") < j.at("b end") {
		t.Errorf("s started before its batch ended: %q", j.lines)
	}
	if j.at("c start") < j.at("s end") {
		t.Errorf("c started before s ended: %q", j.lines)
	}
	if want := []string{"c1=a", "c2=b", "c3=s", "c4=c"}; !slices.Equal(toolResults(got.Messages), want) {
		t.Errorf("results = %q, want %q", toolResults(got.Messages), want)
	}
}

// Results are in the order the model asked for them, though the second
// call ends first.
func TestResultsAreInCallOrderWhateverEndsFirst(t *testing.T) {
	t.Parallel()

	secondDone := make(chan struct{})
	first := concurrent("first", func(context.Context) (string, error) {
		select {
		case <-secondDone:
		case <-time.After(time.Second):
		}
		return "first", nil
	})
	second := concurrent("second", func(context.Context) (string, error) {
		defer close(secondDone)
		return "second", nil
	})
	model := &fakeModel{turns: []turn{answered(askedFor("first", "second")), answered(text("done"))}}
	got, err := ReAct().Run(t.Context(), agent.Input{Spec: spec(first, second), Messages: ask("go"), Model: model})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"c1=first", "c2=second"}; !slices.Equal(toolResults(got.Messages), want) {
		t.Errorf("results = %q, want call order %q", toolResults(got.Messages), want)
	}
}

// A call that suspends the run leaves the rest of its batch to end and keep
// their results, and the batch after it unmade. The resume makes only the
// call that waited, then the batch after it.
func TestASuspensionInABatchKeepsTheRestOfIt(t *testing.T) {
	t.Parallel()

	var through atomic.Bool
	var sendAsked, postAsked, laterAsked atomic.Int32
	send := concurrent("send", func(context.Context) (string, error) {
		sendAsked.Add(1)
		if !through.Load() {
			return "", agent.Suspend("waiting for a person")
		}
		return "sent", nil
	})
	post := concurrent("post", func(context.Context) (string, error) {
		postAsked.Add(1)
		return "posted", nil
	})
	later := agent.Tool{
		Name: "later", Schema: json.RawMessage(`{"type":"object"}`),
		Invoke: func(context.Context, json.RawMessage) (string, error) {
			laterAsked.Add(1)
			return "later", nil
		},
	}
	s := spec(send, post, later)

	model := &fakeModel{turns: []turn{answered(askedFor("send", "post", "later"))}}
	first, err := ReAct().Run(t.Context(), agent.Input{Spec: s, Messages: ask("go"), Model: model})
	if !errors.Is(err, agent.ErrSuspended) {
		t.Fatalf("err = %v, want one that matches ErrSuspended", err)
	}
	if want := []string{"c2=posted"}; !slices.Equal(toolResults(first.Messages), want) {
		t.Errorf("results = %q, want the batch's other call kept: %q", toolResults(first.Messages), want)
	}
	if n := laterAsked.Load(); n != 0 {
		t.Errorf("the batch after the suspension was made %d times", n)
	}

	through.Store(true)
	resumed := &fakeModel{turns: []turn{answered(text("done"))}}
	second, err := ReAct().Run(t.Context(), agent.Input{Spec: s, Messages: first.Messages, Model: resumed})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"c2=posted", "c1=sent", "c3=later"}; !slices.Equal(toolResults(second.Messages), want) {
		t.Errorf("results = %q, want %q", toolResults(second.Messages), want)
	}
	if s, p, l := sendAsked.Load(), postAsked.Load(), laterAsked.Load(); s != 2 || p != 1 || l != 1 {
		t.Errorf("asked send %d, post %d, later %d times; want 2, 1, 1", s, p, l)
	}
}

// A cancel ends the turn only once every call of the batch has stopped, and
// none of the interrupted calls' results reach the history.
func TestACancelledBatchEndsOnceEveryCallHasStopped(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	var stopped atomic.Bool
	quitter := concurrent("quitter", func(context.Context) (string, error) {
		cancel()
		return "never seen", nil
	})
	lingerer := concurrent("lingerer", func(ctx context.Context) (string, error) {
		<-ctx.Done()
		time.Sleep(50 * time.Millisecond)
		stopped.Store(true)
		return "never seen", nil
	})
	model := &fakeModel{turns: []turn{answered(askedFor("quitter", "lingerer")), answered(text("unreachable"))}}
	got, err := ReAct().Run(ctx, agent.Input{Spec: spec(quitter, lingerer), Messages: ask("go"), Model: model})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if !stopped.Load() {
		t.Error("the run ended while a call of its batch was still running")
	}
	if r := toolResults(got.Messages); len(r) != 0 {
		t.Errorf("results of a cancelled batch reached the history: %q", r)
	}
}

// Six Concurrent calls in one turn run four at a time.
func TestABatchRunsFourCallsAtATime(t *testing.T) {
	t.Parallel()

	var running, most atomic.Int32
	busy := func(context.Context) (string, error) {
		n := running.Add(1)
		for {
			m := most.Load()
			if n <= m || most.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
		running.Add(-1)
		return "ok", nil
	}
	var tools []agent.Tool
	var names []string
	for i := range 6 {
		name := fmt.Sprintf("t%d", i)
		names = append(names, name)
		tools = append(tools, concurrent(name, busy))
	}
	model := &fakeModel{turns: []turn{answered(askedFor(names...)), answered(text("done"))}}
	got, err := ReAct().Run(t.Context(), agent.Input{Spec: spec(tools...), Messages: ask("go"), Model: model})
	if err != nil {
		t.Fatal(err)
	}
	if m := most.Load(); m != together {
		t.Errorf("at most %d ran at once, want %d", m, together)
	}
	if n := len(toolResults(got.Messages)); n != 6 {
		t.Errorf("%d results, want 6", n)
	}
}

// A tool that panics in a batch panics in the caller, as it would alone,
// once the rest of the batch has ended.
func TestAPanicInABatchReachesTheCaller(t *testing.T) {
	t.Parallel()

	var ended atomic.Bool
	boom := concurrent("boom", func(context.Context) (string, error) { panic("tool broke") })
	other := concurrent("other", func(context.Context) (string, error) {
		time.Sleep(20 * time.Millisecond)
		ended.Store(true)
		return "ok", nil
	})
	model := &fakeModel{turns: []turn{answered(askedFor("boom", "other")), answered(text("done"))}}

	defer func() {
		if p := recover(); p != "tool broke" {
			t.Errorf("recovered %v, want the tool's panic", p)
		}
		if !ended.Load() {
			t.Error("the panic reached the caller before the rest of the batch ended")
		}
	}()
	_, _ = ReAct().Run(t.Context(), agent.Input{Spec: spec(boom, other), Messages: ask("go"), Model: model})
	t.Error("the run returned; want the tool's panic")
}

// A pattern of its own makes a turn's calls with CallTools, the same way:
// Concurrent calls together, results in call order, then the turn's files.
func TestCallToolsRunsATurnAsThePatternsDo(t *testing.T) {
	t.Parallel()

	var arrived sync.WaitGroup
	arrived.Add(2)
	both := func(context.Context) (string, error) {
		arrived.Done()
		if !meet(&arrived) {
			return "alone", nil
		}
		return "together", nil
	}
	s := spec(concurrent("a", both), concurrent("b", both), attaching("read_attachment", "screen.png", image("a1")))
	turn := askedFor("a", "b", "read_attachment")

	got, err := CallTools(t.Context(), agent.Input{Spec: s}, turn.ToolCalls)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"c1=together", "c2=together", "c3=screen.png"}; !slices.Equal(toolResults(got), want) {
		t.Errorf("results = %q, want %q", toolResults(got), want)
	}
	if last := got[len(got)-1]; last.Role != agent.RoleUser || !last.Attached {
		t.Errorf("last message = %+v, want the turn's files after its results", last)
	}
}

// ReWOO runs Concurrent steps next to each other together, as a turn's
// calls are, except a step that reads the evidence of one in its batch: it
// waits for that step, and gets its output.
func TestReWOORunsIndependentStepsTogether(t *testing.T) {
	t.Parallel()

	var arrived sync.WaitGroup
	arrived.Add(2)
	var j journal
	var used string
	look := func(name string) agent.Tool {
		return concurrent(name, func(context.Context) (string, error) {
			j.add(name + " start")
			arrived.Done()
			ran := "alone"
			if meet(&arrived) {
				ran = "together"
			}
			j.add(name + " " + ran)
			j.add(name + " end")
			return ran, nil
		})
	}
	reads := agent.Tool{
		Name: "reads", Schema: json.RawMessage(`{"type":"object"}`), Concurrent: true,
		Invoke: func(_ context.Context, args json.RawMessage) (string, error) {
			j.add("reads start")
			var in struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(args, &in)
			used = in.Text
			return "read", nil
		},
	}
	model := &fakeModel{turns: []turn{
		submitted(`[
			{"tool":"a","args":{},"why":"one"},
			{"tool":"b","args":{},"why":"two"},
			{"tool":"reads","args":{"text":"#E2"},"why":"uses two"}]`),
		answered(text("done")),
	}}
	if _, err := ReWOO().Run(t.Context(), agent.Input{
		Spec: rewooSpec(look("a"), look("b"), reads), Messages: ask("go"), Model: model,
	}); err != nil {
		t.Fatal(err)
	}
	if j.at("a together") < 0 || j.at("b together") < 0 {
		t.Errorf("steps 1 and 2 did not run together: %q", j.lines)
	}
	if used != "together" {
		t.Errorf("the third step read %q, want step 2's output", used)
	}
	if j.at("reads start") < j.at("b end") {
		t.Errorf("the step reading #E2 started before step 2 ended: %q", j.lines)
	}
}

// A step that reads no evidence from its own batch reads earlier batches'
// freely: #E1 from a batch before is filled in.
func TestReadsStepLooksOnlyInsideTheBatch(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		args   string
		lo, hi int
		want   bool
	}{
		{`{"q":"#E2"}`, 2, 3, true},
		{`{"q":"#E1"}`, 2, 3, false},
		{`{"q":"#E12"}`, 1, 2, false},
		{`{"q":"see #E3 and #E1"}`, 3, 3, true},
		{`{}`, 1, 5, false},
	} {
		if got := readsStep(json.RawMessage(c.args), c.lo, c.hi); got != c.want {
			t.Errorf("readsStep(%s, %d, %d) = %v, want %v", c.args, c.lo, c.hi, got, c.want)
		}
	}
}

// A tool found by search and marked Concurrent runs beside others when it is
// called through call_tool.
func TestFoundToolsCalledThroughCallToolRunTogether(t *testing.T) {
	t.Parallel()

	var arrived sync.WaitGroup
	arrived.Add(2)
	both := func(context.Context) (string, error) {
		arrived.Done()
		if !meet(&arrived) {
			return "alone", nil
		}
		return "together", nil
	}
	s := spec(tool("graph", "[]", nil, nil), concurrent("direct", both))
	s.Discovery = &agent.Discovery{Search: "graph", Tools: []agent.Tool{
		concurrent("github__list_issues", both), big(tool("github__padding", "", nil, nil)),
	}}
	turnCalls := agent.Message{Role: agent.RoleAssistant, ToolCalls: []agent.ToolCall{
		{ID: "c1", Name: "direct", Arguments: json.RawMessage(`{}`)},
		{ID: "c2", Name: agent.CallToolName, Arguments: json.RawMessage(`{"name":"github__list_issues","arguments":{}}`)},
	}}
	model := &fakeModel{turns: []turn{answered(turnCalls), answered(text("done"))}}
	r, err := agent.New(func(agent.Endpoint) (agent.ModelClient, error) { return model, nil }, ReAct())
	if err != nil {
		t.Fatal(err)
	}
	got, err := r.Run(t.Context(), s, ask("go"), agent.Endpoint{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"c1=together", "c2=together"}; !slices.Equal(toolResults(got.Messages), want) {
		t.Errorf("results = %q, want %q", toolResults(got.Messages), want)
	}
}
