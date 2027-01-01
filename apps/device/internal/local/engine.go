package local

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Engine is a server on this computer that runs a model. It is the app's alone:
// started by it, and again when it stops. It listens on a socket in a folder that
// nobody but this person may open, and on no port: whoever took that first would be
// taken for it, and its answer may let a press through.
type Engine struct {
	command []string
	health  string
	folder  string // of the socket, for as long as the app runs: its path is never anyone else's
	over    chan struct{}
	never   chan struct{} // closed once it failed to start some times in a row, and never did

	mu     sync.Mutex
	socket string        // where it is, while it answers
	by     *http.Client  // who goes there
	up     chan struct{} // closed while it answers
	why    error         // what went wrong the last time, until it answers again
}

// Socket stands for the path of the engine's socket in its command. It ends in
// ".sock", by which llama.cpp and whisper.cpp tell it from a host.
const Socket = "{socket}"

const (
	readyIn = 5 * time.Minute // the very first start of one took 40 s: its system prepares it for the graphics chip
	endsIn  = 3 * time.Second // after that it is killed
	steady  = time.Minute     // one that answered for as long did not fail to start

	toldMost = 3 // times in a row that it is written down why it stopped
)

// Start keeps an engine running until ctx ends. guard is how this program is
// started as the guard of another (Guard), command the engine's own, with Socket in
// it, and health the path that answers 200 once it can be used.
func Start(ctx context.Context, guard, command []string, health string) *Engine {
	e := &Engine{command: append(append([]string{}, guard...), command...), health: health, over: make(chan struct{}), never: make(chan struct{}), up: make(chan struct{})}
	go func() {
		defer close(e.over)
		defer func() { _ = os.RemoveAll(e.folder) }()
		ever := false
		for fails := 0; ; {
			answered, err := e.run(ctx)
			if e.down(err); ctx.Err() != nil {
				return
			}
			if fails++; answered > steady {
				fails = 1
			}
			if ever = ever || answered > 0; !ever && fails == toldMost {
				close(e.never)
			}
			if fails <= toldMost {
				fmt.Fprintln(os.Stderr, filepath.Base(e.command[0])+":", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(min(time.Second<<min(fails-1, 5), 30*time.Second)):
			}
		}
	}()
	return e
}

// Client is who goes to the engine, at any host. One that is on its way up is waited
// for.
func (e *Engine) Client(ctx context.Context) (*http.Client, error) {
	for {
		by, up, _ := e.now()
		if by != nil {
			return by, nil
		}
		select {
		case <-up:
		case <-e.over:
			return nil, errors.New("its engine was ended")
		case <-ctx.Done():
			if _, _, why := e.now(); why != nil {
				return nil, fmt.Errorf("its engine does not run: %w", why)
			}
			return nil, ctx.Err()
		}
	}
}

func (e *Engine) now() (by *http.Client, up <-chan struct{}, why error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.by, e.up, e.why
}

// Never is closed once it is known not to start. It is tried again all the same.
func (e *Engine) Never() <-chan struct{} { return e.never }

// Over is closed once the engine is gone, after its context ended.
func (e *Engine) Over() <-chan struct{} { return e.over }

func (e *Engine) down(why error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.why = why; e.by != nil {
		e.by.CloseIdleConnections()
		e.socket, e.by, e.up = "", nil, make(chan struct{})
	}
}

// socketMost is how long the path of a socket may be on a Mac, in bytes. Elsewhere it
// may be a little longer.
const socketMost = 103

// private is a new folder that only this person may open, with room for a socket.
func private() (string, error) {
	base := os.TempDir()
	if len(base)+len("/oa4294967295/e.sock") > socketMost {
		base = "/tmp"
	}
	return os.MkdirTemp(base, "oa")
}

// run starts it once, and is over when it is. answered is for how long it did.
func (e *Engine) run(ctx context.Context) (answered time.Duration, err error) {
	ctx, end := context.WithCancel(ctx)
	defer end()
	if _, err := os.Stat(e.folder); err != nil { // the first time, or a system that tidies up took it
		if e.folder, err = private(); err != nil {
			return 0, err
		}
	}
	socket := filepath.Join(e.folder, "e.sock")
	_ = os.Remove(socket) // that of one that crashed
	command := make([]string, len(e.command))
	for i, c := range e.command {
		command[i] = strings.ReplaceAll(c, Socket, socket)
	}
	cmd, said := exec.CommandContext(ctx, command[0], command[1:]...), &lastWords{} //nolint:gosec // the app's own engine
	in, err := cmd.StdinPipe()
	if err != nil {
		return 0, err
	}
	cmd.Stdout, cmd.Stderr = said, said
	cmd.Cancel, cmd.WaitDelay = in.Close, endsIn
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		err = cmp.Or(cmd.Wait(), errEnded)
	}()
	by := through(socket)
	for began := time.Now(); !answers(ctx, by, e.health); {
		select {
		case <-gone:
			return 0, fmt.Errorf("it did not start (%w): %s", err, said)
		case <-time.After(50 * time.Millisecond):
		}
		if time.Since(began) > readyIn {
			end()
			<-gone
			return 0, fmt.Errorf("it was not ready after %s: %s", readyIn, said)
		}
	}
	e.mu.Lock()
	e.socket, e.by, e.why = socket, by, nil
	close(e.up)
	e.mu.Unlock()
	began := time.Now()
	<-gone
	return time.Since(began), fmt.Errorf("it stopped (%w): %s", err, said)
}

var errEnded = errors.New("it ended by itself")

// through goes to a socket, whatever host is asked for.
func through(socket string) *http.Client {
	return &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}}
}

func answers(ctx context.Context, by *http.Client, path string) bool {
	ctx, done := context.WithTimeout(ctx, time.Second)
	defer done()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://engine"+path, nil)
	if err != nil {
		return false
	}
	resp, err := by.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// Guard runs a command until it ends, until in does, or until this program is asked
// to end, and gives its exit code. An app that crashes ends nothing itself, and its
// engine would stay, with all its memory. So an engine has this program as its
// guard, whose in the app holds: that ends with the app, however it ends.
func Guard(command []string, in io.Reader) int {
	if len(command) == 0 {
		return 2
	}
	ctx, end := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer end()
	go func() {
		_, _ = io.Copy(io.Discard, in)
		end()
	}()
	cmd := exec.CommandContext(ctx, command[0], command[1:]...) //nolint:gosec // the app's own engine
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return max(cmd.ProcessState.ExitCode(), 1)
	}
	return 0
}

// lastWords is the end of what an engine printed. It says why the engine stopped, in the
// app's log too. The rest is kept nowhere: some of them write down what they are asked.
type lastWords struct {
	mu sync.Mutex
	b  []byte
}

const wordsMost = 1024

func (l *lastWords) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.b = append(l.b, p...); len(l.b) > 2*wordsMost {
		l.b = append([]byte(nil), l.b[len(l.b)-wordsMost:]...)
	}
	return len(p), nil
}

func (l *lastWords) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	lines := bytes.Split(bytes.TrimSpace(l.b), []byte("\n"))
	return strings.TrimSpace(string(bytes.Join(lines[max(0, len(lines)-2):], []byte(" "))))
}
