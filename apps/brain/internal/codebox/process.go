package codebox

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// Why the brain kills a child: each is what its other cells are told, after
// "the script was stopped because".
const (
	wireReason        = "the process running it broke the wire"
	readingReason     = "the process running it stopped reading"
	closedReason      = "the code sandbox closed"
	runawayReason     = "a script beside it ran past its compute"
	unstoppableReason = "a script beside it would not stop"
)

// inboxSize is what a cell's inbox holds. A cell has at most one message
// unread: it sends a call and waits for its result, and its done is last.
// A child that fills an inbox has broken that, and is killed.
const inboxSize = 2

// child is one process of the pool, as the brain sees it, and its cells.
type child struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	memory int64 // its cap, which a cell told of its death reads
	active atomic.Int32
	stderr *tailBuffer

	wmu sync.Mutex // one line written at a time

	exited chan struct{} // closed once it has died and why is known

	mu       sync.Mutex // guards the fields below
	cells    map[uint64]chan message
	dead     bool
	killedBy string // why the brain killed it, when it did
	why      string // how it died
	ofMemory bool   // it died of memory
}

func (k *child) busy() int { return int(k.active.Load()) }

func (k *child) isDead() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.dead
}

func (k *child) open(id uint64) (chan message, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.dead {
		return nil, false
	}
	ch := make(chan message, inboxSize)
	k.cells[id] = ch
	return ch, true
}

func (k *child) close(id uint64) {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.cells, id)
}

// send writes one line, or kills a child that will not read it in time.
// errTooLong is the message's, and the child is left as it is.
func (k *child) send(m message) error {
	b, err := encode(m)
	if err != nil {
		return err
	}
	k.wmu.Lock()
	defer k.wmu.Unlock()
	if d, ok := k.in.(interface{ SetWriteDeadline(time.Time) error }); ok {
		_ = d.SetWriteDeadline(time.Now().Add(writeWithin))
	}
	if _, err := k.in.Write(b); err != nil {
		// A write that fails before its time is up is most often to a child
		// that has just died, and how it died is read's to say: a reason
		// noted here would hide that it was its memory. One that lives on
		// with its input closed reads nothing either.
		if errors.Is(err, os.ErrDeadlineExceeded) || !k.endsWithin(writeWithin) {
			k.kill(readingReason)
		}
		return err
	}
	return nil
}

// endsWithin waits until the child has died and why is known, for d at most.
func (k *child) endsWithin(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-k.exited:
		return true
	case <-t.C:
		return false
	}
}

// kill ends the child; why, when given, is what its other cells are told,
// unless it had already died of something else.
func (k *child) kill(why string) {
	k.mu.Lock()
	if k.killedBy == "" && !k.dead {
		k.killedBy = why
	}
	k.mu.Unlock()
	_ = k.cmd.Process.Kill()
}

// read routes the child's lines to their cells until it ends, then says
// how it died.
func (k *child) read(stdout io.Reader, ready chan struct{}, log *slog.Logger) {
	sc := newScanner(stdout)
	readied := false
	for sc.Scan() {
		var m message
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			k.kill(wireReason)
			break
		}
		if m.Kind == kindReady {
			if !readied {
				readied = true
				close(ready)
			}
			continue
		}
		k.mu.Lock()
		ch := k.cells[m.Cell]
		k.mu.Unlock()
		if ch == nil {
			continue
		}
		select {
		case ch <- m:
		default:
			k.kill(wireReason)
		}
	}
	if sc.Err() != nil {
		k.kill(wireReason)
	}
	_ = k.cmd.Wait()
	why, ofMemory := deathOf(k.cmd.ProcessState, k.stderr.String())
	k.mu.Lock()
	k.dead, k.why, k.ofMemory = true, why, ofMemory
	cells := len(k.cells)
	killedBy := k.killedBy
	k.mu.Unlock()
	if cells > 0 {
		log.Warn("code sandbox stopped", "why", why, "killed_for", killedBy, "cells", cells, "stderr", firstLine(k.stderr.String()))
	}
	close(k.exited)
}

// ended is a cell's end once its child has gone: its own done, when that
// came just before, else what its child's death says.
func (k *child) ended(inbox <-chan message, overran bool) agent.CellResult {
	for {
		select {
		case m := <-inbox:
			if m.Kind == kindDone {
				return resultOf(m)
			}
		default:
			return k.death(overran)
		}
	}
}

// death is what a cell of a dead child is told: its own runaway, the
// brain's reason for killing it, its memory, or how else it died.
func (k *child) death(overran bool) agent.CellResult {
	k.mu.Lock()
	defer k.mu.Unlock()
	switch {
	case overran:
		return agent.CellResult{Status: agent.CellTimeout, Error: &agent.ScriptError{
			Name: timeoutErrorName, Message: fmt.Sprintf("the script ran %s past its compute and was stopped", hardGrace),
		}}
	case k.killedBy != "":
		return agent.CellResult{Status: agent.CellError, Error: &agent.ScriptError{
			Name: sandboxErrorName, Message: "the script was stopped because " + k.killedBy + "; it did nothing wrong itself",
		}}
	case k.ofMemory:
		return agent.CellResult{Status: agent.CellLimit, Error: &agent.ScriptError{
			Name: limitErrorName, Message: fmt.Sprintf("the process running the script %s, past its %d MiB of memory, from this script or one beside it", k.why, k.memory>>20),
		}}
	}
	return agent.CellResult{Status: agent.CellError, Error: &agent.ScriptError{
		Name: sandboxErrorName, Message: "the process running the script stopped: " + k.why,
	}}
}

// deathOf says how a child ended, and whether it was its memory: its own
// watch, the Go runtime refused under RLIMIT_DATA, or a SIGKILL nobody in
// the brain sent. The last is the kernel's OOM killer in practice, since a
// child's score makes it the first taken; an operator's kill -9 reads the same.
func deathOf(st *os.ProcessState, stderr string) (string, bool) {
	ws, _ := st.Sys().(syscall.WaitStatus)
	switch {
	case ws.Exited() && ws.ExitStatus() == exitMemory:
		return "stopped itself", true
	case ws.Signaled() && ws.Signal() == syscall.SIGKILL:
		return "was killed by the system, most likely", true
	case ws.Signaled():
		return "signal " + ws.Signal().String(), false
	case strings.Contains(stderr, "out of memory"), strings.Contains(stderr, "cannot allocate memory"):
		return "was refused memory by the kernel", true
	}
	return fmt.Sprintf("exit %d: %s", ws.ExitStatus(), firstLine(stderr)), false
}

// firstLine is what a dying process said first, which for a Go panic is
// what went wrong; the rest is its goroutines.
func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return clipText(line, 200)
}

// tailBuffer keeps what a child wrote to stderr: the first KiB, where a
// Go runtime says what killed it, and the last 3 KiB.
type tailBuffer struct {
	mu         sync.Mutex
	head, tail []byte
}

const (
	stderrHead = 1 << 10
	stderrTail = 3 << 10
)

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := len(p)
	if room := stderrHead - len(t.head); room > 0 {
		k := min(room, len(p))
		t.head = append(t.head, p[:k]...)
		p = p[k:]
	}
	t.tail = append(t.tail, p...)
	if len(t.tail) > stderrTail {
		t.tail = append(t.tail[:0], t.tail[len(t.tail)-stderrTail:]...)
	}
	return n, nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.head) + string(t.tail)
}
