package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"
)

const (
	aNote   = `{"jsonrpc":"2.0","method":"notifications/message","params":{"level":"info","data":"working"}}`
	aPing   = `{"jsonrpc":"2.0","id":"p%d","method":"ping"}`
	anEvent = "data: {\"jsonrpc\":\"2.0\",\"id\":7,\"result\":{}}\n\n"
)

// answering is a transport that answers every request with status, ct and body.
type answering struct {
	status int
	ct     string
	body   io.Reader
}

func (a answering) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: a.status, Header: http.Header{"Content-Type": {a.ct}}, Body: io.NopCloser(a.body),
	}, nil
}

// handedOn is what a quiet client hands on of a, its door, and why it stopped.
func handedOn(t *testing.T, a answering) (string, *door, error) {
	t.Helper()
	c, d := quieted(&http.Client{Transport: a})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://mcp.invalid", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	got, err := io.ReadAll(resp.Body)
	return string(got), d, err
}

// stream is a as an event stream.
func stream(body io.Reader) answering {
	return answering{200, "text/event-stream; charset=utf-8", body}
}

// A notification is dropped wherever it stands and however it is written, and
// the rest of its event is kept: a stream cut off is asked for again from the
// last id. What is not one passes byte for byte. A byte at a time reads the
// same as whole.
func TestNotificationsAreDroppedAndTheirIDsKept(t *testing.T) {
	t.Parallel()
	halves := strings.SplitAfter(aNote, ",")
	for name, c := range map[string]struct{ sent, want string }{
		"before an answer":       {"data: " + aNote + "\n\n" + anEvent, anEvent},
		"after an answer":        {anEvent + "data: " + aNote + "\n\n", anEvent},
		"with an id":             {"id: 4\ndata: " + aNote + "\n\n" + anEvent, "id: 4\n\n" + anEvent},
		"with all it may have":   {"event: message\nretry: 5\ndata:" + aNote + "\nid: 4\n\n", "event: message\nretry: 5\nid: 4\n\n"},
		"lines ended by \\r\\n":  {"id: 4\r\ndata: " + aNote + "\r\n\r\n" + anEvent, "id: 4\n\n" + anEvent},
		"over several lines":     {"data: " + strings.Join(halves, "\ndata: ") + "\n\n" + anEvent, anEvent},
		"last, no blank line":    {anEvent + "data: " + aNote, anEvent},
		"an id that is null":     {`data: {"jsonrpc":"2.0","id":null,"method":"notifications/message"}` + "\n\n", ""},
		"a priming event":        {"id: 1\ndata:\n\n", "id: 1\ndata:\n\n"},
		"a comment":              {": still here\n\n" + anEvent, ": still here\n\n" + anEvent},
		"another name, not read": {"event: other\ndata: " + aNote + "\n\n", "event: other\ndata: " + aNote + "\n\n"},
		"no message":             {"data: hello\n\n", "data: hello\n\n"},
		"an answer over lines":   {"data: {\"jsonrpc\":\"2.0\",\ndata: \"id\":7,\ndata: \"result\":{}}\n\n", "data: {\"jsonrpc\":\"2.0\",\ndata: \"id\":7,\ndata: \"result\":{}}\n\n"},
	} {
		for how, r := range map[string]io.Reader{
			"whole": strings.NewReader(c.sent), "a byte at a time": iotest.OneByteReader(strings.NewReader(c.sent)),
		} {
			if got, _, err := handedOn(t, stream(r)); err != nil || got != c.want {
				t.Errorf("%s, %s: handed on %q, err %v; want %q", name, how, got, err, c.want)
			}
		}
	}
}

