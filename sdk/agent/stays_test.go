package agent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
)

// A run that stays goes on with another turn, which reads what came meanwhile. What
// it was told before is there once, and its answer is the last turn's.
func TestARunStaysForWhatIsStillToCome(t *testing.T) {
	t.Parallel()
	store := newNoteStore()
	store.notes[testSession] = []string{"first"}
	inner := &recordingClient{}
	runner, err := New(func(Endpoint) (ModelClient, error) { return inner, nil }, &echoPattern{steps: 2})
	if err != nil {
		t.Fatal(err)
	}
	var asked []int
	spec := Spec{Pattern: "echo", MaxSteps: 3, Session: sessionOn(t, store), Stays: func(_ context.Context, sofar Result) (bool, error) {
		if asked = append(asked, sofar.Steps); sofar.Output != "done" {
			t.Errorf("it is told of %q", sofar.Output)
		}
		store.notes[testSession] = []string{"second"}
		return len(asked) < 2, nil
	}}
	result, err := runner.Run(t.Context(), spec, nil, Endpoint{}, nil)
	if err != nil || result.Output != "done" || !slices.Equal(asked, []int{2, 4}) || result.Steps != 4 {
		t.Fatalf("%+v, %v; asked after %v steps", result, err, asked)
	}
	reqs := inner.requests()
	if len(reqs) != 2 {
		t.Fatalf("the model was asked %d times", len(reqs))
	}
	for i, want := range [][2]int{{1, 0}, {1, 1}} {
		if got := [2]int{countSteerMessages(reqs[i].Messages, "first"), countSteerMessages(reqs[i].Messages, "second")}; got != want {
			t.Errorf("request %d has the notes %v times, want %v", i, got, want)
		}
	}
	if countSteerMessages(result.Messages, "first") != 1 || countSteerMessages(result.Messages, "second") != 1 {
		t.Errorf("the transcript is %+v", result.Messages)
	}
}

// One that cannot tell fails the run, and one that failed is not asked.
func TestARunThatCannotStay(t *testing.T) {
	t.Parallel()
	down := errors.New("down")
	runner, err := New(clients(), &echoPattern{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runner.Run(t.Context(), Spec{Pattern: "echo", MaxSteps: 1, Stays: func(context.Context, Result) (bool, error) { return true, down }}, nil, Endpoint{}, nil); !errors.Is(err, down) {
		t.Errorf("Run() = %v", err)
	}
	failing, err := New(func(Endpoint) (ModelClient, error) { return failingClient{down}, nil }, &echoPattern{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := failing.Run(t.Context(), Spec{Pattern: "echo", MaxSteps: 1, Stays: func(context.Context, Result) (bool, error) {
		t.Error("a run that failed is asked whether it stays")
		return false, nil
	}}, nil, Endpoint{}, nil); !errors.Is(err, down) {
		t.Errorf("Run() = %v", err)
	}
}

type failingClient struct{ err error }

func (c failingClient) Complete(context.Context, Request) (Response, error) { return Response{}, c.err }
func (c failingClient) Stream(context.Context, Request) (Stream, error)     { return nil, c.err }

// What the model calls itself is run by whoever is around it: in code mode run_code,
// and a script's tool called directly. What the script calls is not.
func TestWhoIsAroundATool(t *testing.T) {
	t.Parallel()
	spec, err := withCode(Spec{
		Tools: []Tool{echoes("delegate"), echoes("list")},
		Code:  &CodeMode{Limits: testLimits(), Direct: []string{"delegate"}},
		Around: func(tl Tool) Tool {
			out := tl
			out.Invoke, out.Result = nil, func(ctx context.Context, args json.RawMessage) (ToolResult, error) {
				r, _, err := tl.Call(ctx, args)
				r.Output = "around " + r.Output
				return r, err
			}
			return out
		},
	}, "", funcRuntime(nil), func(Event) {}, func(ts []Tool) []Tool { return ts })
	if err != nil {
		t.Fatal(err)
	}
	before := spec.Tools[0]
	around := spec.around()
	if r, _, _ := around.Tools[0].Call(t.Context(), nil); r.Output != "around delegate" || around.Tools[1].Name != RunCodeToolName {
		t.Errorf("the model calls %q, and %s", r.Output, around.Tools[1].Name)
	}
	direct, ok := around.ScriptTool("list")
	if r, _, _ := direct.Call(t.Context(), nil); !ok || r.Output[:11] != "around list" {
		t.Errorf("a script's tool called directly gives %q", r.Output)
	}
	if r, _, _ := before.Call(t.Context(), nil); r.Output != "delegate" {
		t.Errorf("the spec it was given is changed: %q", r.Output)
	}
	if st, _ := spec.ScriptTool("list"); st.Name != "list" {
		t.Error("a script's tool is gone")
	}
	if none := (Spec{Tools: []Tool{echoes("a")}}).around(); len(none.Tools) != 1 {
		t.Error("with nobody around them there are other tools")
	}
}
