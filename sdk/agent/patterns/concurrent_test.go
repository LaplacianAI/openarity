package patterns

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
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

// meetWithin is how long a caller waits at a barrier for the rest.
const meetWithin = time.Second

// A barrier tells callers whether all of them arrived.
type barrier struct {
	mu   sync.Mutex
	left int
	all  chan struct{}
}

func newBarrier(n int) *barrier { return &barrier{left: n, all: make(chan struct{})} }

// meet arrives, and waits for the rest for meetWithin at most: false then, as
// a call made alone never meets the one after it.
func (b *barrier) meet() bool {
	b.mu.Lock()
	if b.left--; b.left == 0 {
		close(b.all)
	}
	b.mu.Unlock()
	t := time.NewTimer(meetWithin)
	defer t.Stop()
	select {
	case <-b.all:
		return true
	case <-t.C:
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

	arrived := newBarrier(2)
	both := func(context.Context) (string, error) {
		if !arrived.meet() {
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
	arrived := newBarrier(2)
	pair := func(name string) agent.Tool {
		return concurrent(name, func(context.Context) (string, error) {
			j.add(name + " start")
			arrived.meet()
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
// call that waited, then the batch after it, and the turn's results end in
// the order of its calls.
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
	if want := []string{"c1=sent", "c2=posted", "c3=later"}; !slices.Equal(toolResults(second.Messages), want) {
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
	started := make(chan struct{})
	var stopped atomic.Bool
	quitter := concurrent("quitter", func(context.Context) (string, error) {
		<-started
		cancel()
		return "never seen", nil
	})
	lingerer := concurrent("lingerer", func(ctx context.Context) (string, error) {
		close(started)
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

// A context cancelled before the turn runs none of a batch's calls, and says
// none started.
func TestACancelledTurnStartsNoCallOfABatch(t *testing.T) {
	t.Parallel()

	var ran atomic.Int32
	var tools []agent.Tool
	var names []string
	for i := range 4 {
		name := fmt.Sprintf("t%d", i)
		names = append(names, name)
		tools = append(tools, concurrent(name, func(context.Context) (string, error) {
			ran.Add(1)
			return "ran", nil
		}))
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	events := make(chan agent.Event, 32)
	got, err := CallTools(ctx, agent.Input{Spec: spec(tools...), Events: events}, askedFor(names...).ToolCalls)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if n := ran.Load(); n != 0 {
		t.Errorf("%d calls ran on a cancelled context, want none", n)
	}
	close(events)
	for e := range events {
		if c, ok := e.(agent.ToolCallEvent); ok {
			t.Errorf("call %s was said to start on a cancelled context", c.ID)
		}
	}
	if len(got) != 0 {
		t.Errorf("messages = %+v, want none", got)
	}
}

// held is six Concurrent tools, t0 to t5, that say when they start and hold
// until released.
func held(starts chan<- string, release <-chan struct{}) ([]agent.Tool, []string) {
	var tools []agent.Tool
	var names []string
	for i := range 6 {
		name := fmt.Sprintf("t%d", i)
		names = append(names, name)
		tools = append(tools, concurrent(name, func(ctx context.Context) (string, error) {
			starts <- name
			select {
			case <-release:
			case <-ctx.Done():
			}
			return name, nil
		}))
	}
	return tools, names
}

// Six Concurrent calls in one turn run four at a time, the first four first,
// and the rest in call order as slots free; each is said to start in call
// order.
func TestABatchRunsFourCallsAtATimeInCallOrder(t *testing.T) {
	t.Parallel()

	starts := make(chan string, 6)
	release := make(chan struct{})
	tools, names := held(starts, release)
	events := make(chan agent.Event, 64)
	done := make(chan error, 1)
	var got []agent.Message
	go func() {
		var err error
		got, err = CallTools(t.Context(), agent.Input{Spec: spec(tools...), Events: events}, askedFor(names...).ToolCalls)
		done <- err
	}()

	var first []string
	for range CallsAtOnce {
		first = append(first, <-starts)
	}
	slices.Sort(first)
	if want := names[:CallsAtOnce]; !slices.Equal(first, want) {
		t.Errorf("first to start = %q, want %q", first, want)
	}
	select {
	case name := <-starts:
		t.Errorf("%s started while four calls held every slot", name)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if n := len(toolResults(got)); n != 6 {
		t.Errorf("%d results, want 6", n)
	}

	close(events)
	var said []string
	for e := range events {
		if c, ok := e.(agent.ToolCallEvent); ok {
			said = append(said, c.ID)
		}
	}
	if want := []string{"c1", "c2", "c3", "c4", "c5", "c6"}; !slices.Equal(said, want) {
		t.Errorf("calls said to start = %q, want call order %q", said, want)
	}
}

// A cancel while calls wait for a slot starts none of them: the turn ends
// once the running four have stopped, with no result for any.
func TestACancelStartsNoCallWaitingForASlot(t *testing.T) {
	t.Parallel()

	starts := make(chan string, 6)
	tools, names := held(starts, make(chan struct{}))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	var got []agent.Message
	go func() {
		var err error
		got, err = CallTools(ctx, agent.Input{Spec: spec(tools...)}, askedFor(names...).ToolCalls)
		done <- err
	}()
	for range CallsAtOnce {
		<-starts
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	close(starts)
	for name := range starts {
		t.Errorf("%s started after the cancel", name)
	}
	if len(got) != 0 {
		t.Errorf("messages = %+v, want none", got)
	}
}

// A tool that panics in a batch panics in the caller, as it would alone,
// once the rest of the batch has ended, with the stack it panicked on.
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
		p, ok := recover().(*agent.PanicError)
		if !ok || p.Value != "tool broke" || !strings.Contains(string(p.Stack), "concurrent_test.go") {
			t.Errorf("recovered %v, want the tool's panic with the stack it panicked on", p)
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

	arrived := newBarrier(2)
	both := func(context.Context) (string, error) {
		if !arrived.meet() {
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

	arrived := newBarrier(2)
	var j journal
	var used string
	look := func(name string) agent.Tool {
		return concurrent(name, func(context.Context) (string, error) {
			j.add(name + " start")
			ran := "alone"
			if arrived.meet() {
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
		{`{"q":"\u0023E2"}`, 2, 2, true},
		{`{"q":["a",{"r":"#E2"}]}`, 2, 2, true},
		{`{"#E2":"x"}`, 2, 2, false},
		{`not json #E2`, 2, 2, true},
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

	arrived := newBarrier(2)
	both := func(context.Context) (string, error) {
		if !arrived.meet() {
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

// A tool that ends its own goroutine in a batch answers that it stopped, and
// the rest of the batch keeps its results.
func TestAToolThatEndsItsGoroutineAnswersThatItStopped(t *testing.T) {
	t.Parallel()

	quits := concurrent("quits", func(context.Context) (string, error) {
		runtime.Goexit()
		return "", nil
	})
	fine := concurrent("fine", func(context.Context) (string, error) { return "fine", nil })
	got, err := CallTools(t.Context(), agent.Input{Spec: spec(quits, fine)}, askedFor("quits", "fine").ToolCalls)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"c1=" + stoppedWithoutAnswer, "c2=fine"}; !slices.Equal(toolResults(got), want) {
		t.Errorf("results = %q, want %q", toolResults(got), want)
	}
}

// A pattern of its own that makes a turn with CallTools gets the suspension
// back, with the results of the rest of the batch, and none for the call
// that suspended or the calls after it.
func TestCallToolsReturnsASuspensionWithTheBatchsResults(t *testing.T) {
	t.Parallel()

	waits := concurrent("waits", func(context.Context) (string, error) {
		return "", agent.Suspend("waiting for a person")
	})
	fine := concurrent("fine", func(context.Context) (string, error) { return "fine", nil })
	later := agent.Tool{
		Name: "later", Schema: json.RawMessage(`{"type":"object"}`),
		Invoke: func(context.Context, json.RawMessage) (string, error) { return "later", nil },
	}
	got, err := CallTools(t.Context(), agent.Input{Spec: spec(waits, fine, later)}, askedFor("waits", "fine", "later").ToolCalls)
	if !errors.Is(err, agent.ErrSuspended) {
		t.Fatalf("err = %v, want one that matches ErrSuspended", err)
	}
	if want := []string{"c2=fine"}; !slices.Equal(toolResults(got), want) {
		t.Errorf("results = %q, want %q", toolResults(got), want)
	}
}

// A resumed turn's results are sorted into the order of its calls; one for
// no call of the turn goes last.
func TestInCallOrderPutsAStrangerLast(t *testing.T) {
	t.Parallel()

	result := func(id string) agent.Message { return agent.Message{Role: agent.RoleTool, ToolCallID: id} }
	got := []agent.Message{result("c3"), result("x"), result("c1"), result("c2")}
	inCallOrder(got, askedFor("a", "b", "c").ToolCalls)
	var ids []string
	for _, m := range got {
		ids = append(ids, m.ToolCallID)
	}
	if want := []string{"c1", "c2", "c3", "x"}; !slices.Equal(ids, want) {
		t.Errorf("order = %q, want %q", ids, want)
	}
}

// A turn on a context already cancelled makes no call, though its batch is
// one call, as a larger batch makes none.
func TestACancelledTurnMakesNoCallOfABatchOfOne(t *testing.T) {
	t.Parallel()

	var ran atomic.Bool
	only := concurrent("only", func(context.Context) (string, error) {
		ran.Store(true)
		return "ran", nil
	})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := CallTools(ctx, agent.Input{Spec: spec(only)}, askedFor("only").ToolCalls); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if ran.Load() {
		t.Error("the call ran on a cancelled context")
	}
}

// An event that cannot be sent as a call starts panics in the caller only
// once the calls already running have ended. The fifth call waits for the
// first's slot, which the first frees only after closing the events, so the
// close comes before the send.
func TestAPanicSayingACallStartedWaitsForTheRunningCalls(t *testing.T) {
	t.Parallel()

	events := make(chan agent.Event, 8)
	started := make(chan struct{}, 3)
	closed := make(chan struct{})
	var ended atomic.Int32
	closer := concurrent("closer", func(context.Context) (string, error) {
		for range 3 {
			<-started
		}
		close(events)
		close(closed)
		return "closed", nil
	})
	running := func(context.Context) (string, error) {
		started <- struct{}{}
		<-closed
		time.Sleep(50 * time.Millisecond)
		ended.Add(1)
		return "ran", nil
	}
	s := spec(closer, concurrent("r1", running), concurrent("r2", running), concurrent("r3", running),
		concurrent("fifth", func(context.Context) (string, error) { return "fifth", nil }))

	defer func() {
		// The running calls' own result events panic too, on the closed
		// channel: the one raised is announce's, not a tool's.
		p := recover()
		if p == nil {
			t.Error("no panic; want the send on a closed channel")
		}
		if _, ofATool := p.(*agent.PanicError); ofATool {
			t.Errorf("raised %v, want announce's own panic, not a running call's", p)
		}
		if n := ended.Load(); n != 3 {
			t.Errorf("the panic reached the caller with %d of 3 running calls ended", n)
		}
	}()
	_, _ = CallTools(t.Context(), agent.Input{Spec: s, Events: events}, askedFor("closer", "r1", "r2", "r3", "fifth").ToolCalls)
}

// Of two tools in a batch that panic, the earlier call's panic is raised,
// whichever panicked first.
func TestTheEarliestCallsPanicIsRaised(t *testing.T) {
	t.Parallel()

	secondDone := make(chan struct{})
	first := concurrent("first", func(context.Context) (string, error) {
		<-secondDone
		panic("first")
	})
	second := concurrent("second", func(context.Context) (string, error) {
		defer close(secondDone)
		panic("second")
	})
	defer func() {
		p, ok := recover().(*agent.PanicError)
		if !ok || p.Value != "first" {
			t.Errorf("raised %v, want the first call's panic", p)
		}
	}()
	_, _ = CallTools(t.Context(), agent.Input{Spec: spec(first, second)}, askedFor("first", "second").ToolCalls)
}

// A tool that cancels the turn and then ends its goroutine or panics: the
// first is interrupted with no result, the second still panics.
func TestACancelledBatchStillHandlesGoexitAndPanic(t *testing.T) {
	t.Parallel()

	t.Run("goexit", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		quits := concurrent("quits", func(context.Context) (string, error) {
			cancel()
			runtime.Goexit()
			return "", nil
		})
		fine := concurrent("fine", func(context.Context) (string, error) { return "fine", nil })
		events := make(chan agent.Event, 16)
		got, err := CallTools(ctx, agent.Input{Spec: spec(quits, fine), Events: events}, askedFor("quits", "fine").ToolCalls)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		for _, r := range toolResults(got) {
			if strings.HasPrefix(r, "c1=") {
				t.Errorf("the interrupted call has a result: %q", r)
			}
		}
		close(events)
		for e := range events {
			if r, ok := e.(agent.ToolResultEvent); ok && r.ID == "c1" {
				t.Errorf("the interrupted call was said to end: %+v", r)
			}
		}
	})
	t.Run("panic", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		boom := concurrent("boom", func(context.Context) (string, error) {
			cancel()
			panic("boom")
		})
		fine := concurrent("fine", func(context.Context) (string, error) { return "fine", nil })
		defer func() {
			if p, ok := recover().(*agent.PanicError); !ok || p.Value != "boom" {
				t.Errorf("raised %v, want the tool's panic", p)
			}
		}()
		_, _ = CallTools(ctx, agent.Input{Spec: spec(boom, fine)}, askedFor("boom", "fine").ToolCalls)
	})
}

// ReWOO's steps on a context already cancelled, as a run cancelled between
// its plan and its steps runs them, make no call and say none started, though
// the first batch is one step. execute is called directly: no plan is asked.
func TestACancelledReWOOMakesNoStep(t *testing.T) {
	t.Parallel()

	var ran atomic.Bool
	only := agent.Tool{
		Name: "only", Schema: json.RawMessage(`{"type":"object"}`),
		Invoke: func(context.Context, json.RawMessage) (string, error) {
			ran.Store(true)
			return "ran", nil
		},
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	events := make(chan agent.Event, 8)
	_, _, err := rewoo{}.execute(ctx, agent.Input{Spec: rewooSpec(only), Events: events}, []step{{Tool: "only", Args: json.RawMessage(`{}`)}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if ran.Load() {
		t.Error("a step ran on a cancelled context")
	}
	close(events)
	for e := range events {
		if c, ok := e.(agent.ToolCallEvent); ok {
			t.Errorf("step %s was said to start on a cancelled context", c.ID)
		}
	}
}
