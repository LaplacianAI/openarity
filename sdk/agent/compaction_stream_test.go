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

// tooLong is a refusal of a request as longer than the model takes. Each call
// is a distinct value, so a test can tell which refusal came back.
func tooLong() *ModelError { return &ModelError{Status: 400, Code: "context_length_exceeded"} }

// opening is one Stream call's answer: a stream, or an error from opening.
type opening struct {
	stream *lateStream
	err    error
}

// streamOpener answers each Stream call from a script, in order, and answers a
// summary request as an ordinary call.
type streamOpener struct {
	scripted
	opens []opening
	asked []Request
}

func (o *streamOpener) Stream(_ context.Context, req Request) (Stream, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.asked = append(o.asked, req)
	next := o.opens[len(o.asked)-1]
	if next.err != nil {
		return nil, next.err
	}
	return next.stream, nil
}

func streamRig(opens ...opening) (*compactRig, *streamOpener) {
	o := &streamOpener{opens: opens}
	r := rig(Compaction{AfterMessages: 1000, KeepTokens: 10})
	r.model = &o.scripted
	r.client.inner = o
	return r, o
}

// longTalk is a conversation long enough to compact.
func longTalk() Request {
	return Request{Messages: conversation(10, func(int) string { return "x" })}
}

func open(t *testing.T, r *compactRig, ctx context.Context) Stream {
	t.Helper()
	s, err := r.client.Stream(ctx, longTalk())
	if err != nil {
		t.Fatalf("Stream() = %v", err)
	}
	return s
}

func answer(text string) []StreamEvent {
	return []StreamEvent{{Text: text}, {Final: &Response{Message: say(RoleAssistant, text), Finish: FinishStop}}}
}

func drain(s Stream) (texts []string, err error) {
	for s.Next() {
		texts = append(texts, s.Event().Text)
	}
	return texts, s.Err()
}

func TestAStreamRefusedAtItsFirstReadCompactsAndIsAskedOnceMore(t *testing.T) {
	first, second := &lateStream{err: tooLong()}, &lateStream{events: answer("hi")}
	r, o := streamRig(opening{stream: first}, opening{stream: second})

	s := open(t, r, t.Context())
	if texts, err := drain(s); err != nil || len(texts) != 2 || texts[0] != "hi" {
		t.Fatalf("read %q, err %v; want the retried answer", texts, err)
	}
	if len(o.asked) != 2 {
		t.Fatalf("the model was asked %d times, want 2", len(o.asked))
	}
	if e := r.compacted(); len(e) != 1 || e[0].Reason != "overflow" {
		t.Fatalf("events = %+v, want one overflow compaction", e)
	}
	if len(o.asked[1].Messages) >= len(o.asked[0].Messages) {
		t.Fatalf("the retry sent %d messages after %d; it must be the compacted view",
			len(o.asked[1].Messages), len(o.asked[0].Messages))
	}
	if err := s.Close(); err != nil || first.closes != 1 || second.closes != 1 {
		t.Fatalf("Close() = %v; refused stream closed %d times, retried %d; want 1 each", err, first.closes, second.closes)
	}
}

func TestAStreamRefusedTwiceReturnsTheSecondRefusal(t *testing.T) {
	again := tooLong()
	r, o := streamRig(opening{stream: &lateStream{err: tooLong()}}, opening{stream: &lateStream{err: again}},
		opening{stream: &lateStream{events: answer("never")}})

	if texts, err := drain(open(t, r, t.Context())); len(texts) != 0 || !errors.Is(err, again) {
		t.Fatalf("read %q, err %v; the second refusal must come back, not loop", texts, err)
	}
	if len(o.asked) != 2 {
		t.Fatalf("the model was asked %d times, want 2", len(o.asked))
	}
}

func TestARetryThatCannotBeOpenedReturnsItsError(t *testing.T) {
	boom := errors.New("dial failed")
	first := &lateStream{err: tooLong()}
	r, _ := streamRig(opening{stream: first}, opening{err: boom})

	s := open(t, r, t.Context())
	if texts, err := drain(s); len(texts) != 0 || !errors.Is(err, boom) {
		t.Fatalf("read %q, err %v; want the retry's open error", texts, err)
	}
	for range 2 {
		if err := s.Close(); err != nil {
			t.Fatalf("Close() = %v", err)
		}
	}
	if first.closes != 1 {
		t.Fatalf("the refused stream was closed %d times, want 1", first.closes)
	}
}

