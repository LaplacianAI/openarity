package codebox

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// hardGrace is how much script time past its compute a cell has before the
// brain kills its child, for what the VM's interrupt cannot reach (a
// regular expression mid-match); and how long a stopped cell has to end.
const hardGrace = 2 * time.Second

// readyWithin is how long a new child has to say it holds its limits.
const readyWithin = 10 * time.Second

// respawnBackoff is how long a slot whose child would not start waits
// before it is tried again, so a binary that cannot start is not forked in
// a loop.
const respawnBackoff = time.Second

// ErrClosed is a pool's Run after Close.
var ErrClosed = errors.New("the code sandbox is closed")

// Pool runs cells in a few children of the brain's own binary, many at once
// in each, every cell in a fresh VM. It is an agent.CodeRuntime.
type Pool struct {
	c    Config
	next atomic.Uint64

	mu      sync.Mutex
	slots   []*slot
	freed   chan struct{} // closed, and replaced, whenever a cell ends or a child starts
	closed  bool
	lastErr error // why the last child would not start, until one does
	starts  sync.WaitGroup
}

// slot is one child's place in the pool, and whether a new child is being
// started for it.
type slot struct {
	k         *child
	replacing bool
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
		p.slots = append(p.slots, &slot{k: k})
	}
	return p, nil
}

// Memory is the most a child holds: what CodeLimits.Memory says, since a
// cell's memory is its child's.
func (p *Pool) Memory() int64 { return p.c.Memory }

// Close kills every child, and any being started, and waits for them.
func (p *Pool) Close() error {
	p.mu.Lock()
	p.closed = true
	var kids []*child
	for _, s := range p.slots {
		kids = append(kids, s.k)
	}
	p.mu.Unlock()
	p.starts.Wait() // a start that finishes now kills its own child
	for _, k := range kids {
		k.kill("the code sandbox closed")
		<-k.exited
	}
	return nil
}

// Run runs one cell in a child with room and makes its calls through h.
func (p *Pool) Run(ctx context.Context, c agent.Cell, h agent.CodeHost) (agent.CellResult, error) {
	switch {
	case c.Compute <= 0:
		return agent.CellResult{}, errors.New("a cell needs some compute")
	case c.Memory > p.c.Memory:
		return agent.CellResult{}, fmt.Errorf("a cell asks for %d MiB; a child holds %d MiB", c.Memory>>20, p.c.Memory>>20)
	}
	k, err := p.take(ctx)
	if err != nil {
		return agent.CellResult{}, err
	}
	defer p.release(k)

	id := p.next.Add(1)
	inbox, ok := k.open(id)
	if !ok {
		return k.death(false), nil
	}
	defer k.close(id)
	if err := k.send(message{
		Kind: kindCell, Cell: id, Source: c.Source, Prelude: c.Prelude,
		Start: c.Start.UnixMilli(), Seed: c.Seed, Compute: c.Compute,
	}); err != nil {
		if errors.Is(err, errTooLong) {
			return agent.CellResult{Status: agent.CellLimit, Error: &agent.ScriptError{Name: limitErrorName, Message: "the script is too large to send"}}, nil
		}
		<-k.exited
		return k.death(false), nil
	}

	var overran atomic.Bool // this cell's own script time ran out
	hard := newBudget(c.Compute+hardGrace, func() {
		overran.Store(true)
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
				if ctx.Err() != nil {
					continue // the run is over: the stop goes, not this result
				}
				r := message{Kind: kindResult, Cell: id, OK: err == nil, Text: out}
				if err != nil {
					r.Text, r.Err = "", err.Error()
				}
				if errors.Is(k.send(r), errTooLong) {
					_ = k.send(message{Kind: kindResult, Cell: id, Err: "the result was too large to send to the script"})
				}
			case kindDone:
				return resultOf(m), ctx.Err()
			case kindReady, kindCell, kindResult, kindStop:
				// never routed to a cell
			default:
			}
		case <-k.exited:
			return k.ended(inbox, overran.Load()), ctx.Err()
		case <-cancelled:
			cancelled = nil
			_ = k.send(message{Kind: kindStop, Cell: id}) // under the hard stop still, should the write wedge
			hard.stop()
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

// take is the least busy live child with room. A dead child is replaced
// off the lock; while every child is full or starting it waits for room,
// or for ctx; with none alive and the last start failed, it says why.
func (p *Pool) take(ctx context.Context) (*child, error) {
	for {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, ErrClosed
		}
		var best *child
		alive := false
		for _, s := range p.slots {
			if s.k.isDead() {
				if !s.replacing {
					s.replacing = true
					p.starts.Add(1)
					go p.replace(s)
				}
				continue
			}
			alive = true
			if n := s.k.busy(); n < p.c.CellsPerChild && (best == nil || n < best.busy()) {
				best = s.k
			}
		}
		if best != nil {
			best.active.Add(1)
			p.mu.Unlock()
			return best, nil
		}
		if !alive && p.lastErr != nil {
			err := p.lastErr
			p.mu.Unlock()
			return nil, err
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

// replace starts a child for a slot whose child died. A child that will not
// start leaves the slot empty a while, its error for take to give.
func (p *Pool) replace(s *slot) {
	defer p.starts.Done()
	k, err := p.spawn()
	if err != nil {
		p.mu.Lock()
		p.lastErr = err
		p.wake()
		p.mu.Unlock()
		time.Sleep(respawnBackoff)
		p.mu.Lock()
		s.replacing = false
		p.wake()
		p.mu.Unlock()
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		k.kill("the code sandbox closed")
		<-k.exited
		return
	}
	s.k, s.replacing, p.lastErr = k, false, nil
	p.wake()
}

func (p *Pool) release(k *child) {
	k.active.Add(-1)
	p.mu.Lock()
	p.wake()
	p.mu.Unlock()
}

// wake tells every waiting take to look again; p.mu is held.
func (p *Pool) wake() {
	close(p.freed)
	p.freed = make(chan struct{})
}

// spawn starts a child with an empty environment and waits for it to say
// it holds its limits.
func (p *Pool) spawn() (*child, error) {
	cmd := exec.Command(p.c.Path, Role, "--memory", strconv.FormatInt(p.c.Memory, 10)) //nolint:gosec,noctx // the brain's own binary; a child outlives any one request, and Close ends it
	// Nothing of the brain's, and UTC, so a script's Date is the same on
	// every worker whatever its zone: goja reads time.Local.
	cmd.Env = []string{"TZ=UTC"}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	k := &child{cmd: cmd, in: stdin, memory: p.c.Memory, cells: map[uint64]chan message{}, exited: make(chan struct{}), stderr: &tailBuffer{}}
	cmd.Stderr = k.stderr
	// A process that left something holding its pipes is not waited on.
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("the code sandbox could not start: %w", err)
	}
	ready := make(chan struct{})
	go k.read(stdout, ready, p.c.Logger)
	t := time.NewTimer(readyWithin)
	defer t.Stop()
	select {
	case <-ready:
		return k, nil
	case <-k.exited:
		return nil, fmt.Errorf("the code sandbox stopped as it started: %s", k.why)
	case <-t.C:
		k.kill("")
		<-k.exited
		return nil, fmt.Errorf("the code sandbox did not start within %s", readyWithin)
	}
}
