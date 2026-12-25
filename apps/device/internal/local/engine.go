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
	"strings"
	"sync"
	"time"
)

// Engine is a server on this computer that runs a model. It is the app's alone:
// started by it, on a port nobody knew before, and started again when it stops.
// Whatever else answers on this computer is never taken for it, as its answer may
// let a press through.
type Engine struct {
	command []string
	health  string
	over    chan struct{}

	mu      sync.Mutex
	address string        // while it answers
	up      chan struct{} // closed while it does
	why     error         // what went wrong the last time, until it answers again
}

// Port stands for the engine's port in its command.
const Port = "{port}"

const (
	readyIn = 90 * time.Second // the very first start of one takes half a minute
	endsIn  = 3 * time.Second  // after that it is killed
	steady  = time.Minute      // one that ran for as long did not fail to start
)

// Start keeps an engine running until ctx ends. guard is how this program is
// started as the guard of another (Guard), command the engine's own, and health the
// path that answers 200 once it can be used.
func Start(ctx context.Context, guard, command []string, health string) *Engine {
	e := &Engine{command: append(append([]string{}, guard...), command...), health: health, over: make(chan struct{}), up: make(chan struct{})}
	go func() {
		defer close(e.over)
		for fails := 0; ; {
			began := time.Now()
			err := e.run(ctx)
			if ctx.Err() != nil {
				e.down(ctx.Err())
				return
			}
			e.down(err)
			if fails++; time.Since(began) > steady {
				fails = 1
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

// Address is where it is asked. One that is on its way up is waited for.
func (e *Engine) Address(ctx context.Context) (string, error) {
	for {
		address, up, _ := e.now()
		if address != "" {
			return address, nil
		}
		select {
		case <-up:
		case <-e.over:
			return "", errors.New("the small model was ended")
		case <-ctx.Done():
			if _, _, why := e.now(); why != nil {
				return "", fmt.Errorf("the small model does not run: %w", why)
			}
			return "", ctx.Err()
		}
	}
}

func (e *Engine) now() (address string, up <-chan struct{}, why error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.address, e.up, e.why
}

// Over is closed once the engine is gone, after its context ended.
func (e *Engine) Over() <-chan struct{} { return e.over }

func (e *Engine) down(why error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.why = why; e.address != "" {
		e.address, e.up = "", make(chan struct{})
	}
}

// run starts it once, and is over when it is.
func (e *Engine) run(ctx context.Context) error {
	ctx, end := context.WithCancel(ctx)
	defer end()
	port, err := freePort(ctx)
	if err != nil {
		return err
	}
	command := make([]string, len(e.command))
	for i, c := range e.command {
		command[i] = strings.ReplaceAll(c, Port, port)
	}
	cmd, said := exec.CommandContext(ctx, command[0], command[1:]...), &lastWords{} //nolint:gosec // the app's own engine
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	cmd.Stdout, cmd.Stderr = said, said
	cmd.Cancel, cmd.WaitDelay = in.Close, endsIn
	if err := cmd.Start(); err != nil {
		return err
	}
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		err = cmp.Or(cmd.Wait(), errEnded)
	}()
	address := "http://127.0.0.1:" + port
	for began := time.Now(); !answers(ctx, address+e.health); {
		select {
		case <-gone:
			return fmt.Errorf("it did not start (%w): %s", err, said)
		case <-time.After(50 * time.Millisecond):
		}
		if time.Since(began) > readyIn {
			end()
			<-gone
			return fmt.Errorf("it was not ready after %s: %s", readyIn, said)
		}
	}
	e.mu.Lock()
	e.address, e.why = address, nil
	close(e.up)
	e.mu.Unlock()
	<-gone
	return fmt.Errorf("it stopped (%w): %s", err, said)
}

var errEnded = errors.New("it ended by itself")

func freePort(ctx context.Context) (string, error) {
	l, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	_, port, _ := net.SplitHostPort(l.Addr().String())
	return port, l.Close()
}

func answers(ctx context.Context, address string) bool {
	ctx, done := context.WithTimeout(ctx, time.Second)
	defer done()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// Guard runs a command until it ends, or until in does, and gives its exit code. An
// app that crashes ends nothing itself, and its engine would stay, with all its
// memory. So an engine has this program as its guard, whose in the app holds: that
// ends with the app, however it ends.
func Guard(command []string, in io.Reader) int {
	if len(command) == 0 {
		return 2
	}
	ctx, end := context.WithCancel(context.Background())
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

// lastWords is the end of what an engine printed, for why it stopped. The rest is
// kept nowhere: some of them write down what they are asked.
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