func TestAStreamIsNotAskedAgainOnceAnEventWasRead(t *testing.T) {
	refused := tooLong()
	r, o := streamRig(opening{stream: &lateStream{events: []StreamEvent{{Text: "part"}}, err: refused}},
		opening{stream: &lateStream{events: answer("again")}})

	if texts, err := drain(open(t, r, t.Context())); len(texts) != 1 || !errors.Is(err, refused) {
		t.Fatalf("read %q, err %v; an answer already begun must not be asked again", texts, err)
	}
	if len(o.asked) != 1 || len(r.compacted()) != 0 {
		t.Fatalf("asked %d times, %d compactions; want 1 and 0", len(o.asked), len(r.compacted()))
	}
}

func TestAStreamRefusedAtOpenAndAgainAtFirstReadIsAskedNoMore(t *testing.T) {
	again := tooLong()
	r, o := streamRig(opening{err: tooLong()}, opening{stream: &lateStream{err: again}},
		opening{stream: &lateStream{events: answer("never")}})

	if texts, err := drain(open(t, r, t.Context())); len(texts) != 0 || !errors.Is(err, again) || len(o.asked) != 2 {
		t.Fatalf("read %q, err %v, asked %d; want nothing, the second refusal, 2", texts, err, len(o.asked))
	}
}

// Only a refusal as too long is asked again: an empty answer, another
// refusal, a server error or a broken connection come back as they are.
func TestAStreamIsAskedAgainOnlyForATooLongRefusal(t *testing.T) {
	cases := map[string]error{
		"no events, no error": nil,
		"another refusal":     &ModelError{Status: 400, Code: "invalid_request"},
		"a server error":      &ModelError{Status: 500},
		"a rate limit":        &ModelError{Status: 429, Code: "context_length_exceeded"},
		"a broken connection": errors.New("connection reset"),
	}
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			r, o := streamRig(opening{stream: &lateStream{err: want}}, opening{stream: &lateStream{events: answer("never")}})
			if texts, err := drain(open(t, r, t.Context())); len(texts) != 0 || !errors.Is(err, want) {
				t.Fatalf("read %q, err %v; want %v unchanged", texts, err, want)
			}
			if len(o.asked) != 1 || len(r.compacted()) != 0 {
				t.Fatalf("asked %d times, %d compactions; want 1 and 0", len(o.asked), len(r.compacted()))
			}
		})
	}
}

// A run cancelled between the refusal and the retry does not compact on a
// dead context: that would record a failed compaction and hold off the next.
func TestACancelledRunIsNotAskedAgain(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	r, o := streamRig(opening{stream: &lateStream{err: tooLong()}}, opening{stream: &lateStream{events: answer("never")}})

	s := open(t, r, ctx)
	cancel()
	if texts, err := drain(s); len(texts) != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("read %q, err %v; want the cancellation", texts, err)
	}
	if len(o.asked) != 1 || len(r.compacted()) != 0 {
		t.Fatalf("asked %d times, %d compactions; want 1 and 0", len(o.asked), len(r.compacted()))
	}
}

func TestACountedStreamAfterARetryRemembersTheRetriedView(t *testing.T) {
	final := &Response{Message: say(RoleAssistant, "hi"), Usage: Usage{InputTokens: 77}}
	r, o := streamRig(opening{stream: &lateStream{err: tooLong()}}, opening{stream: &lateStream{events: []StreamEvent{{Final: final}}}})

	if _, err := drain(open(t, r, t.Context())); err != nil {
		t.Fatalf("drain = %v", err)
	}
	if r.client.meter.base != 77 || r.client.meter.baseLen != len(o.asked[1].Messages) {
		t.Fatalf("base %d, baseLen %d; want 77 and %d (the retried view)",
			r.client.meter.base, r.client.meter.baseLen, len(o.asked[1].Messages))
	}
}
