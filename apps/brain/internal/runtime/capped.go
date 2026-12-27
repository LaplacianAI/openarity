package runtime

import (
	"bytes"
	"fmt"
	"io"
	"mime"
	"net/http"
	"sync"
)

const (
	// maxAnswerBytes is the most of one answer an MCP server may send: a
	// file kept at mcp.MaxKeptBytes, in base64, with room for its JSON and
	// text. Reading one costs nine to twelve times its size, measured, so the
	// cap is what bounds a call's memory. An event stream is capped per
	// event, not per answer: see capped.
	maxAnswerBytes = 40 << 20
	// largeAnswer is where an answer takes the worker's one slot for large
	// answers before it is read on.
	largeAnswer = 1 << 20
)

// capped is an MCP client's transport, bounded: an answer past
// maxAnswerBytes fails its read, and a POST's answer past largeAnswer waits
// for large, the worker's one slot, so a worker reads one large answer at a
// time. The cap bounds what is read to be decoded at once. An event stream is
// decoded one event at a time, so both are judged on each event and not on the
// stream, which lets a standing stream run for as long as the server keeps it,
// and keeps a call that says much in small pieces out of the slot. Any other
// answer is one piece and is judged whole, an error's too whatever type it
// says it is, as the client reads that to its end. What the client keeps of
// what it has decoded is not bounded here but by mcp.Quiet. The slot is given
// back when the event after a large one is asked for, or the answer is read to
// its end or closed, so it bounds the read and the decode; the decoded files
// live on while the keeper stores them, so a worker holds a little more than
// one answer's worth. A GET's answer is a server's standing stream, so it never
// takes the slot.
type capped struct {
	next  http.RoundTripper
	large chan struct{}
}

// cappedClient is c with its transport capped, sharing large.
func cappedClient(c *http.Client, large chan struct{}) *http.Client {
	out := *c
	next := c.Transport
	if next == nil {
		next = http.DefaultTransport
	}
	out.Transport = &capped{next: next, large: large}
	return &out
}

func (c *capped) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := c.next.RoundTrip(req)
	if err != nil {
		return resp, err
	}
	resp.Body = &cappedBody{
		body: resp.Body, req: req, large: c.large,
		// No slot (a Builder not made by NewBuilder) is no wait, not a
		// read that blocks for ever.
		post: req.Method == http.MethodPost && c.large != nil,
		sse:  isEventStream(resp),
	}
	return resp, nil
}

type cappedBody struct {
	body  io.ReadCloser
	req   *http.Request
	large chan struct{}
	post  bool

	// Only Read touches these. read is the bytes the cap and the slot are
	// judged on: the whole answer's, or for an event stream those since the
	// last blank line. inLine is whether the line a read ended in has anything
	// on it, so a blank line split across two reads is still found, and ended
	// is whether the last read ended an event.
	read   int
	sse    bool
	inLine bool
	ended  bool

	// mu guards held: the client may close a body while it is being read.
	mu     sync.Mutex
	held   bool
	closed bool
}

func (b *cappedBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if b.ended {
		// Asked for more, so the client is done with the event that ended.
		b.ended = false
		b.release()
	}
	if b.post && !b.holding() {
		if b.read < largeAnswer {
			// Read up to the line, so an answer that ends before it never
			// waits for the slot.
			p = p[:min(len(p), largeAnswer-b.read)]
		} else {
			return b.past(p)
		}
	}
	// One byte past the cap is enough to know it was passed.
	p = p[:min(len(p), maxAnswerBytes+1-b.read)]
	n, err := b.body.Read(p)
	if cerr := b.account(p[:n]); cerr != nil {
		return n, cerr
	}
	if err == io.EOF {
		// Read to its end: the next large answer need not wait for Close.
		// A read after it peeks its EOF in past and takes no slot.
		b.release()
	}
	return n, err
}

// account counts p, which was read, and fails once it is past the cap.
func (b *cappedBody) account(p []byte) error {
	if b.sse {
		b.countEvent(p)
	} else {
		b.read += len(p)
	}
	if b.read > maxAnswerBytes {
		return fmt.Errorf("the server's answer is over %d MiB", maxAnswerBytes>>20)
	}
	return nil
}

// countEvent counts p of an event stream. An event ends where the MCP client
// ends one (go-sdk's scanEvents), at a line with nothing on it but returns,
// and it ends a line at \n alone. Server-sent events may end one at \r too,
// but the client reads on past that, holding all of it, so a server that sent
// only those would never be stopped were they counted as an end.
func (b *cappedBody) countEvent(p []byte) {
	for len(p) > 0 {
		line, rest, ended := bytes.Cut(p, []byte{'\n'})
		b.read += len(p) - len(rest)
		b.inLine = b.inLine || len(bytes.TrimLeft(line, "\r")) > 0
		if ended {
			if !b.inLine {
				b.read = 0
				b.ended = true
			}
			b.inLine = false
		}
		p = rest
	}
}

// isEventStream is whether the MCP client reads an answer an event at a time:
// a success that says it is server-sent events. It reads all of an error at
// once (go-sdk's checkResponse), whatever that says it is.
func isEventStream(resp *http.Response) bool {
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return false
	}
	mt, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	return err == nil && mt == "text/event-stream"
}

// past reads the first byte beyond largeAnswer, taking the slot only when
// there is one: an answer that ends at the line never waits for it.
func (b *cappedBody) past(p []byte) (int, error) {
	n, err := b.body.Read(p[:1])
	if n == 0 {
		return 0, err
	}
	if err := b.take(); err != nil {
		return 0, err
	}
	if cerr := b.account(p[:n]); cerr != nil {
		return n, cerr
	}
	if err == io.EOF {
		b.release()
	}
	return n, err
}

// release gives the slot back, once.
func (b *cappedBody) release() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.releaseLocked()
}

// releaseLocked is release with b.mu held.
func (b *cappedBody) releaseLocked() {
	if b.held {
		<-b.large
		b.held = false
	}
}

func (b *cappedBody) holding() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.held
}

// take waits for the worker's slot, or for the request to end.
func (b *cappedBody) take() error {
	select {
	case b.large <- struct{}{}:
	case <-b.req.Context().Done():
		return b.req.Context().Err()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		// Closed while it waited: nothing more is read, so give it back.
		<-b.large
		return io.ErrClosedPipe
	}
	b.held = true
	return nil
}

// Close gives the slot back once, however often it is called.
func (b *cappedBody) Close() error {
	err := b.body.Close()
	// One critical section: a take between a release and closed would hold
	// the slot with nothing left to give it back.
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	b.releaseLocked()
	return err
}