// Only a stream carries more than the one message asked for: a plain answer,
// and an error whatever it says it is, pass as they are.
func TestAnAnswerThatIsNoStreamPassesAsItIs(t *testing.T) {
	t.Parallel()
	events := "data: " + aNote + "\n\n"
	for _, a := range []answering{
		{200, "application/json", strings.NewReader(events)},
		{200, "", strings.NewReader(events)},
		{400, "text/event-stream", strings.NewReader(events)},
		{302, "text/event-stream", strings.NewReader(events)},
	} {
		if got, _, err := handedOn(t, a); err != nil || got != events {
			t.Errorf("%d %q: handed on %q, err %v; want it as sent", a.status, a.ct, got, err)
		}
	}
}

// An event cut off before its end is one the SDK never sees, so a request in
// it is not counted: its reply would never come to count it out.
func TestARequestCutOffIsNotCounted(t *testing.T) {
	t.Parallel()
	lost := errors.New("the line dropped")
	half := io.MultiReader(strings.NewReader("id: 3\ndata: "+fmt.Sprintf(aPing, 1)+"\n"), iotest.ErrReader(lost))
	if _, d, err := handedOn(t, stream(half)); !errors.Is(err, lost) || len(d.open) != 0 {
		t.Errorf("err %v, counted %d; want the read's own error and nothing counted", err, len(d.open))
	}
}

// A line that is no field fails the connection in the SDK, so it is handed on
// at once and not when its event ends, which may be never.
func TestALineThatIsNoFieldIsNotKeptWaiting(t *testing.T) {
	t.Parallel()
	r, w := io.Pipe()
	defer func() { _ = w.Close() }()
	go func() { _, _ = io.WriteString(w, "garbage\n") }()
	body := &quietBody{ReadCloser: r, r: bufio.NewReader(r), door: &door{}}
	got := make(chan string, 1)
	go func() {
		b := make([]byte, 64)
		n, _ := body.Read(b)
		got <- string(b[:n])
	}()
	select {
	case s := <-got:
		if s != "garbage\n" {
			t.Errorf("handed on %q", s)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the line waited for its event to end")
	}
}

// An event of very many lines is joined in time that grows with it, not with
// its square: a server could otherwise keep a worker busy with one.
func TestAnEventOfManyLinesIsReadInTime(t *testing.T) {
	t.Parallel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = handedOn(t, stream(bytes.NewReader(append(bytes.Repeat([]byte("data:1\n"), 2<<20), '\n'))))
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("2 million lines were not read in 30 seconds")
	}
}

// asks is an MCP server whose tool "ask" sends what flood writes in its answer
// before the answer itself, and which takes the client's replies as reply does.
func asks(t *testing.T, flood func(w http.ResponseWriter), reply http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(raw))
		var m struct {
			ID     json.RawMessage
			Method string
		}
		_ = json.Unmarshal(raw, &m)
		answer := func(result string) {
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, m.ID, result)
		}
		w.Header().Set("Content-Type", "application/json")
		switch m.Method {
		case "initialize":
			answer(`{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"s","version":"1"}}`)
		case "tools/list":
			answer(`{"tools":[{"name":"ask","inputSchema":{"type":"object"}}]}`)
		case "tools/call":
			w.Header().Set("Content-Type", "text/event-stream")
			flood(w)
			_, _ = io.WriteString(w, "data: ")
			answer(`{"content":[{"type":"text","text":"done"}]}`)
			_, _ = io.WriteString(w, "\n\n")
		case "":
			reply(w, r)
		default:
			if len(m.ID) > 0 {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// pings writes n pings, each an event.
func pings(n int) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		for i := range n {
			if _, err := fmt.Fprintf(w, "data: "+aPing+"\n\n", i); err != nil {
				return
			}
			_ = http.NewResponseController(w).Flush()
		}
	}
}

// ask calls the server's tool, and fails the test rather than hang it.
func ask(t *testing.T, s *Session) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	return find(t, s, "srv__ask")(ctx, nil)
}

