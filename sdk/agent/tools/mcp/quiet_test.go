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
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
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

// aCall is what the client posts for anEvent's answer.
const aCall = `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{}}`

// sends sends body by method through q, and fails the test when that fails.
func sends(t *testing.T, q *Quiet, method, body string) *http.Response {
	t.Helper()
	resp, err := trySend(t, q, method, body)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func trySend(t *testing.T, q *Quiet, method, body string) (*http.Response, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, "http://mcp.invalid", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	return q.Client().Do(req)
}

// handedOn is what a Quiet hands on of a, the answer to aCall, that Quiet, and
// why it stopped.
func handedOn(t *testing.T, a answering) (string, *Quiet, error) {
	t.Helper()
	q := NewQuiet(&http.Client{Transport: a})
	resp := sends(t, q, http.MethodPost, aCall)
	defer func() { _ = resp.Body.Close() }()
	got, err := io.ReadAll(resp.Body)
	return string(got), q, err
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

// Only a stream carries more than the one message asked for: a plain answer to
// a POST, and an error whatever it says it is, pass as they are.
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

// The SDK reads what answers a GET as a stream whatever it says it is, so it is
// one here too: a call's stream that was cut off is asked for again by one.
func TestWhatAnswersAGetIsAStream(t *testing.T) {
	t.Parallel()
	for _, ct := range []string{"text/event-stream", "text/plain", ""} {
		q := NewQuiet(&http.Client{Transport: answering{200, ct, strings.NewReader("data: " + aNote + "\n\n" + anEvent)}})
		resp := sends(t, q, http.MethodGet, "")
		if got, err := io.ReadAll(resp.Body); err != nil || string(got) != anEvent {
			t.Errorf("%q: handed on %q, err %v; want the answer alone", ct, got, err)
		}
		_ = resp.Body.Close()
	}
}

// The SDK throws away what follows the answer that ends a stream, so a request
// there is dropped: it would wait for a reply that is never made. The answer
// to another call ends nothing.
func TestARequestAfterTheAnswerIsDropped(t *testing.T) {
	t.Parallel()
	ping := "id: 9\ndata: " + fmt.Sprintf(aPing, 1) + "\n\n"
	other := strings.Replace(anEvent, `"id":7`, `"id":"7"`, 1)
	for name, c := range map[string]struct {
		method, body, sent, want string
		open                     int
	}{
		"a call's answer":          {http.MethodPost, aCall, anEvent + ping, anEvent + "id: 9\n\n", 0},
		"another call's":           {http.MethodPost, aCall, other + ping, other + ping, 1},
		"a stream asked for again": {http.MethodGet, "", other + ping, other + "id: 9\n\n", 0},
		"none yet":                 {http.MethodGet, "", ping, ping, 1},
	} {
		q := NewQuiet(&http.Client{Transport: stream(strings.NewReader(c.sent))})
		resp := sends(t, q, c.method, c.body)
		if got, err := io.ReadAll(resp.Body); err != nil || string(got) != c.want || len(q.room) != c.open {
			t.Errorf("%s: handed on %q, %d open, err %v; want %q and %d", name, got, len(q.room), err, c.want, c.open)
		}
		_ = resp.Body.Close()
	}
}

// An event cut off before its end is one the SDK never sees, so a request in
// it is not counted: its reply would never come to count it out.
func TestARequestCutOffIsNotCounted(t *testing.T) {
	t.Parallel()
	lost := errors.New("the line dropped")
	half := io.MultiReader(strings.NewReader("id: 3\ndata: "+fmt.Sprintf(aPing, 1)+"\n"), iotest.ErrReader(lost))
	if _, q, err := handedOn(t, stream(half)); !errors.Is(err, lost) || len(q.room) != 0 {
		t.Errorf("err %v, counted %d; want the read's own error and nothing counted", err, len(q.room))
	}
}

// A line that is no field fails the connection in the SDK, so it is handed on
// at once and not when its event ends, which may be never.
func TestALineThatIsNoFieldIsNotKeptWaiting(t *testing.T) {
	t.Parallel()
	r, w := io.Pipe()
	defer func() { _ = w.Close() }()
	go func() { _, _ = io.WriteString(w, "garbage\n") }()
	body := &quietBody{ReadCloser: r, r: bufio.NewReader(r), quiet: NewQuiet(nil)}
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
	return asksDuring(t, "tools/call", `"result":{"content":[{"type":"text","text":"done"}]}`, flood, reply)
}

// asksDuring is asks, with flood in the answer to method, which ends in last.
func asksDuring(t *testing.T, method, last string, flood func(w http.ResponseWriter), reply http.HandlerFunc) string {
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
		case method:
			w.Header().Set("Content-Type", "text/event-stream")
			flood(w)
			_, _ = fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,%s}\n\n", m.ID, last)
		case "initialize":
			answer(`{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"s","version":"1"}}`)
		case "tools/list":
			answer(`{"tools":[{"name":"ask","inputSchema":{"type":"object"}}]}`)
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
	// Each says whether it holds the reply up, or has sent it elsewhere first.
	for name, holds := range map[string]func(http.ResponseWriter, *http.Request) bool{
		"no answer to the reply": func(http.ResponseWriter, *http.Request) bool { return true },
		"an error that does not end": func(w http.ResponseWriter, _ *http.Request) bool {
			w.WriteHeader(http.StatusBadRequest)
			_ = http.NewResponseController(w).Flush()
			return true
		},
		"sent elsewhere and held up there": func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path == "/elsewhere" {
				return true
			}
			http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
			return false
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var held, all atomic.Int32
			url := asks(t, pings(50*maxUntaken), func(w http.ResponseWriter, r *http.Request) {
				if !holds(w, r) {
					return
				}
				all.Add(1)
				held.Add(1)
				defer held.Add(-1)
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
	case <-time.After(takingTime / 2):
		t.Fatal("the session waited for the reply to be taken")
	}
}

// Nor does it hold up Connect when the server then lists no tools.
func TestAReplyHeldUpDoesNotHoldUpAFailedConnect(t *testing.T) {
	t.Parallel()
	held := make(chan struct{}, 1)
	url := asksDuring(t, "tools/list", `"error":{"code":-32603,"message":"no tools today"}`, func(w http.ResponseWriter) {
		pings(1)(w)
		<-held // the reply is there before the error is
	}, func(_ http.ResponseWriter, r *http.Request) {
		held <- struct{}{}
		<-r.Context().Done()
	})
	failed := make(chan error, 1)
	go func() {
		_, err := Connect(t.Context(), Server{Name: "srv", URL: url})
		failed <- err
	}()
	select {
	case err := <-failed:
		if err == nil || !strings.Contains(err.Error(), "no tools today") {
			t.Errorf("err %v, want the server's own", err)
		}
	case <-time.After(takingTime / 2):
		t.Fatal("Connect waited for the reply to be taken")
	}
}

// A server cut off before it is connected to is said to be, and why.
func TestAServerCutOffAsItConnectsIsSaidToBe(t *testing.T) {
	t.Parallel()
	large := func(w http.ResponseWriter) {
		_, _ = fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":\"p\",\"method\":\"ping\",\"params\":{\"x\":%q}}\n\n", strings.Repeat("x", maxAsked))
	}
	for _, method := range []string{"initialize", "tools/list"} {
		url := asksDuring(t, method, `"result":{}`, large, func(http.ResponseWriter, *http.Request) {})
		s, err := Connect(t.Context(), Server{Name: "srv", URL: url})
		if err == nil {
			_ = s.Close()
		}
		if err == nil || !strings.Contains(err.Error(), `the MCP server "srv" was cut off: it sent a request of its own over 64 KiB`) {
			t.Errorf("during %s: err %v, want it cut off and why", method, err)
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

// The tests from here on run on synctest's clock: what they say of time is
// exact, and takes none.

const aReply = `{"jsonrpc":"2.0","id":"p1","result":{}}`

func pingID(t *testing.T, id string) jsonrpc.ID {
	t.Helper()
	got, err := jsonrpc.MakeID(id)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// holding is a transport that answers nothing until it is told to give up, and
// says of each request when that was.
type holding struct {
	begun time.Time
	ended chan time.Duration
}

func (h holding) RoundTrip(r *http.Request) (*http.Response, error) {
	<-r.Context().Done()
	h.ended <- time.Since(h.begun)
	return nil, r.Context().Err()
}

// What the client waits for no answer to is given up on after takingTime. A
// call, a notification and a stream are not: their callers say how long.
func TestOnlyWhatIsNotWaitedForHasATimeLimit(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		method, body string
		want         time.Duration
	}{
		{http.MethodPost, aReply, takingTime},
		{http.MethodDelete, "", takingTime},
		{http.MethodPost, aCall, time.Hour},
		{http.MethodPost, aNote, time.Hour},
		{http.MethodGet, "", time.Hour},
	} {
		synctest.Test(t, func(t *testing.T) {
			h := holding{begun: time.Now(), ended: make(chan time.Duration, 1)}
			q := NewQuiet(&http.Client{Transport: h})
			ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, c.method, "http://mcp.invalid", strings.NewReader(c.body))
			if err != nil {
				t.Fatal(err)
			}
			if resp, err := q.Client().Do(req); err == nil {
				_ = resp.Body.Close()
			}
			if got := <-h.ended; got != c.want {
				t.Errorf("%s %s: given up on after %v, want %v", c.method, c.body, got, c.want)
			}
		})
	}
}

// A reply is taken when the client is done with its answer, not when the
// answer begins, and one never made is given up on in time all the same.
func TestARequestIsOpenUntilItsReplyIsTaken(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		q := NewQuiet(&http.Client{Transport: answering{400, "", strings.NewReader("no")}})
		open := func(what string, want int) {
			t.Helper()
			synctest.Wait()
			q.mu.Lock()
			defer q.mu.Unlock()
			if len(q.room) != want || len(q.open) != want {
				t.Errorf("%s: %d hold room, %d are open; want %d", what, len(q.room), len(q.open), want)
			}
		}
		q.letIn(pingID(t, "p1"), 1)
		open("let in", 1)
		resp := sends(t, q, http.MethodPost, aReply)
		open("answered, not closed", 1)
		_ = resp.Body.Close()
		_ = resp.Body.Close()
		open("closed, twice", 0)

		// One the client answers without its being let in, as one that came as
		// a plain answer: it took no room, and gives none back.
		q.letIn(pingID(t, "p2"), 1)
		_ = sends(t, q, http.MethodPost, aReply).Body.Close()
		open("another's reply taken", 1)

		time.Sleep(takingTime)
		open("never replied to", 0)
	})
}

// A server may use an id again as soon as its reply is sent. The two are not
// taken for each other: the first being over ends nothing of the second.
func TestAnIDUsedAgainIsAnotherRequest(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var last context.Context
		q := NewQuiet(&http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			last = r.Context()
			return answering{202, "", strings.NewReader("")}.RoundTrip(r)
		})})
		q.letIn(pingID(t, "p1"), 1)
		first := sends(t, q, http.MethodPost, aReply)
		q.letIn(pingID(t, "p1"), 1)
		second := sends(t, q, http.MethodPost, aReply)
		_ = first.Body.Close()
		synctest.Wait()
		if last.Err() != nil || len(q.room) != 1 {
			t.Errorf("the first is taken: the second's context %v, %d open; want it going, alone", last.Err(), len(q.room))
		}
		_ = second.Body.Close()
	})
}

