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
)

type timeout struct{}

func (timeout) Error() string   { return "Client.Timeout exceeded" }
func (timeout) Timeout() bool   { return true }
func (timeout) Temporary() bool { return true }

// A request that was sent and whose answer never came may have been
// applied: a timeout, an interrupt, a dropped connection. One that never
// reached the brain was not, and is said as it is.
func TestAnApplyWhoseAnswerNeverCameMayHaveBeenWritten(t *testing.T) {
	t.Parallel()
	posted := func(err error) error { return &url.Error{Op: "Post", URL: "https://brain.example/apply", Err: err} }
	for _, tc := range []struct {
		name string
		err  error
		may  bool
	}{
		{"timed out", posted(timeout{}), true},
		{"interrupted", posted(context.Canceled), true},
		{"closed", posted(io.EOF), true},
		{"cut", posted(io.ErrUnexpectedEOF), true},
		{"reset", posted(&net.OpError{Op: "read", Err: os.NewSyscallError("read", syscall.ECONNRESET)}), true},
		{"refused", posted(&net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}), false},
		{"not the network's", errors.New("bad request"), false},
	} {
		got := unanswered(tc.err, "oa plan x -f y shows what is left to change")
		if may := strings.Contains(got.Error(), "may have been written"); may != tc.may {
			t.Errorf("%s: %q, want may-have-been-written %v", tc.name, got, tc.may)
		}
		if !errors.Is(got, tc.err) {
			t.Errorf("%s: the cause was lost", tc.name)
		}
		if tc.may && strings.Count(got.Error(), "written:") != 0 {
			t.Errorf("%s: %q", tc.name, got)
		}
	}
}
