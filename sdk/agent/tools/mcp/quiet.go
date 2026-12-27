package mcp

import (
	"bufio"
	"bytes"
	"context"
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
	// no answer to: a reply, or that the session is over. The SDK closes a
	// connection only once every reply is taken, so one held up would hold up
	// whoever closes it.
	takingTime = 10 * time.Second
)

// Quiet is c for one MCP connection of a client that listens for nothing the
// server says unasked, bounding what the server can leave waiting in it. The
// MCP SDK queues every notification and starts a reply to every request with
// no limit on either.
//
// A notification is dropped as it is read. A request waits to be let in while
// maxUntaken are open; when none is taken for roomTime, or one is past
// maxAsked, the connection is failed, for good. Both are of event streams,
// which carry any number of messages; any other answer is one message and
// passes as it is. A reply is given up on after takingTime.
//
// Make one for each connection: the count is that server's. A client that
// gives the SDK a notification handler must not use it, as the handler would
// never be called.
func Quiet(c *http.Client) *http.Client {
	quiet, _ := quieted(c)
	return quiet
}

// quieted is Quiet, and the door that knows why it failed the connection.
func quieted(c *http.Client) (*http.Client, *door) {
	if c == nil {
		c = http.DefaultClient
	}
	d := &door{next: c.Transport, open: make(chan struct{}, maxUntaken)}
	d.replying, d.endReplies = context.WithCancel(context.Background())
	if d.next == nil {
		d.next = http.DefaultTransport
	}
	out := *c
	out.Transport = d
	return &out, d
}

// A door is the transport of one quiet connection.
type door struct {
	next http.RoundTripper
	// replying ends when no reply is worth waiting for: the session is over,
	// or the connection was failed.
	replying   context.Context
	endReplies context.CancelFunc
	// open holds one for each of the server's requests let in, until its
	// taking of the reply is over.
	open chan struct{}

	mu   sync.Mutex
	shut string // why the connection was failed, "" while it has not been
}

func (d *door) RoundTrip(req *http.Request) (*http.Response, error) {
	reply := isReply(req)
	if why := d.why(); why != "" && req.Method == http.MethodDelete {
		// Not told that the session is over, which it could hold up too.
		return nil, errors.New(cutOffAs(why))
	}
	if reply || req.Method == http.MethodDelete {
		return d.give(req, reply)
	}
	resp, err := d.next.RoundTrip(req)
	if err == nil && isEventStream(resp) {
		resp.Body = &quietBody{ReadCloser: resp.Body, r: bufio.NewReader(resp.Body), door: d}
	}
	return resp, err
}

// give sends what the client waits for no answer to, a reply or the end of
// the session, and gives up on it after takingTime. It is taken once its
// answer is closed, and not before: an error's is read to its end, which a
// server can put off for ever.
func (d *door) give(req *http.Request, reply bool) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(req.Context(), takingTime)
	over := cancel
	if reply {
		stop := context.AfterFunc(d.replying, cancel)
		over = sync.OnceFunc(func() { stop(); cancel(); d.taken() })
	}
	resp, err := d.next.RoundTrip(req.WithContext(ctx))
	if err != nil {
		over()
		return resp, err
	}
	resp.Body = &givenBody{ReadCloser: resp.Body, over: over}
	return resp, nil
}

// asked lets a request of size bytes in, once there is room. It is false when
// the connection is failed instead, or over.
func (d *door) asked(size int) bool {
	if size > maxAsked {
		d.fail(fmt.Sprintf("it sent a request of its own over %d KiB", maxAsked>>10))
		return false
	}
	select {
	case d.open <- struct{}{}:
		return true
	default:
	}
	full := time.NewTimer(roomTime)
	defer full.Stop()
	select {
	case d.open <- struct{}{}:
		return true
	case <-d.replying.Done():
	case <-full.C:
		d.fail(fmt.Sprintf("it left %d of its own requests with the replies not taken", maxUntaken))
	}
	return false
}