// A reply sent elsewhere is one reply still: it holds its room until it is
// taken there, and its time is not begun again. One sent nowhere gives its room
// back when its time is up.
func TestAReplySentElsewhereIsOneReply(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusSeeOther} {
		for location, held := range map[string]bool{"/there": true, "http://[bad": false} {
			synctest.Test(t, func(t *testing.T) {
				h := holding{begun: time.Now(), ended: make(chan time.Duration, 1)}
				q := NewQuiet(&http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
					if r.URL.Path == "/there" {
						return h.RoundTrip(r)
					}
					time.Sleep(takingTime / 2)
					resp, err := answering{status, "", strings.NewReader("")}.RoundTrip(r)
					resp.Header.Set("Location", location)
					return resp, err
				})})
				q.letIn(pingID(t, "p1"), 1)
				go func() {
					if resp, err := trySend(t, q, http.MethodPost, aReply); err == nil {
						_ = resp.Body.Close()
					}
				}()
				time.Sleep(takingTime - time.Nanosecond)
				synctest.Wait()
				if len(q.room) != 1 {
					t.Errorf("%d %s: %d hold room before its time is up, want 1", status, location, len(q.room))
				}
				time.Sleep(time.Nanosecond)
				synctest.Wait()
				if len(q.room) != 0 {
					t.Errorf("%d %s: its room was not given back", status, location)
				}
				if held {
					if got := <-h.ended; got != takingTime {
						t.Errorf("%d %s: given up on after %v, want %v in all", status, location, got, takingTime)
					}
				}
			})
		}
	}
}

