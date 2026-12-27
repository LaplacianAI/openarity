package runtime

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/LaplacianAI/openarity/apps/brain/internal/testhttp"
)

// eventsOf is n events, each a data line of size bytes and a blank line of sep.
func eventsOf(n, size int, sep string) []byte {
	one := append([]byte("data: "+strings.Repeat("x", size)), sep...)
	return bytes.Repeat(one, n)
}

// readAnswer serves body as ct, GETs it through a capped client and reads it to
// the end: how much was read, and why reading stopped.
func readAnswer(t *testing.T, ct string, body []byte) (int64, error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", ct)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	c := cappedClient(testhttp.IsolatedClient(t), make(chan struct{}, 1))
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	return io.Copy(io.Discard, resp.Body)
}

// A standing stream is capped per event: many events that together pass the
// cap are read to the end.
func TestAnEventStreamPastTheCapInTotalIsReadToItsEnd(t *testing.T) {
	t.Parallel()
	body := eventsOf(50, 1<<20, "\n\n") // about 50 MiB
	if len(body) <= maxAnswerBytes {
		t.Fatal("the stream is not past the cap")
	}
	if n, err := readAnswer(t, "text/event-stream; charset=utf-8", body); err != nil || n != int64(len(body)) {
		t.Errorf("read %d of %d, err %v; want all of it", n, len(body), err)
	}
}

// One event past the cap fails, as an answer past it does.
func TestAnEventPastTheCapFails(t *testing.T) {
	t.Parallel()
	if _, err := readAnswer(t, "text/event-stream", eventsOf(1, maxAnswerBytes, "\n\n")); err == nil || !strings.Contains(err.Error(), "over 40 MiB") {
		t.Errorf("err %v, want the cap named", err)
	}
}

// Lines with no blank line between them are one event, however many.
func TestLinesWithNoBlankLineAreOneEvent(t *testing.T) {
	t.Parallel()
	body := bytes.Repeat([]byte("data: "+strings.Repeat("x", 1<<20)+"\n"), 41)
	if _, err := readAnswer(t, "text/event-stream", body); err == nil || !strings.Contains(err.Error(), "over 40 MiB") {
		t.Errorf("err %v, want the cap named", err)
	}
}

// Anything that is not an event stream is capped whole, as it was.
func TestAJSONAnswerPastTheCapStillFailsOnAGet(t *testing.T) {
	t.Parallel()
	if _, err := readAnswer(t, "application/json", eventsOf(50, 1<<20, "\n\n")); err == nil || !strings.Contains(err.Error(), "over 40 MiB") {
		t.Errorf("err %v, want the cap named", err)
	}
}

// A blank line is found wherever a read ends in it, for each way the MCP
// client takes one.
func TestABlankLineSplitAcrossReadsStillEndsTheEvent(t *testing.T) {
	t.Parallel()
	for _, sep := range []string{"\n\n", "\r\n\r\n", "\r\n\n", "\n\r\n", "\n\r\r\n"} {
		for cut := 1; cut < len(sep); cut++ {
			b := &cappedBody{sse: true}
			ev := eventsOf(1, 10, sep)
			at := len(ev) - len(sep) + cut
			for i := range 3 {
				if err := errors.Join(b.account(ev[:at]), b.account(ev[at:])); err != nil || b.event != 0 {
					t.Fatalf("%q cut %d: event %d left %d bytes counted, err %v; want 0", sep, cut, i, b.event, err)
				}
			}
		}
	}
}

// Read a byte at a time, the count is the same.
func TestAnEventStreamReadAByteAtATimeIsCountedTheSame(t *testing.T) {
	t.Parallel()
	b := &cappedBody{sse: true}
	for _, c := range bytes.Repeat([]byte("data: x\r\n\r\n"), 1000) {
		if err := b.account([]byte{c}); err != nil {
			t.Fatal(err)
		}
	}
	if b.event != 0 || b.read != 1000*len("data: x\r\n\r\n") {
		t.Errorf("event %d, read %d", b.event, b.read)
	}
}

// What the MCP client reads on past ends no event, though server-sent events
// may end one so: the client holds all of it.
func TestWhatTheClientReadsPastEndsNoEvent(t *testing.T) {
	t.Parallel()
	for _, sep := range []string{"\r\r", "\r\r\r\r", "\n", "\n \n", "\r\n:\r\n"} {
		body := eventsOf(3, 10, sep)
		for _, size := range []int{len(body), 1} {
			b := &cappedBody{sse: true}
			for part := range slices.Chunk(body, size) {
				if err := b.account(part); err != nil {
					t.Fatal(err)
				}
			}
			if b.event != len(body) {
				t.Errorf("%q, %d bytes a read: %d of %d counted, want all of them", sep, size, b.event, len(body))
			}
		}
	}
}

// The cap holds with the MCP client itself reading: a server that never ends
// a line as the client does is cut off, rather than have it hold all it sends.
func TestAServerThatEndsNoLineIsCutOffAtTheCap(t *testing.T) {
	t.Parallel()
	const sends = 80 // of about 1 MiB: well past the cap and what a socket holds
	chunk := eventsOf(1<<10, 1<<10, "\r\r")
	var asked, whole atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		for range sends {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
		whole.Add(1)
	}))
	defer srv.Close()
	_, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: srv.URL, MaxRetries: -1,
		HTTPClient: cappedClient(testhttp.IsolatedClient(t), make(chan struct{}, 1)),
	}, nil)
	srv.Close() // waits for what is still being sent
	if err == nil || asked.Load() == 0 || whole.Load() != 0 {
		t.Errorf("%d of %d answers were read whole, err %.200v; want each cut off", whole.Load(), asked.Load(), err)
	}
}