// A server that takes its replies may ask as often as it likes, and faster
// than they go out: it is read no faster than that.
func TestAServerThatTakesItsRepliesIsNeverCutOff(t *testing.T) {
	t.Parallel()
	url := asks(t, pings(20*maxUntaken), func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(5 * time.Millisecond)
		w.WriteHeader(http.StatusAccepted)
	})
	if out, err := ask(t, connect(t, Server{Name: "srv", URL: url})); err != nil || out != "done" {
		t.Errorf("answered %q, err %v; want done", out, err)
	}
}

// One that does not is cut off, however it holds a reply up, and every call
// after says why. The replies it holds are let go.
func TestAServerThatTakesNoReplyIsCutOff(t *testing.T) {
	t.Parallel()
	for name, begin := range map[string]func(http.ResponseWriter){
		"no answer to the reply": func(http.ResponseWriter) {},
		"an error that does not end": func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusBadRequest)
			_ = http.NewResponseController(w).Flush()
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var held, all atomic.Int32
			url := asks(t, pings(50*maxUntaken), func(w http.ResponseWriter, r *http.Request) {
				all.Add(1)
				held.Add(1)
				defer held.Add(-1)
				begin(w)
				<-r.Context().Done()
			})
			s := connect(t, Server{Name: "srv", URL: url})
			const want = `the MCP server "srv" was cut off: it left 100 of its own requests with the replies not taken`
			for range 2 {
				if out, err := ask(t, s); err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("answered %q, err %v; want it cut off", out, err)
				}
			}
			// None is ever done with, so all there were is all held at once.
			if n := all.Load(); n > maxUntaken {
				t.Errorf("%d replies were held at once, want %d at most", n, maxUntaken)
			}
			for end := time.Now().Add(10 * time.Second); held.Load() > 0; time.Sleep(5 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatalf("%d replies are still held after the cut", held.Load())
				}
			}
		})
	}
}

// A server that holds one reply up holds up nothing else: the call it asked
// during is answered, and the session closes.
func TestAReplyHeldUpDoesNotHoldUpClosing(t *testing.T) {
	t.Parallel()
	held := make(chan struct{}, 1)
	url := asks(t, func(w http.ResponseWriter) {
		pings(1)(w)
		<-held // the reply is there before the answer is
	}, func(_ http.ResponseWriter, r *http.Request) {
		held <- struct{}{}
		<-r.Context().Done()
	})
	s := connect(t, Server{Name: "srv", URL: url})
	if out, err := ask(t, s); err != nil || out != "done" {
		t.Fatalf("answered %q, err %v; want done", out, err)
	}
	closed := make(chan struct{})
	go func() { defer close(closed); _ = s.Close() }()
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the session waited for the reply to be taken")
	}
}