// One sent elsewhere as its time is up is over there too, at once.
func TestAReplySentElsewhereTooLateIsOver(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusSeeOther} {
		synctest.Test(t, func(t *testing.T) {
			h := holding{begun: time.Now(), ended: make(chan time.Duration, 1)}
			q := NewQuiet(&http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/there" {
					return h.RoundTrip(r)
				}
				time.Sleep(takingTime + time.Second)
				resp, err := answering{status, "", strings.NewReader("")}.RoundTrip(r)
				resp.Header.Set("Location", "/there")
				return resp, err
			})})
			q.letIn(pingID(t, "p1"), 1)
			ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://mcp.invalid", strings.NewReader(aReply))
			if err != nil {
				t.Fatal(err)
			}
			if resp, err := q.Client().Do(req); err == nil {
				_ = resp.Body.Close()
			}
			if got := <-h.ended; got != takingTime+time.Second {
				t.Errorf("%d: given up on after %v, want at once", status, got)
			}
		})
	}
}

// A request waits for room, and is let in when a reply is taken.
func TestARequestWaitsForRoom(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		q := NewQuiet(&http.Client{Transport: answering{202, "", strings.NewReader("")}})
		for i := range maxUntaken {
			if !q.letIn(pingID(t, fmt.Sprintf("p%d", i)), maxAsked) {
				t.Fatalf("request %d was refused", i+1)
			}
		}
		at := time.Now()
		go func() {
			time.Sleep(roomTime - 1)
			_ = sends(t, q, http.MethodPost, aReply).Body.Close()
		}()
		if !q.letIn(pingID(t, "next"), 1) || time.Since(at) != roomTime-1 {
			t.Fatalf("a reply was taken: let in after %v, %q; want it let in then", time.Since(at), q.CutOff())
		}
	})
}

