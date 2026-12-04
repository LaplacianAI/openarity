package blueprints

import (
	"context"
	"errors"
	"io"
	"net"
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
		{"refused", dial(os.NewSyscallError("connect", syscall.ECONNREFUSED)), false},
		{"dial timed out", dial(timeout{}), false},
		{"interrupted while dialing", dial(context.Canceled), false},
		{"no such host", posted(&net.DNSError{Err: "no such host", Name: "brain.example", IsTimeout: true}), false},
		{"not the network's", errors.New("bad request"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := unanswered(tc.err, "support", "oa plan support -f team.yaml shows what is left to change")
			if may := strings.Contains(got.Error(), "may have been written"); may != tc.may {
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

// A wait is said in whole minutes, one of them singular.
func TestAWaitIsSaidInMinutes(t *testing.T) {
	t.Parallel()
	for d, want := range map[time.Duration]string{
		time.Minute:      "1 minute",
		90 * time.Second: "1 minute",
		5 * time.Minute:  "5 minutes",
		30 * time.Second: "0 minutes",
	} {
		if got := minutes(d); got != want {
			t.Errorf("minutes(%s) = %q, want %q", d, got, want)
		}
	}
}
