package blueprints

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

type timeout struct{}

func (timeout) Error() string   { return "i/o timeout" }
func (timeout) Timeout() bool   { return true }
func (timeout) Temporary() bool { return true }

// A request that may have reached the brain and whose answer never came may
// have been applied: a timeout, an interrupt, a dropped connection. One that
// never reached it, a dial or a name lookup that failed however it ended,
// was not, and is said as it is.
func TestAnApplyWhoseAnswerNeverCameMayHaveBeenWritten(t *testing.T) {
	t.Parallel()
	posted := func(err error) error { return &url.Error{Op: "Post", URL: "https://brain.example/apply", Err: err} }
	read := func(err error) error { return posted(&net.OpError{Op: "read", Net: "tcp", Err: err}) }
	dial := func(err error) error { return posted(&net.OpError{Op: "dial", Net: "tcp", Err: err}) }
	for _, tc := range []struct {
		name string
		err  error
		may  bool
	}{
		{"timed out", posted(timeout{}), true},
		{"interrupted", posted(context.Canceled), true},
		{"closed", posted(io.EOF), true},
		{"cut", posted(io.ErrUnexpectedEOF), true},
		{"reset", read(os.NewSyscallError("read", syscall.ECONNRESET)), true},
		{"broken pipe", posted(&net.OpError{Op: "write", Net: "tcp", Err: os.NewSyscallError("write", syscall.EPIPE)}), true},
		{"aborted", read(os.NewSyscallError("read", syscall.ECONNABORTED)), true},
		{"http2 stream reset", posted(errors.New("stream error: stream ID 1; INTERNAL_ERROR; received from peer")), true},
		{"http2 goaway", posted(errors.New(`http2: server sent GOAWAY and closed the connection; LastStreamID=1, ErrCode=NO_ERROR, debug=""`)), true},
		{"http2 connection lost", posted(errors.New("http2: client connection lost")), true},
		{"not an http2 stream error", posted(errors.New("stream error: closed")), false},
		{"http2 words in the url", &url.Error{Op: "Post", URL: "https://brain.example/stream error: stream ID 1", Err: errors.New("bad request")}, false},
		{"a url error with no cause", &url.Error{Op: "Post", URL: "https://brain.example/stream error: stream ID 1"}, false},
		{"refused", dial(os.NewSyscallError("connect", syscall.ECONNREFUSED)), false},
		{"dial timed out", dial(timeout{}), false},
		{"interrupted while dialing", dial(context.Canceled), false},
		{"no such host", posted(&net.DNSError{Err: "no such host", Name: "brain.example", IsTimeout: true}), false},
		{"not the network's", errors.New("bad request"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := unanswered(tc.err, "support", "oa plan support -f team.yaml shows what is left to change")
			if may := strings.Contains(got.Error(), maybeWritten); may != tc.may {
				t.Errorf("%q, want may-have-been-written %v", got, tc.may)
			}
			if !errors.Is(got, tc.err) {
				t.Error("the cause was lost")
			}
			if tc.may && !strings.Contains(got.Error(), "oa mcp-servers discover support <server>") {
				t.Errorf("%q does not say the servers' tools were lost too", got)
			}
		})
	}
}

// The wait is said in minutes, one of them singular.
func TestAWaitIsSaidInMinutes(t *testing.T) {
	t.Parallel()
	if got := count(1, "minute"); got != "1 minute" {
		t.Errorf("count(1) = %q", got)
	}
	if slowWait != "5 minutes" {
		t.Errorf("slowWait = %q, want 5 minutes", slowWait)
	}
}

// resetWait is how long the reset test waits for a reset that never comes.
const resetWait = 10 * time.Second

// A lost answer with nothing to say of how to find out still says how to
// discover the servers, with no empty clause before it.
func TestALostAnswerWithNoNextSaysOnlyTheDiscover(t *testing.T) {
	t.Parallel()
	got := lostAnswer(io.EOF, "support", "").Error()
	if !strings.Contains(got, "did not come; oa mcp-servers discover support <server>") || strings.Contains(got, "; ,") {
		t.Errorf("%q", got)
	}
}

// An HTTP/2 stream the server resets, before its answer starts or partway
// through it, may have been written: the error Go really gives, not a copy
// of its text, so a release that rewords it fails here.
func TestARealHTTP2ResetMayHaveBeenWritten(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		started bool
	}{{"before the answer", false}, {"during the answer", true}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.started {
					w.WriteHeader(http.StatusOK)
					if err := http.NewResponseController(w).Flush(); err != nil {
						t.Error(err)
					}
				}
				panic(http.ErrAbortHandler)
			}))
			srv.EnableHTTP2 = true
			srv.StartTLS()
			t.Cleanup(srv.Close)
			ctx, cancel := context.WithTimeout(t.Context(), resetWait)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, strings.NewReader("{}"))
			if err != nil {
				t.Fatal(err)
			}
			// The reset comes back from Do, or, once the answer has
			// started, from reading its body.
			resp, err := srv.Client().Do(req)
			if err == nil {
				defer func() { _ = resp.Body.Close() }()
				if resp.ProtoMajor != 2 {
					t.Fatalf("spoke %s, want HTTP/2", resp.Proto)
				}
				_, err = io.ReadAll(resp.Body)
			}
			if err == nil {
				t.Fatal("the reset was not seen")
			}
			if !http2Dropped(err) {
				t.Errorf("%v: not told as an HTTP/2 reset", err)
			}
			if !maybeSent(err) {
				t.Errorf("%v: not said as maybe sent", err)
			}
		})
	}
}
