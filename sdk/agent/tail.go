package agent

import (
	"context"
	"slices"
)

// tailClient puts Spec.Tail last in each request's system prompt. It is above
// everything else in the chain, so compaction counts the tail in a request's
// size.
type tailClient struct {
	inner ModelClient
	tail  []Content
}

func (c *tailClient) Complete(ctx context.Context, req Request) (Response, error) {
	return c.inner.Complete(ctx, c.tailed(req))
}

func (c *tailClient) Stream(ctx context.Context, req Request) (Stream, error) {
	return c.inner.Stream(ctx, c.tailed(req))
}

// tailed appends to a copy: a pattern may send the same System again.
func (c *tailClient) tailed(req Request) Request {
	req.System = append(slices.Clone(req.System), c.tail...)
	return req
}