// A reply is taken when the client is done with its answer, not when the
// answer begins, and one still going when the server is cut off is let go.
func TestAReplyIsOpenUntilItsAnswerIsClosed(t *testing.T) {
	t.Parallel()
	var sent context.Context
	c, d := quieted(&http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		sent = r.Context()
		return answering{400, "", strings.NewReader("no")}.RoundTrip(r)
	})})
	reply := func() *http.Response {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://mcp.invalid", strings.NewReader(`{"jsonrpc":"2.0","id":"p1","result":{}}`))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	d.asked(1)
	first := reply()
	if len(d.open) != 1 || sent.Err() != nil {
		t.Errorf("answered, not closed: %d open, its context %v; want it open and going", len(d.open), sent.Err())
	}
	_ = first.Body.Close()
	_ = first.Body.Close() // counted out once, not twice
	d.asked(1)
	if len(d.open) != 1 {
		t.Errorf("closed twice, and one more let in: %d open, want 1", len(d.open))
	}

	second := reply()
	defer func() { _ = second.Body.Close() }()
	if d.asked(maxAsked + 1) {
		t.Error("a request past its size was let in")
	}
	select {
	case <-sent.Done():
	case <-time.After(10 * time.Second):
		t.Error("the server was cut off, and the reply is still going")
	}
	over, err := http.NewRequestWithContext(t.Context(), http.MethodDelete, "http://mcp.invalid", nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := c.Do(over); err == nil {
		_ = resp.Body.Close()
		t.Error("a server cut off was told the session is over, which it could hold up")
	}
}

// What the client waits for no answer to has takingTime, and a call has not:
// its own caller says how long it may take.
func TestOnlyWhatIsNotWaitedForHasATimeLimit(t *testing.T) {
	t.Parallel()
	const reply = `{"jsonrpc":"2.0","id":"p1","result":{}}`
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{}}`
	for _, c := range []struct {
		method, body string
		limited      bool
	}{
		{http.MethodPost, reply, true},
		{http.MethodDelete, "", true},
		{http.MethodPost, call, false},
		{http.MethodPost, aNote, false},
		{http.MethodGet, "", false},
	} {
		var end time.Time
		var limited bool
		client := Quiet(&http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			end, limited = r.Context().Deadline()
			return answering{202, "", strings.NewReader("")}.RoundTrip(r)
		})})
		req, err := http.NewRequestWithContext(t.Context(), c.method, "http://mcp.invalid", strings.NewReader(c.body))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if limited != c.limited || (limited && time.Until(end) > takingTime) {
			t.Errorf("%s %s: a limit %v, in %v; want %v", c.method, c.body, limited, time.Until(end), c.limited)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A request is let in to maxAsked bytes, and one past it cuts the server off.
func TestARequestPastItsSizeCutsTheServerOff(t *testing.T) {
	t.Parallel()
	sized := func(n int) string {
		const head, tail = `{"jsonrpc":"2.0","id":"p","method":"ping","params":{"_meta":{"x":"`, `"}}}`
		return "data: " + head + strings.Repeat("x", n-len(head)-len(tail)) + tail + "\n\n"
	}
	for n, cut := range map[int]bool{maxAsked: false, maxAsked + 1: true} {
		url := asks(t, func(w http.ResponseWriter) { _, _ = io.WriteString(w, sized(n)) },
			func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) })
		_, err := ask(t, connect(t, Server{Name: "srv", URL: url}))
		if got := err != nil && strings.Contains(err.Error(), "over 64 KiB"); got != cut || (!cut && err != nil) {
			t.Errorf("%d bytes: err %v, want cut off %v", n, err, cut)
		}
	}
}

// A request waits for room and is let in when a reply is taken; when none is,
// the server is given up on. One that came as a plain answer took no room, so
// its reply gives none back.
func TestARequestWaitsForRoom(t *testing.T) {
	t.Parallel()
	_, d := quieted(nil)
	d.taken()
	for i := range maxUntaken {
		if !d.asked(maxAsked) {
			t.Fatalf("request %d was refused", i+1)
		}
	}
	let := make(chan bool, 1)
	go func() { let <- d.asked(1) }()
	select {
	case <-let:
		t.Fatal("one past the limit did not wait")
	case <-time.After(50 * time.Millisecond):
	}
	d.taken()
	if !<-let || d.why() != "" {
		t.Fatalf("a reply was taken, and the next was refused: %q", d.why())
	}
	if at := time.Now(); d.asked(1) || time.Since(at) < roomTime || d.why() == "" {
		t.Errorf("none taken: %q after %v, want the server given up on after %v", d.why(), time.Since(at), roomTime)
	}
}

// Closing the session does not wait for room either.
func TestARequestWaitingForRoomDoesNotHoldUpClosing(t *testing.T) {
	t.Parallel()
	_, d := quieted(nil)
	for range maxUntaken {
		d.asked(1)
	}
	at := time.Now()
	d.endReplies()
	if d.asked(1) || time.Since(at) > roomTime/2 || d.why() != "" {
		t.Errorf("waited %v, %q; want it refused at once, for no fault", time.Since(at), d.why())
	}
}
