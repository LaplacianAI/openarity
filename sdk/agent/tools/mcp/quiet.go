package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

const (
	// maxUntaken is the most of a server's own requests, such as pings, that
	// may be open at once: let in, and its taking of the reply not over. Each
	// is answered at once, so a server that takes its replies has few.
	maxUntaken = 100
	// roomTime is how long the client reads no further for, once that many are
	// open, before it gives up on the server. One that asks faster than its
	// replies go out is slowed down; one that takes none is cut off.
	roomTime = 5 * time.Second
	// maxAsked is the largest of them. The client answers a ping and refuses
	// what it does not support, so none it can use comes near this.
	maxAsked = 64 << 10
	// takingTime is how long a server has to take what the client waits for
	// no answer to: see exchange. The SDK closes a connection only once every
	// reply is taken, so one held up would hold up whoever closes it.
	takingTime = 10 * time.Second
)

// Quiet is the HTTP client of one MCP connection that listens for nothing the
// server says unasked, bounding what the server can leave waiting in it. The
// MCP SDK queues every notification and starts a reply to every request with
// no limit on either.
//
// A notification is dropped as it is read. A request waits to be let in while
// maxUntaken are open; when none is taken for roomTime, or one is past
// maxAsked, the server is cut off: the connection is failed, and nothing more
// is sent on it. Both are of event streams, which carry any number of messages;
// any other answer is one message and passes as it is.
//
// Make one for each connection: what is open is that server's. It is not for
// a client that gives the SDK a notification handler, which would never be
// called, nor for one that subscribes to a resource, whose cached contents the
// SDK drops when it is told of a change. One that answers the server's requests
// with handlers of its own needs them quick: takingTime runs from when a request
// is let in, so a reply made late may be given up on as it is sent, and a handler
// that runs past it is no longer counted among the maxUntaken.
type Quiet struct {
	client http.Client
	next   http.RoundTripper
	// replying ends when no reply is worth sending: the session is over, or
	// the server was cut off.
	replying   context.Context
	endReplies context.CancelFunc
	room       chan struct{} // holds one for each request let in and still open

	mu    sync.Mutex
	open  map[*exchange]struct{}
	cause string // why the server was cut off, "" while it has not been
}

// An exchange is something the client sends and waits for no answer to, so
// the server alone would say how long it takes: a reply to a request of the
// server's, from when that is let in, or the end of the session. It is over
// when the server has taken it or takingTime is up, whichever is first.
type exchange struct {
	ctx  context.Context
	over context.CancelFunc

	// id is of the request it replies to, and begun is whether the reply has
	// been sent: ids may be used again as soon as it has.
	id    jsonrpc.ID
	begun bool
}

// exchangeKey is where a request keeps the exchange it is of, for the one it is
// redirected to.
type exchangeKey struct{}

// NewQuiet is c, which may be nil, for one connection.
func NewQuiet(c *http.Client) *Quiet {
	if c == nil {
		c = http.DefaultClient
	}
	q := &Quiet{client: *c, next: c.Transport, room: make(chan struct{}, maxUntaken), open: map[*exchange]struct{}{}}
	q.replying, q.endReplies = context.WithCancel(context.Background())
	if q.next == nil {
		q.next = http.DefaultTransport
	}
	q.client.Transport = transport{q}
	return q
}

// Client is what the connection is made with.
func (q *Quiet) Client() *http.Client { return &q.client }

// EndReplies gives up on the replies the server has not taken. Call it before
// closing the session, as the SDK waits for every one.
func (q *Quiet) EndReplies() { q.endReplies() }

// CutOff is why the server was cut off, "" while it has not been.
func (q *Quiet) CutOff() string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.cause
}

func (q *Quiet) cutOff(cause string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.cause == "" {
		q.cause = cause
	}
	q.endReplies()
}

