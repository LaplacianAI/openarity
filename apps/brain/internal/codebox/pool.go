package codebox

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// hardGrace is how much script time past its compute a cell has before the
// brain kills its child, for what the VM's interrupt cannot reach (a
// regular expression mid-match); and how long a stopped cell has to end.
const hardGrace = 2 * time.Second

// readyWithin is how long a new child has to say it holds its limits.
const readyWithin = 10 * time.Second

// ErrClosed is a pool's Run after Close.
var ErrClosed = errors.New("the code sandbox is closed")

// Pool runs cells in a few children of the brain's own binary, many at once
// in each, every cell in a fresh VM. It is an agent.CodeRuntime.
type Pool struct {
	c      Config
	next   atomic.Uint64
	mu     sync.Mutex
	kids   []*child
	freed  chan struct{} // closed, and replaced, whenever a slot frees
	closed bool
}

var _ agent.CodeRuntime = (*Pool)(nil)

// New sizes the pool against what this worker may use and starts every
// child, or refuses with the numbers.
func New(c Config) (*Pool, error) {
	c, err := c.withDefaults()
	if err != nil {
		return nil, err
	}
	n, err := size(c, available())
	if err != nil {
		return nil, err
	}
	p := &Pool{c: c, freed: make(chan struct{})}
	for range n {
		k, err := p.spawn()
		if err != nil {
			_ = p.Close()
			return nil, err
		}
		p.kids = append(p.kids, k)
	}
	return p, nil
}

// Memory is the most a child holds: what CodeLimits.Memory says, since a
// cell's memory is its child's.
func (p *Pool) Memory() int64 { return p.c.Memory }

// Close kills every child and waits for them.
func (p *Pool) Close() error {
	p.mu.Lock()
	p.closed = true
	kids := p.kids
	p.mu.Unlock()
	for _, k := range kids {
		k.kill("the code sandbox closed")
		<-k.exited
	}
	return nil
}

// Run runs one cell in a child with room and makes its calls through h.
func (p *Pool) Run(ctx context.Context, c agent.Cell, h agent.CodeHost) (agent.CellResult, error) {
	k, err := p.take(ctx)
	if err != nil {
		return agent.CellResult{}, err
	}
	defer p.release(k)

	id := p.next.Add(1)
	inbox, ok := k.open(id)
	if !ok {
		return k.death(false, p.c.Memory), nil
	}
	defer k.close(id)
	if !k.send(message{
		Kind: kindCell, Cell: id, Source: c.Source, Prelude: c.Prelude,
		Start: c.Start.UnixMilli(), Seed: c.Seed, Compute: c.Compute,
	}) {
		<-k.exited
		return k.death(false, p.c.Memory), nil
	}

	var ran atomic.Bool // this cell's own script time ran out
	hard := newBudget(c.Compute+hardGrace, func() {
		ran.Store(true)
		k.kill("a script beside it ran past its compute")
	})
	defer hard.stop()

	cancelled := ctx.Done()
	var grace <-chan time.Time
	for {
		select {
		case m := <-inbox:
			switch m.Kind {
			case kindCall:
				hard.pause()
				out, err := h.Call(ctx, m.Tool, m.Args)
				hard.resume()
				r := message{Kind: kindResult, Cell: id, OK: err == nil, Text: out}
				if err != nil {
					r.Err = err.Error()
				}
				k.send(r)
			case kindDone:
				return resultOf(m), ctx.Err()
			case kindReady, kindCell, kindResult, kindStop:
				// never routed to a cell
			default:
			}
		case <-k.exited:
			return k.death(ran.Load(), p.c.Memory), ctx.Err()
		case <-cancelled:
			cancelled = nil
			hard.stop()
			k.send(message{Kind: kindStop, Cell: id})
			grace = time.After(hardGrace)
		case <-grace:
			k.kill("a script beside it would not stop")
			<-k.exited
			return agent.CellResult{Status: agent.CellTimeout, Error: &agent.ScriptError{
				Name: timeoutErrorName, Message: "the script was stopped",
			}}, ctx.Err()
		}
	}
}

func resultOf(m message) agent.CellResult {
	return agent.CellResult{Status: m.Status, Value: m.Value, Logs: m.Logs, Error: m.Error}
}

