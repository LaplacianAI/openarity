package sandbox_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox"
)

// Waiting ends a sandbox with no room, one still preparing, and one that did
// not answer, however they are wrapped; nothing else.
func TestWaitableIsWhatWaitingCanEnd(t *testing.T) {
	t.Parallel()
	for err, want := range map[error]bool{
		sandbox.ErrFull:        true,
		sandbox.ErrPreparing:   true,
		sandbox.ErrUnavailable: true,
		fmt.Errorf("making the room: %w: memory", sandbox.ErrFull):        true,
		fmt.Errorf("%w: %w", sandbox.ErrNotReady, sandbox.ErrUnavailable): false,
		sandbox.ErrRefused:    false,
		sandbox.ErrNotReady:   false,
		sandbox.ErrNoProvider: false,
		sandbox.ErrReplaced:   false,
		sandbox.ErrNotFound:   false,
		sandbox.ErrNoRoom:     false,
		errors.New("boom"):    false,
	} {
		if got := sandbox.Waitable(err); got != want {
			t.Errorf("Waitable(%v) = %v, want %v", err, got, want)
		}
	}
	if sandbox.Waitable(nil) {
		t.Error("Waitable(nil)")
	}
}

// A request with no answer is the provider unavailable, unless the caller
// gave up on it.
func TestUnansweredIsUnavailableUnlessTheCallerGaveUp(t *testing.T) {
	t.Parallel()
	dial := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")}
	err := sandbox.Unanswered(t.Context(), dial)
	if !errors.Is(err, sandbox.ErrUnavailable) || !errors.Is(err, dial) {
		t.Fatalf("Unanswered = %v, want ErrUnavailable around the dial error", err)
	}
	lookupTimedOut := &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "i/o timeout", Name: "sandboxd.internal", IsTimeout: true}}
	for _, err := range []error{io.EOF, fmt.Errorf("read: %w", io.ErrUnexpectedEOF), lookupTimedOut} {
		if !errors.Is(sandbox.Unanswered(t.Context(), err), sandbox.ErrUnavailable) {
			t.Errorf("a connection closed before an answer (%v) is not unavailable", err)
		}
	}
	noHost := &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: "sandboxd.internal", IsNotFound: true}}
	for _, err := range []error{errors.New("x509: certificate signed by unknown authority"), errors.New(`unsupported protocol scheme ""`), noHost} {
		if errors.Is(sandbox.Unanswered(t.Context(), err), sandbox.ErrUnavailable) {
			t.Errorf("a setting to fix (%v) is waited for", err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := sandbox.Unanswered(ctx, context.Canceled); !errors.Is(err, context.Canceled) || errors.Is(err, sandbox.ErrUnavailable) {
		t.Fatalf("Unanswered on a cancelled context = %v, want it as it was", err)
	}
}

func TestDownIsAGatewaysStatus(t *testing.T) {
	t.Parallel()
	for status, want := range map[int]bool{
		http.StatusBadGateway: true, http.StatusServiceUnavailable: true, http.StatusGatewayTimeout: true,
		http.StatusInternalServerError: false, http.StatusTooManyRequests: false, http.StatusNotFound: false,
	} {
		if got := sandbox.Down(status); got != want {
			t.Errorf("Down(%d) = %v, want %v", status, got, want)
		}
	}
}

// The images, and what each adds: Lite nothing, so names from before the
// choice still match; Standard its suffix and its floor; Own its suffix, its
// rooms sized by the team.
func TestEachImageSaysWhatItAdds(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		image  sandbox.Image
		valid  bool
		floor  int
		suffix string
	}{
		{image: sandbox.Lite, valid: true, floor: 0, suffix: ""},
		{image: sandbox.Standard, valid: true, floor: 768, suffix: "-standard"},
		{image: sandbox.Own, valid: true, floor: 0, suffix: "-own"},
		{image: "gpu", valid: false, floor: 0, suffix: ""},
		{image: "", valid: false, floor: 0, suffix: ""},
	} {
		if got := tc.image.Valid(); got != tc.valid {
			t.Errorf("%q.Valid() = %v, want %v", tc.image, got, tc.valid)
		}
		if got := tc.image.MinMemoryMB(); got != tc.floor {
			t.Errorf("%q.MinMemoryMB() = %d, want %d", tc.image, got, tc.floor)
		}
		if got := tc.image.Suffix(); got != tc.suffix {
			t.Errorf("%q.Suffix() = %q, want %q", tc.image, got, tc.suffix)
		}
	}
}

// The sandbox module sets the header and is a module of its own, so the name
// is pinned on both sides: renamed on one, every own image's room would read
// as older than any brain accepts.
func TestTheRoomContractHeaderIsTheOneRoomsSet(t *testing.T) {
	t.Parallel()
	if sandbox.RoomContractHeader != "Openarity-Room-Contract" {
		t.Fatalf("RoomContractHeader = %q", sandbox.RoomContractHeader)
	}
}

// The brain must never need more than rooms built at its own commit say, or
// every own image would be refused however fresh. The sandbox module is not
// importable from here, so its version is read from its source.
func TestTheBrainNeedsNoMoreThanRoomsOfItsCommitSay(t *testing.T) {
	t.Parallel()
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "sandbox", "internal", "contract", "contract.go"))
	if err != nil {
		t.Fatalf("reading the sandbox's contract: %v", err)
	}
	m := regexp.MustCompile(`(?m)^\s*Version\s*=\s*(\d+)\s*$`).FindSubmatch(src)
	if m == nil {
		t.Fatal("the sandbox's contract.go has no Version = <n> line")
	}
	rooms, err := strconv.Atoi(string(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	if sandbox.RoomContract > rooms {
		t.Fatalf("the brain needs contract %d and rooms of its commit say %d", sandbox.RoomContract, rooms)
	}
}
