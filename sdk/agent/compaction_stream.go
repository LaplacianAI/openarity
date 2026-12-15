package agent

import "context"

// Stream asks for a streamed answer, and asks once more with a compacted view
// when the model refuses the request as too long, whether the refusal comes
// from opening the stream or from its first read.
func (c *compactingClient) Stream(ctx context.Context, req Request) (Stream, error) {
	sent := c.prepare(ctx, req) // the request the current stream was asked with

	again := func() (Stream, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		sent.Messages = c.compactForOverflow(ctx, req)
		return c.inner.Stream(ctx, sent)
	}

	s, err := c.inner.Stream(ctx, sent)
	if overflowed(err) {
		s, err = again()
		again = nil
	}
	if err != nil {
		return nil, err
	}
	o := &overflowStream{inner: s, again: again}
	// sent is read when the stream ends, after again may have replaced its
	// messages, so what is measured is what this stream was asked with. A
	// stream that breaks before its end reports nothing and changes nothing.
	return &countingStream{inner: o, count: func(u Usage) { c.meter.observe(u.InputTokens, sent) }}, nil
}

// overflowStream asks again, once, when a stream's first read says the request
// was too long. A client that opens a stream without a round trip reports the
// provider's refusal there, not from Stream, so the check in Stream never sees
// it. Once an event has been read the answer has begun and is never asked again.
type overflowStream struct {
	inner Stream
	// again asks once more. It is nil once an event was read, once it has
	// been used, and when Stream already asked again at open.
	again func() (Stream, error)
}

func (s *overflowStream) Next() bool {
	if s.inner.Next() {
		s.again = nil
		return true
	}
	if s.again == nil || !overflowed(s.inner.Err()) {
		return false
	}

	again := s.again
	s.again = nil
	next, err := again()
	if err != nil {
		next = ended{err}
	}
	_ = s.inner.Close()
	s.inner = next
	// again is nil now, so this reads the new stream and cannot ask a third time.
	return s.Next()
}

func (s *overflowStream) Event() StreamEvent { return s.inner.Event() }
func (s *overflowStream) Err() error         { return s.inner.Err() }
func (s *overflowStream) Close() error       { return s.inner.Close() }

// ended is a stream that could not be opened: it yields nothing and reports
// why. Closing it closes nothing, so the stream it replaced is closed once.
type ended struct{ err error }

func (e ended) Next() bool         { return false }
func (e ended) Event() StreamEvent { return StreamEvent{} }
func (e ended) Err() error         { return e.err }
func (e ended) Close() error       { return nil }

var (
	_ Stream = (*overflowStream)(nil)
	_ Stream = ended{}
)
