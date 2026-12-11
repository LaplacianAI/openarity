package agent

import (
	"context"
	"errors"
	"testing"
)

// answering answers every request with resp, whole or as a one-event stream.
type answering struct{ resp Response }

func (a answering) Complete(context.Context, Request) (Response, error) { return a.resp, nil }

func (a answering) Stream(context.Context, Request) (Stream, error) {
	return &oneEvent{event: StreamEvent{Text: a.resp.Message.Text(), Final: &a.resp}}, nil
}

type oneEvent struct {
	event StreamEvent
	done  bool
}

func (s *oneEvent) Next() bool {
	if s.done {
		return false
	}
	s.done = true
	return true
}
func (s *oneEvent) Event() StreamEvent { return s.event }
func (*oneEvent) Err() error           { return nil }
func (*oneEvent) Close() error         { return nil }

// failingAfter is a store whose saves fail once it has taken ok of them.
type failingAfter struct {
	keeping
	ok int
}

func (f *failingAfter) Save(ctx context.Context, s string, msgs []Message) error {
	if f.ok == 0 {
		return errors.New("disk full")
	}
	f.ok--
	return f.keeping.Save(ctx, s, msgs)
}

// sends is each way a request is sent, returning the response it gave.
var sends = map[string]func(context.Context, *savingClient, Request) (Response, error){
	"complete": func(ctx context.Context, c *savingClient, req Request) (Response, error) {
		return c.Complete(ctx, req)
	},
	"stream": func(ctx context.Context, c *savingClient, req Request) (Response, error) {
		s, err := c.Stream(ctx, req)
		if err != nil {
			return Response{}, err
		}
		var got Response
		for s.Next() {
			if f := s.Event().Final; f != nil {
				got = *f
			}
		}
		return got, s.Err()
	},
}

func noSplice(msgs []Message) []Message { return msgs }

// With SaveCalls, a turn that asks for tools is kept before they run: a run
// that stops while one works resumes knowing it made the call. Without it,
// the transcript stays one a resume can send as it is.
func TestATurnThatCallsToolsIsSavedBeforeTheyRunWhenAsked(t *testing.T) {
	for name, send := range sends {
		for _, calls := range []bool{true, false} {
			session, _ := Open("s1", &keeping{})
			c := &savingClient{inner: answering{Response{Message: called("c1", "delegate")}}, session: session, splice: noSplice, calls: calls}

			if _, err := send(t.Context(), c, Request{Messages: []Message{say(RoleUser, "task")}}); err != nil {
				t.Fatalf("%s: %v", name, err)
			}

			saved, _ := session.Messages(t.Context())
			kept := len(saved) == 2 && len(saved[1].ToolCalls) == 1 && saved[1].ToolCalls[0].ID == "c1"
			if kept != calls || (!calls && len(saved) != 1) {
				t.Errorf("%s, SaveCalls %v: saved %d messages", name, calls, len(saved))
			}
		}
	}
}

// A turn that is an answer is not saved by the client: the run saves it as
// it ends, and the next request would.
func TestATurnWithoutCallsIsLeftToTheNextSave(t *testing.T) {
	for name, send := range sends {
		session, _ := Open("s1", &keeping{})
		c := &savingClient{inner: answering{Response{Message: say(RoleAssistant, "done")}}, session: session, splice: noSplice, calls: true}

		if _, err := send(t.Context(), c, Request{Messages: []Message{say(RoleUser, "task")}}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if saved, _ := session.Messages(t.Context()); len(saved) != 1 {
			t.Errorf("%s: saved %d messages, want the request's one", name, len(saved))
		}
	}
}

// A turn that cannot be kept is not handed on: its calls would run with
// nothing to resume them from.
func TestATurnThatCannotBeSavedIsNotHandedOn(t *testing.T) {
	for name, send := range sends {
		session, _ := Open("s1", &failingAfter{ok: 1})
		c := &savingClient{inner: answering{Response{Message: called("c1", "delegate")}}, session: session, splice: noSplice, calls: true}

		got, err := send(t.Context(), c, Request{Messages: []Message{say(RoleUser, "task")}})

		if err == nil || len(got.Message.ToolCalls) != 0 {
			t.Errorf("%s: got %d calls and err %v; want the turn refused", name, len(got.Message.ToolCalls), err)
		}
	}
}
