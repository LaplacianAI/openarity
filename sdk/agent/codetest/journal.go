package codetest

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// Journal is an agent.CallJournal in memory. Like a database, it refuses a
// write whose context is done.
type Journal struct {
	// Fail makes one step fail: "open", "lookup", "begin" or "end".
	Fail string

	mu      sync.Mutex
	started map[string]time.Time
	calls   map[string]map[int]agent.JournalEntry
}

// ErrJournal is the error a step Fail names returns.
var ErrJournal = errors.New("the database is down")

func (j *Journal) Open(ctx context.Context, cell string, now time.Time) (time.Time, error) {
	if err := j.refuse(ctx, "open"); err != nil {
		return time.Time{}, err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.started == nil {
		j.started = map[string]time.Time{}
	}
	if t, ok := j.started[cell]; ok {
		return t, nil
	}
	j.started[cell] = now
	return now, nil
}

func (j *Journal) Lookup(ctx context.Context, cell string, seq int) (agent.JournalEntry, bool, error) {
	if err := j.refuse(ctx, "lookup"); err != nil {
		return agent.JournalEntry{}, false, err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	e, ok := j.calls[cell][seq]
	return e, ok, nil
}

func (j *Journal) Begin(ctx context.Context, cell string, seq int, name string, args json.RawMessage) error {
	if err := j.refuse(ctx, "begin"); err != nil {
		return err
	}
	j.Put(cell, seq, agent.JournalEntry{Name: name, Args: args})
	return nil
}

func (j *Journal) End(ctx context.Context, cell string, seq int, e agent.JournalEntry) error {
	if err := j.refuse(ctx, "end"); err != nil {
		return err
	}
	j.Put(cell, seq, e)
	return nil
}

// Put records an entry, as a test sets up what a cell's earlier run did.
func (j *Journal) Put(cell string, seq int, e agent.JournalEntry) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.calls == nil {
		j.calls = map[string]map[int]agent.JournalEntry{}
	}
	if j.calls[cell] == nil {
		j.calls[cell] = map[int]agent.JournalEntry{}
	}
	j.calls[cell][seq] = e
}

// Entry is what the journal holds for a call, and whether it holds one.
func (j *Journal) Entry(cell string, seq int) (agent.JournalEntry, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	e, ok := j.calls[cell][seq]
	return e, ok
}

// Cells are the keys of the cells the journal holds.
func (j *Journal) Cells() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	var out []string
	for c := range j.started {
		out = append(out, c)
	}
	return out
}

func (j *Journal) refuse(ctx context.Context, step string) error {
	if j.Fail == step {
		return ErrJournal
	}
	return ctx.Err()
}

// Limits are code mode's limits at sizes a test passes easily: change the one
// a test is about.
func Limits() agent.CodeLimits {
	return agent.CodeLimits{
		Wall: 5 * time.Second, Compute: time.Second, Memory: 64 << 20,
		Source: 4096, Output: 4096, Bridge: 1 << 16, CallsPerCell: 10, CallsPerRun: 20,
	}
}