// take is the least busy live child with room, a dead one replaced first;
// with every child full it waits for room, or for ctx.
func (p *Pool) take(ctx context.Context) (*child, error) {
	for {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, ErrClosed
		}
		var best *child
		for i, k := range p.kids {
			if k.isDead() {
				fresh, err := p.spawn()
				if err != nil {
					p.mu.Unlock()
					return nil, err
				}
				p.kids[i], k = fresh, fresh
			}
			if n := k.busy(); n < p.c.CellsPerChild && (best == nil || n < best.busy()) {
				best = k
			}
		}
		if best != nil {
			best.active.Add(1)
			p.mu.Unlock()
			return best, nil
		}
		freed := p.freed
		p.mu.Unlock()
		select {
		case <-freed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (p *Pool) release(k *child) {
	k.active.Add(-1)
	p.mu.Lock()
	close(p.freed)
	p.freed = make(chan struct{})
	p.mu.Unlock()
}

// spawn starts a child with an empty environment and waits for it to say
// it holds its limits.
func (p *Pool) spawn() (*child, error) {
	cmd := exec.Command(p.c.Path, Role, "--memory", strconv.FormatInt(p.c.Memory, 10)) //nolint:gosec,noctx // the brain's own binary; a child outlives any one request, and Close ends it
	cmd.Env = []string{}
	cmd.SysProcAttr = sysProcAttr()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	k := &child{cmd: cmd, in: stdin, cells: map[uint64]chan message{}, exited: make(chan struct{}), stderr: &tailBuffer{}}
	cmd.Stderr = k.stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("the code sandbox could not start: %w", err)
	}
	ready := make(chan struct{})
	go k.read(stdout, ready, p.c.Logger)
	select {
	case <-ready:
		return k, nil
	case <-k.exited:
		return nil, fmt.Errorf("the code sandbox stopped as it started: %s", k.why)
	case <-time.After(readyWithin):
		k.kill("")
		<-k.exited
		return nil, fmt.Errorf("the code sandbox did not start within %s", readyWithin)
	}
}

// child is one process of the pool, and the cells it runs.
type child struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	active atomic.Int32
	stderr *tailBuffer

	wmu sync.Mutex // one line written at a time

	mu       sync.Mutex
	cells    map[uint64]chan message
	dead     bool
	killedBy string // why the brain killed it, when it did
	why      string // how it died
	memory   bool   // it died of memory
	exited   chan struct{}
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
	ch := make(chan message, 2)
	k.cells[id] = ch
	return ch, true
}

func (k *child) close(id uint64) {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.cells, id)
}

func (k *child) send(m message) bool {
	b, err := json.Marshal(m)
	if err != nil {
		return false
	}
	k.wmu.Lock()
	defer k.wmu.Unlock()
	_, err = k.in.Write(append(b, '\n'))
	return err == nil
}

// kill ends the child; why, when given, is what its other cells are told.
func (k *child) kill(why string) {
	k.mu.Lock()
	if k.killedBy == "" {
		k.killedBy = why
	}
	k.mu.Unlock()
	_ = k.cmd.Process.Kill()
}

// read routes the child's lines to their cells until it ends, then says
// how it died.
func (k *child) read(stdout io.Reader, ready chan struct{}, log *slog.Logger) {
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), maxMessage)
	for sc.Scan() {
		var m message
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		if m.Kind == kindReady {
			close(ready)
			continue
		}
		k.mu.Lock()
		ch := k.cells[m.Cell]
		k.mu.Unlock()
		if ch != nil {
			ch <- m
		}
	}
	if sc.Err() != nil {
		// A line past the limit: the child broke the wire, so it goes.
		_ = k.cmd.Process.Kill()
	}
	_ = k.cmd.Wait()
	why, memory := deathOf(k.cmd.ProcessState, k.stderr.String())
	k.mu.Lock()
	k.dead, k.why, k.memory = true, why, memory
	cells := len(k.cells)
	killedBy := k.killedBy
	k.mu.Unlock()
	if cells > 0 {
		log.Warn("code sandbox stopped", "why", why, "killed_for", killedBy, "cells", cells, "stderr", k.stderr.String())
	}
	close(k.exited)
}

// death is what a cell of a dead child is told: its own runaway, its
// child's memory, or a neighbour's fault.
func (k *child) death(own bool, memory int64) agent.CellResult {
	k.mu.Lock()
	defer k.mu.Unlock()
	switch {
	case own:
		return agent.CellResult{Status: agent.CellTimeout, Error: &agent.ScriptError{
			Name: timeoutErrorName, Message: fmt.Sprintf("the script ran %s past its compute and was stopped", hardGrace),
		}}
	case k.killedBy != "":
		return agent.CellResult{Status: agent.CellError, Error: &agent.ScriptError{
			Name: sandboxErrorName, Message: "the script was stopped because " + k.killedBy + "; it did nothing wrong itself",
		}}
	case k.memory:
		return agent.CellResult{Status: agent.CellLimit, Error: &agent.ScriptError{
			Name: limitErrorName, Message: fmt.Sprintf("the process running the script passed its %d MiB of memory, from this script or one beside it", memory>>20),
		}}
	}
	return agent.CellResult{Status: agent.CellError, Error: &agent.ScriptError{
		Name: sandboxErrorName, Message: "the process running the script stopped: " + k.why,
	}}
}

// deathOf says how a child ended, and whether it was its memory: its own
// watch, or a SIGKILL nobody in the brain sent, which is the kernel's.
func deathOf(st *os.ProcessState, stderr string) (string, bool) {
	ws, _ := st.Sys().(syscall.WaitStatus)
	switch {
	case ws.Exited() && ws.ExitStatus() == exitMemory:
		return pastMemory, true
	case ws.Signaled() && ws.Signal() == syscall.SIGKILL:
		return "killed", true
	case ws.Signaled():
		return "signal " + ws.Signal().String(), false
	case strings.Contains(stderr, "out of memory"), strings.Contains(stderr, "cannot allocate memory"):
		// RLIMIT_DATA refused an allocation the watch was too slow to see.
		return "the Go runtime ran out of memory under its limit", true
	}
	return fmt.Sprintf("exit %d: %s", ws.ExitStatus(), firstLine(stderr)), false
}

// firstLine is what a dying process said first, which for a Go panic is
// what went wrong; the rest is its goroutines.
func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	if len(line) > 200 {
		line = line[:200]
	}
	return line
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
