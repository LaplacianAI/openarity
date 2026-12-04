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

// A path is put back as the shell would read it: plain when it can be,
// quoted when it holds a space, a quote or something the shell expands.
func TestAPathIsSaidAsTheShellReadsIt(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]string{
		"team.yaml":           "team.yaml",
		"my team/team.yaml":   "'my team/team.yaml'",
		"it's.yaml":           `'it'\''s.yaml'`,
		"$HOME/team.yaml":     "'$HOME/team.yaml'",
		"/abs/path/team.yaml": "/abs/path/team.yaml",
	} {
		if got := shellWord(path); got != want {
			t.Errorf("shellWord(%q) = %s, want %s", path, got, want)
		}
	}
}
