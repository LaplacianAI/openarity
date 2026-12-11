package agent

import (
	"context"
	"fmt"
)

// savingClient saves the transcript before each request, with any summaries
// a compaction wrote spliced back in, and, with calls (Spec.SaveCalls), again
// once a response asks for tools: the turn is kept while its calls run, so a
// run that stops during one resumes knowing which calls it had made.
type savingClient struct {
	inner   ModelClient
	session Session
	splice  func([]Message) []Message
	calls   bool
}

func (c *savingClient) Complete(ctx context.Context, req Request) (Response, error) {
	if err := c.session.Save(ctx, c.splice(req.Messages)); err != nil {
		return Response{}, fmt.Errorf("saving the transcript: %w", err)
	}
	resp, err := c.inner.Complete(ctx, req)
	if err != nil {
		return Response{}, err
	}
	if err := c.calling(ctx, req, resp); err != nil {
		return Response{}, err
	}
	return resp, nil
}

func (c *savingClient) Stream(ctx context.Context, req Request) (Stream, error) {
	if err := c.session.Save(ctx, c.splice(req.Messages)); err != nil {
		return nil, fmt.Errorf("saving the transcript: %w", err)
	}
	s, err := c.inner.Stream(ctx, req)
	if err != nil {
		return nil, err
	}
	return &savingStream{Stream: s, save: func(resp Response) error { return c.calling(ctx, req, resp) }}, nil
}

// calling saves the turn a response that asks for tools makes: what was
// sent, then the response. One without tool calls is saved with the next
// request, or as the run ends.
func (c *savingClient) calling(ctx context.Context, req Request, resp Response) error {
	if !c.calls || len(resp.Message.ToolCalls) == 0 {
		return nil
	}
	turn := make([]Message, 0, len(req.Messages)+1)
	turn = append(append(turn, req.Messages...), resp.Message)
	if err := c.session.Save(ctx, c.splice(turn)); err != nil {
		return fmt.Errorf("saving the turn before its calls: %w", err)
	}
	return nil
}

// savingStream is a stream whose final response is saved, when it asks for
// tools, before it is handed on. A save that fails ends the stream with its
// error.
//
// A save that fails after the model answered drops the response, its usage
// with it: its calls are not run without a record to resume them from, and
// a store that cannot save fails the next request's save anyway.
type savingStream struct {
	Stream
	save func(Response) error
	err  error
}

func (s *savingStream) Next() bool {
	if s.err != nil || !s.Stream.Next() {
		return false
	}
	if final := s.Stream.Event().Final; final != nil {
		if s.err = s.save(*final); s.err != nil {
			return false
		}
	}
	return true
}

func (s *savingStream) Err() error {
	if s.err != nil {
		return s.err
	}
	return s.Stream.Err()
}

var (
	_ ModelClient = (*savingClient)(nil)
	_ Stream      = (*savingStream)(nil)
)