// When none is taken the server is cut off, before those that never had a
// reply are given up on.
func TestAServerIsCutOffWhenNoRoomComes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		q := NewQuiet(nil)
		for range maxUntaken {
			q.letIn(pingID(t, "p"), 1)
		}
		at := time.Now()
		if q.letIn(pingID(t, "p"), 1) || time.Since(at) != roomTime || !strings.Contains(q.CutOff(), "left 100 of its own requests") {
			t.Errorf("after %v: %q; want it cut off after %v", time.Since(at), q.CutOff(), roomTime)
		}
	})
}

// A server cut off is sent nothing more, not even that the session is over,
// the replies still going are given up on, and the first cause is kept.
func TestAServerCutOffIsSentNothingMore(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		trips := 0
		h := holding{begun: time.Now(), ended: make(chan time.Duration, 1)}
		q := NewQuiet(&http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			trips++
			return h.RoundTrip(r)
		})})
		q.letIn(pingID(t, "p1"), 1)
		go func() {
			if resp, err := trySend(t, q, http.MethodPost, aReply); err == nil {
				_ = resp.Body.Close()
			}
		}()
		synctest.Wait()
		if q.letIn(pingID(t, "p2"), maxAsked+1) || q.letIn(pingID(t, "p3"), 1) {
			t.Error("a request past its size was let in, or one after it")
		}
		q.cutOff("another cause")
		if got := <-h.ended; got != 0 {
			t.Errorf("the reply still going was given up on after %v, want at once", got)
		}
		for method, body := range map[string]string{http.MethodDelete: "", http.MethodGet: "", http.MethodPost: aCall} {
			if resp, err := trySend(t, q, method, body); err == nil || !strings.Contains(err.Error(), "over 64 KiB") {
				if err == nil {
					_ = resp.Body.Close()
				}
				t.Errorf("%s: err %v, want the first cause", method, err)
			}
		}
		if trips != 1 {
			t.Errorf("%d requests were sent, want the reply alone", trips)
		}
	})
}

// Closing the session does not wait for room, and is no fault of the server's.
func TestARequestWaitingForRoomDoesNotHoldUpClosing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		q := NewQuiet(nil)
		for range maxUntaken {
			q.letIn(pingID(t, "p"), 1)
		}
		at := time.Now()
		go func() {
			time.Sleep(time.Second)
			q.EndReplies()
		}()
		if q.letIn(pingID(t, "p"), 1) || time.Since(at) != time.Second || q.CutOff() != "" {
			t.Errorf("waited %v, %q; want it refused as the session closed", time.Since(at), q.CutOff())
		}
	})
}
