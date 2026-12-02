package agent

import (
	"context"
	"errors"
	"testing"
)

// lateStream is a stream that opens without a round trip: it reports a
// refusal, or yields its events, at the first read.
type lateStream struct {
	events []StreamEvent
	err    error
	i      int
	closes int
}

func (s *lateStream) Next() bool {
	if s.i >= len(s.events) {
		return false
	}
	s.i++
	return true
}
func (s *lateStream) Event() StreamEvent { return s.events[s.i-1] }
func (s *lateStream) Err() error         { return s.err }
func (s *lateStream) Close() error       { s.closes++; return nil }

var refused = &ModelError{Status: 400, Code: "context_length_exceeded"}

// streamOpener answers each Stream call from a script, in order, and answers a
// summary request as an ordinary call.
type streamOpener struct {
	scripted
	opens   []*lateStream
	openErr []error
	asked   []Request
}

func (o *streamOpener) Stream(_ context.Context, req Request) (Stream, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.asked = append(o.asked, req)
	i := len(o.asked) - 1
	if i < len(o.openErr) && o.openErr[i] != nil {
		return nil, o.openErr[i]
	}
	return o.opens[i], nil
}

func streamRig(o *streamOpener) *compactRig {
	r := rig(Compaction{AfterMessages: 1000, KeepTokens: 10})
	r.model = &o.scripted
	r.client.inner = o
	return r
}

func answer(text string) []StreamEvent {
	return []StreamEvent{{Text: text}, {Final: &Response{Message: say(RoleAssistant, text), Finish: FinishStop}}}
}

func drain(s Stream) (n int, err error) {
	for s.Next() {
		n++
	}
	return n, s.Err()
}

func TestAStreamRefusedAtItsFirstReadCompactsAndIsAskedOnceMore(t *testing.T) {
	first := &lateStream{err: refused}
	o := &streamOpener{opens: []*lateStream{first, {events: answer("hi")}}}
	r := streamRig(o)
	s, err := r.client.Stream(t.Context(), Request{Messages: conversation(10, func(int) string { return "x" })})
	if err != nil {
		t.Fatalf("Stream() = %v", err)
	}
	if n, err := drain(s); err != nil || n != 2 {
		t.Fatalf("read %d events, err %v; want the retried answer, 2 events", n, err)
	}
	if len(o.asked) != 2 {
		t.Fatalf("the model was asked %d times, want 2", len(o.asked))
	}
	if e := r.compacted(); len(e) != 1 || e[0].Reason != "overflow" {
		t.Fatalf("events = %+v, want one overflow compaction", e)
	}
	if first.closes != 1 {
		t.Fatalf("the refused stream was closed %d times, want 1", first.closes)
	}
	if len(o.asked[1].Messages) >= len(o.asked[0].Messages) {
		t.Fatalf("the retry sent %d messages after %d; it must be the compacted view",
			len(o.asked[1].Messages), len(o.asked[0].Messages))
	}
}

func TestAStreamRefusedTwiceReturnsTheSecondRefusal(t *testing.T) {
	o := &streamOpener{opens: []*lateStream{{err: refused}, {err: refused}, {events: answer("never")}}}
	r := streamRig(o)
	s, _ := r.client.Stream(t.Context(), Request{Messages: conversation(10, func(int) string { return "x" })})
	if n, err := drain(s); n != 0 || !overflowed(err) {
		t.Fatalf("read %d events, err %v; a second refusal must come back, not loop", n, err)
	}
	if len(o.asked) != 2 {
		t.Fatalf("the model was asked %d times, want 2", len(o.asked))
	}
}

func TestARetryThatCannotBeOpenedReturnsItsError(t *testing.T) {
	boom := errors.New("dial failed")
	first := &lateStream{err: refused}
	o := &streamOpener{opens: []*lateStream{first, nil}, openErr: []error{nil, boom}}
	r := streamRig(o)
	s, _ := r.client.Stream(t.Context(), Request{Messages: conversation(10, func(int) string { return "x" })})
	if n, err := drain(s); n != 0 || !errors.Is(err, boom) {
		t.Fatalf("read %d events, err %v; want the retry's open error", n, err)
	}
	if err := s.Close(); err != nil || first.closes != 1 {
		t.Fatalf("Close() = %v, refused stream closed %d times; want nil and 1", err, first.closes)
	}
}

func TestAStreamIsNotAskedAgainOnceAnEventWasRead(t *testing.T) {
	o := &streamOpener{opens: []*lateStream{{events: []StreamEvent{{Text: "part"}}, err: refused}, {events: answer("again")}}}
	r := streamRig(o)
	s, _ := r.client.Stream(t.Context(), Request{Messages: conversation(10, func(int) string { return "x" })})
	if n, err := drain(s); n != 1 || !overflowed(err) {
		t.Fatalf("read %d events, err %v; an answer already begun must not be asked again", n, err)
	}
	if len(o.asked) != 1 || len(r.compacted()) != 0 {
		t.Fatalf("asked %d times, %d compactions; want 1 and 0", len(o.asked), len(r.compacted()))
	}
}

func TestAStreamRefusedAtOpenAndAgainAtFirstReadIsAskedNoMore(t *testing.T) {
	o := &streamOpener{
		opens:   []*lateStream{nil, {err: refused}, {events: answer("never")}},
		openErr: []error{refused},
	}
	r := streamRig(o)
	s, err := r.client.Stream(t.Context(), Request{Messages: conversation(10, func(int) string { return "x" })})
	if err != nil {
		t.Fatalf("Stream() = %v", err)
	}
	if n, err := drain(s); n != 0 || !overflowed(err) || len(o.asked) != 2 {
		t.Fatalf("read %d events, err %v, asked %d; want 0, a refusal, 2", n, err, len(o.asked))
	}
}

func TestACountedStreamAfterARetryRemembersTheRetriedView(t *testing.T) {
	final := &Response{Message: say(RoleAssistant, "hi"), Usage: Usage{InputTokens: 77}}
	o := &streamOpener{opens: []*lateStream{{err: refused}, {events: []StreamEvent{{Final: final}}}}}
	r := streamRig(o)
	s, _ := r.client.Stream(t.Context(), Request{Messages: conversation(10, func(int) string { return "x" })})
	if _, err := drain(s); err != nil {
		t.Fatalf("drain = %v", err)
	}
	if r.client.base != 77 || r.client.baseLen != len(o.asked[1].Messages) {
		t.Fatalf("base %d, baseLen %d; want 77 and %d (the retried view)",
			r.client.base, r.client.baseLen, len(o.asked[1].Messages))
	}
}