// letIn opens an exchange for the server's request id, of size bytes, once
// there is room. It is false when the server is cut off instead, or the
// session is over.
func (q *Quiet) letIn(id jsonrpc.ID, size int) bool {
	if size > maxAsked {
		q.cutOff(fmt.Sprintf("it sent a request of its own over %d KiB", maxAsked>>10))
		return false
	}
	if q.replying.Err() != nil {
		return false
	}
	select {
	case q.room <- struct{}{}:
	default:
		full := time.NewTimer(roomTime)
		defer full.Stop()
		select {
		case q.room <- struct{}{}:
		case <-q.replying.Done():
			return false
		case <-full.C:
			q.cutOff(fmt.Sprintf("it left %d of its own requests with the replies not taken", maxUntaken))
			return false
		}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.begin(q.replying, func() { <-q.room }).id = id
	return true
}

// begin starts an exchange, and calls after once it is over. q.mu is held.
func (q *Quiet) begin(parent context.Context, after func()) *exchange {
	x := &exchange{}
	x.ctx, x.over = context.WithTimeout(parent, takingTime)
	context.AfterFunc(x.ctx, func() {
		q.mu.Lock()
		delete(q.open, x)
		q.mu.Unlock()
		after()
	})
	q.open[x] = struct{}{}
	return x
}

// transport is a Quiet as its client's, kept off what callers see of it.
type transport struct{ *Quiet }

func (t transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if cause := t.CutOff(); cause != "" {
		// Nor is it told that the session is over, which it could hold up too.
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, errors.New("the client cut the server off, as " + cause)
	}
	msg := sent(req)
	if x := t.exchangeOf(req, msg); x != nil {
		return t.give(req, x)
	}
	resp, err := t.next.RoundTrip(req)
	if err != nil || !isStream(req, resp) {
		return resp, err
	}
	body := &quietBody{ReadCloser: resp.Body, r: bufio.NewReader(resp.Body), quiet: t.Quiet}
	if call, ok := msg.(*jsonrpc.Request); ok {
		body.call = call.ID
	}
	resp.Body = body
	return resp, nil
}

// exchangeOf is the exchange req is of, nil when its answer is waited for.
func (q *Quiet) exchangeOf(req *http.Request, msg jsonrpc.Message) *exchange {
	if from := req.Response; from != nil && from.Request != nil {
		// Redirected, so of the same: its time is not begun again.
		if x, ok := from.Request.Context().Value(exchangeKey{}).(*exchange); ok {
			return x
		}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if req.Method == http.MethodDelete {
		return q.begin(context.Background(), func() {})
	}
	reply, ok := msg.(*jsonrpc.Response)
	if !ok {
		return nil
	}
	for x := range q.open {
		if x.id == reply.ID && !x.begun {
			x.begun = true
			return x
		}
	}
	// To a request that came as a plain answer, one for each of the client's
	// own calls at the most, which took no room.
	x := q.begin(q.replying, func() {})
	x.begun = true
	return x
}

// give sends req, which is of x. The server has taken it once its answer is
// closed, and not before: an error's is read to its end, which a server can
// put off for ever.
func (q *Quiet) give(req *http.Request, x *exchange) (*http.Response, error) {
	ctx, cancel := context.WithCancel(req.Context())
	stop := context.AfterFunc(x.ctx, cancel)
	end := func() { stop(); cancel() }
	resp, err := q.next.RoundTrip(req.WithContext(ctx))
	switch {
	case err != nil:
		end()
		x.over()
		return resp, err
	case isRedirect(resp):
		// Over when where it is sent takes it, or its time is up.
		resp.Request = req.WithContext(context.WithValue(req.Context(), exchangeKey{}, x))
		resp.Body = &givenBody{ReadCloser: resp.Body, closed: end}
	default:
		resp.Body = &givenBody{ReadCloser: resp.Body, closed: func() { end(); x.over() }}
	}
	return resp, nil
}

// sent is the message req posts, nil when it posts none.
func sent(req *http.Request) jsonrpc.Message {
	if req.Method != http.MethodPost || req.GetBody == nil {
		return nil
	}
	body, err := req.GetBody()
	if err != nil {
		return nil
	}
	defer func() { _ = body.Close() }()
	raw, err := io.ReadAll(body)
	if err != nil {
		return nil
	}
	msg, err := jsonrpc.DecodeMessage(raw)
	if err != nil {
		return nil
	}
	return msg
}

// isRedirect is whether net/http may ask elsewhere for what resp answers.
func isRedirect(resp *http.Response) bool {
	switch resp.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

// isStream is whether the SDK reads resp an event at a time: a success that
// says it is server-sent events, or that answers a GET, which asks for a
// stream cut off again and is read as one whatever it says it is. The SDK reads
// all of an error at once.
func isStream(req *http.Request, resp *http.Response) bool {
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return false
	}
	mt, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	return req.Method == http.MethodGet || (err == nil && mt == "text/event-stream")
}

type givenBody struct {
	io.ReadCloser
	closed func()
}

func (b *givenBody) Close() error {
	defer b.closed()
	return b.ReadCloser.Close()
}

// A quietBody is an event stream without its notifications.
type quietBody struct {
	io.ReadCloser
	r     *bufio.Reader
	quiet *Quiet

	// call is the call the stream answers, invalid for a GET's, and answered
	// is whether it has: the SDK throws away all that follows, so a request
	// there would never have its reply.
	call     jsonrpc.ID
	answered bool

	out []byte // let in, not yet handed on
	err error  // what ended the stream, once out is
}

func (b *quietBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for len(b.out) == 0 {
		if b.err != nil {
			return 0, b.err
		}
		var ev event
		ev, b.err = b.read()
		b.out = b.pass(ev)
	}
	n := copy(p, b.out)
	b.out = b.out[n:]
	return n, nil
}

// An event is one of a stream's, as sent.
type event struct {
	raw []byte
	// data is its message, nil when it has none the SDK would read, and rest
	// the lines that are not data.
	data, rest []byte
}

// read reads one event as the SDK does (its scanEvents), so the two agree on
// what each message is. The error is what ended the stream, with the event it
// ended in.
func (b *quietBody) read() (event, error) {
	var (
		ev    event
		lines int // of data
		name  string
	)
	for {
		line, err := b.line(&ev.raw)
		if len(line) > 0 {
			field, value, found := bytes.Cut(line, []byte{':'})
			value = bytes.TrimSpace(value)
			switch {
			case !found:
				// The SDK fails the connection on it, so it is not kept waiting.
				return event{raw: ev.raw}, err
			case string(field) != "data":
				if string(field) == "event" {
					name = string(value)
				}
				ev.rest = append(append(ev.rest, line...), '\n')
			default:
				switch lines++; lines {
				case 1:
					ev.data = value // in raw: most events have one line, some large
				case 2:
					ev.data = append(append(bytes.Clone(ev.data), '\n'), value...)
				default:
					ev.data = append(append(ev.data, '\n'), value...)
				}
			}
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return event{raw: ev.raw}, err // cut off: the SDK never sees it
		}
		if err != nil || len(line) == 0 {
			if name != "" && name != "message" {
				ev.data = nil
			}
			return ev, err
		}
	}
}

// pass is what is handed on of ev: all of it, or when its message is dropped
// the lines that are not data, as a stream cut off is asked for again from the
// last id the client saw.
func (b *quietBody) pass(ev event) []byte {
	if len(ev.data) == 0 {
		return ev.raw
	}
	// Only a message with a method is decoded whole, as an answer may be large.
	var head struct{ ID, Method json.RawMessage }
	if err := json.Unmarshal(ev.data, &head); err != nil {
		return ev.raw // the SDK fails the connection on it
	}
	if head.Method == nil {
		b.answered = b.answered || b.answers(head.ID)
		return ev.raw
	}
	msg, err := jsonrpc.DecodeMessage(ev.data)
	if err != nil {
		return ev.raw
	}
	req, ok := msg.(*jsonrpc.Request)
	if !ok {
		return ev.raw
	}
	if req.IsCall() && !b.answered {
		if b.quiet.letIn(req.ID, len(ev.data)) {
			return ev.raw
		}
		if cause := b.quiet.CutOff(); cause != "" {
			// A line with no colon is no event, which the SDK fails the
			// connection on at once. Any other error it takes for a stream
			// cut off, and asks for again.
			b.err = io.EOF
			return []byte("the client cut the server off, as " + cause + "\n")
		}
	}
	if len(ev.rest) == 0 {
		return nil
	}
	return append(ev.rest, '\n')
}

// answers is whether an answer to id ends the stream: its call's, or on a
// GET's any, as one is there only when the stream is a call's asked for again.
func (b *quietBody) answers(id json.RawMessage) bool {
	if !b.call.IsValid() {
		return true
	}
	var v any
	if json.Unmarshal(id, &v) != nil {
		return false
	}
	got, err := jsonrpc.MakeID(v)
	return err == nil && got == b.call
}

// line reads one line into raw, and is that line without its end.
func (b *quietBody) line(raw *[]byte) ([]byte, error) {
	at := len(*raw)
	for {
		part, err := b.r.ReadSlice('\n')
		*raw = append(*raw, part...)
		if !errors.Is(err, bufio.ErrBufferFull) {
			return bytes.TrimRight((*raw)[at:], "\r\n"), err
		}
	}
}