// taken makes room for one more. A request that came as a plain answer took
// none, so there may be none to give back.
func (d *door) taken() {
	select {
	case <-d.open:
	default:
	}
}

// fail records why the connection is failed, and gives up on the replies still
// going.
func (d *door) fail(why string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.shut = why
	d.endReplies()
}

// why is why the connection was failed, "" while it has not been.
func (d *door) why() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.shut
}

func cutOffAs(why string) string { return "the client cut the server off, as " + why }

// isReply is whether req sends the client's reply to a request of the
// server's, rather than a request or notification of its own.
func isReply(req *http.Request) bool {
	if req.Method != http.MethodPost || req.GetBody == nil {
		return false
	}
	body, err := req.GetBody()
	if err != nil {
		return false
	}
	defer func() { _ = body.Close() }()
	raw, err := io.ReadAll(body)
	if err != nil {
		return false
	}
	msg, err := jsonrpc.DecodeMessage(raw)
	_, ok := msg.(*jsonrpc.Response)
	return err == nil && ok
}

type givenBody struct {
	io.ReadCloser
	over func()
}

func (b *givenBody) Close() error {
	defer b.over()
	return b.ReadCloser.Close()
}

// A quietBody is an event stream without its notifications.
type quietBody struct {
	io.ReadCloser
	r    *bufio.Reader
	door *door

	out []byte // read and let in, not yet handed on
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
		b.out = b.next()
	}
	n := copy(p, b.out)
	b.out = b.out[n:]
	return n, nil
}

// next reads one event and is what is handed on of it: all of it, or for a
// notification the lines that are not its data, as the client asks for a
// stream cut off from the last id it saw. It reads an event as the SDK does
// (its scanEvents), so the two agree on what each message is.
func (b *quietBody) next() []byte {
	var (
		raw, data, rest []byte
		dataLines       int
		name            string
	)
	for {
		line, err := b.line(&raw)
		field, value, found := bytes.Cut(line, []byte{':'})
		switch {
		case len(line) == 0:
		case !found:
			// The SDK fails the connection on it, so it is not kept waiting.
			b.err = err
			return raw
		case string(field) == "data":
			value = bytes.TrimSpace(value)
			switch dataLines++; dataLines {
			case 1:
				data = value // in raw: most events have one line, some large
			case 2:
				data = append(append(bytes.Clone(data), '\n'), value...)
			default:
				data = append(append(data, '\n'), value...)
			}
		default:
			if string(field) == "event" {
				name = string(bytes.TrimSpace(value))
			}
			rest = append(append(rest, line...), '\n')
		}
		if err != nil {
			b.err = err
			if !errors.Is(err, io.EOF) {
				return raw // cut off: the SDK never sees this event
			}
			break
		}
		if len(line) == 0 {
			break
		}
	}
	if len(data) == 0 || (name != "" && name != "message") {
		return raw // no message, or one the SDK passes over
	}
	msg, err := jsonrpc.DecodeMessage(data)
	if err != nil {
		return raw // the SDK fails the connection on it
	}
	req, ok := msg.(*jsonrpc.Request)
	switch {
	case !ok:
		return raw
	case req.IsCall():
		if b.door.asked(len(data)) {
			return raw
		}
		// A line with no colon is not an event, which the SDK fails the
		// connection on at once. Any other error it takes for a stream cut
		// off, and asks for again.
		b.err = io.EOF
		return []byte(cutOffAs(b.door.why()) + "\n")
	case len(rest) == 0:
		return nil
	default:
		return append(rest, '\n')
	}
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

// isEventStream is whether the SDK reads an answer an event at a time: a
// success that says it is server-sent events. It reads all of an error at
// once, whatever that says it is.
func isEventStream(resp *http.Response) bool {
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return false
	}
	mt, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	return err == nil && mt == "text/event-stream"
}
