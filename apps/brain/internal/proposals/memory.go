package proposals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// memoryKind is a memory proposal's kind: switching on it names only the
// three, where a switch on Kind would name every kind of harness change too.
type memoryKind Kind

const (
	memoryNew  = memoryKind(KindMemoryNew)
	memoryEdit = memoryKind(KindMemoryEdit)
	memoryDrop = memoryKind(KindMemoryDrop)
)

// MemoryState is one memory on one side of a memory proposal: before, the
// memory it edits or drops, with its id; after, the memory it makes.
type MemoryState struct {
	ID        *uuid.UUID `json:"id,omitempty"`
	Scope     string     `json:"scope"`
	AgentID   *uuid.UUID `json:"agent_id,omitempty"`
	SessionID *uuid.UUID `json:"session_id,omitempty"`
	Text      string     `json:"text"`
	Always    bool       `json:"always"`
	// ValidUntil is the last day it holds, as YYYY-MM-DD, or nil for none.
	ValidUntil *string `json:"valid_until,omitempty"`
}

// MemoryNow is a stored memory as a proposal's before side.
func MemoryNow(m db.Memory) MemoryState {
	st := MemoryState{ID: &m.ID, Scope: m.Scope, AgentID: m.AgentID, SessionID: m.SessionID, Text: m.Text, Always: m.Always}
	if m.ValidUntil.Valid {
		d := m.ValidUntil.Time.Format(time.DateOnly)
		st.ValidUntil = &d
	}
	return st
}

// Owner is whose memory it is.
func (m MemoryState) Owner() memory.Owner {
	o := memory.Owner{Scope: memory.Scope(m.Scope)}
	if m.AgentID != nil {
		o.AgentID = *m.AgentID
	}
	if m.SessionID != nil {
		o.SessionID = *m.SessionID
	}
	return o
}

func (m MemoryState) draft() (memory.Draft, error) {
	d := memory.Draft{Text: m.Text, Always: m.Always}
	if m.ValidUntil != nil {
		t, err := time.Parse(time.DateOnly, *m.ValidUntil)
		if err != nil {
			return memory.Draft{}, refuse("valid_until %q is not a date", *m.ValidUntil)
		}
		d.ValidUntil = &t
	}
	return d, nil
}

func (m MemoryState) sameOwner(o MemoryState) bool {
	return m.Scope == o.Scope && sameID(m.AgentID, o.AgentID) && sameID(m.SessionID, o.SessionID)
}

func (m MemoryState) sameFact(o MemoryState) bool {
	return m.Text == o.Text && m.Always == o.Always && sameString(m.ValidUntil, o.ValidUntil)
}

func sameID(a, b *uuid.UUID) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func sameString(a, b *string) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

// MemoryOf is the memory a memory proposal is about: the one it makes, or
// the one it drops.
func MemoryOf(before, after Snapshot) *MemoryState {
	if after.Memory != nil {
		return after.Memory
	}
	return before.Memory
}

// checkMemory holds a memory proposal to its shape: a new memory, one that
// replaces another of the same owner, or one taken out of use. A person's own
// memory is never proposed: what they ask for is theirs, and kept at once.
func checkMemory(kind Kind, before, after Snapshot) error {
	if before.Agent != nil || after.Agent != nil || before.Skill != nil || after.Skill != nil {
		return refuse("a %s proposal is about a memory, and nothing else", kind)
	}
	b, a := before.Memory, after.Memory
	switch memoryKind(kind) {
	case memoryNew:
		if b != nil || a == nil || a.ID != nil {
			return refuse("a memory_new makes one memory, and replaces none")
		}
	case memoryEdit:
		if b == nil || a == nil || b.ID == nil || a.ID != nil {
			return refuse("a memory_edit names the memory it replaces, and makes one")
		}
		if !b.sameOwner(*a) {
			return refuse("a memory_edit keeps the memory's owner")
		}
		if b.sameFact(*a) {
			return refuse("the proposal changes nothing")
		}
	case memoryDrop:
		if b == nil || a != nil || b.ID == nil {
			return refuse("a memory_drop names the memory it drops, and makes none")
		}
	default:
		return refuse("%q is not a kind of memory proposal", kind)
	}
	for _, m := range []*MemoryState{b, a} {
		if m == nil {
			continue
		}
		if err := checkMemoryState(*m); err != nil {
			return err
		}
	}
	return nil
}

func checkMemoryState(m MemoryState) error {
	switch memory.Scope(m.Scope) {
	case memory.Team:
		if m.AgentID != nil || m.SessionID != nil {
			return refuse("the team's memory names no agent or conversation")
		}
	case memory.Agent:
		if m.AgentID == nil || m.SessionID != nil {
			return refuse("an agent's memory names its agent, and no conversation")
		}
	case memory.Conversation:
		if m.SessionID == nil || m.AgentID != nil {
			return refuse("a conversation's memory names its conversation, and no agent")
		}
	case memory.User:
		return refuse("a person's own memory is kept when they ask, never proposed")
	case memory.About:
		return refuse("what is known of someone in a chat is kept as it is learned, never proposed")
	default:
		return refuse("a memory's scope is team, agent or conversation")
	}
	text, err := memory.CheckText(m.Text, memory.MaxChars)
	if err != nil {
		return ruleError{err.Error()}
	}
	if text != m.Text {
		return refuse("a proposed memory's text has no space around it")
	}
	_, err = m.draft()
	return err
}

// applyMemory writes a memory proposal through the memory rules, in the
// decision's transaction. The owner's lock is held already, so the memory it
// edits or drops cannot change between the comparison and the write.
func (d Decider) applyMemory(ctx context.Context, q *db.Queries, p Proposal, by uuid.UUID) error {
	row := p.Row
	from := memory.Origin{By: by, Source: memory.SourceRun}
	if row.MemoryRequestID != nil {
		run, err := q.GetMemoryRequestRun(ctx, db.GetMemoryRequestRunParams{ID: *row.MemoryRequestID, TeamID: row.TeamID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("reading the memory request's run: %w", err)
		}
		from.FromRun = run
	}

	switch memoryKind(row.Kind) {
	case memoryNew:
		next, err := madeMemory(p)
		if err != nil {
			return err
		}
		draft, err := next.draft()
		if err != nil {
			return err
		}
		made, err := d.memory.AddIn(ctx, q, row.TeamID, next.Owner(), draft, from)
		if err != nil {
			return mapMemory(err)
		}
		return recordCreated(ctx, q, p, made.ID)
	case memoryEdit:
		old, err := changedMemory(p)
		if err != nil {
			return err
		}
		next, err := madeMemory(p)
		if err != nil {
			return err
		}
		if err := expectMemory(ctx, q, row.TeamID, old); err != nil {
			return err
		}
		draft, err := next.draft()
		if err != nil {
			return err
		}
		made, err := d.memory.EditIn(ctx, q, row.TeamID, *old.ID, draft, from)
		if err != nil {
			return mapMemory(err)
		}
		return recordCreated(ctx, q, p, made.ID)
	case memoryDrop:
		old, err := changedMemory(p)
		if err != nil {
			return err
		}
		if err := expectMemory(ctx, q, row.TeamID, old); err != nil {
			return err
		}
		return mapMemory(d.memory.DropIn(ctx, q, row.TeamID, *old.ID, by))
	default:
		return fmt.Errorf("%q is not a kind of memory proposal", row.Kind)
	}
}

// recordCreated keeps on the proposal the memory it made, which its revert
// takes out of use again.
func recordCreated(ctx context.Context, q *db.Queries, p Proposal, made uuid.UUID) error {
	snap := p.After
	snap.CreatedMemory = &made
	raw, err := json.Marshal(snap)
	if err != nil {
		return fmt.Errorf("encoding the applied after: %w", err)
	}
	if err := q.SetImprovementProposalAfter(ctx, db.SetImprovementProposalAfterParams{ID: p.Row.ID, After: raw}); err != nil {
		return fmt.Errorf("recording the memory it made: %w", err)
	}
	return nil
}

// revertMemory puts back what an applied memory proposal changed, refusing
// when the memory has changed since.
func (d Decider) revertMemory(ctx context.Context, q *db.Queries, p Proposal, by uuid.UUID) error {
	row := p.Row
	switch memoryKind(row.Kind) {
	case memoryNew:
		created, err := createdMemory(p)
		if err != nil {
			return err
		}
		// Refused, as changed, unless the memory it made is still active.
		return mapMemory(d.memory.DropIn(ctx, q, row.TeamID, created, by))
	case memoryEdit:
		created, err := createdMemory(p)
		if err != nil {
			return err
		}
		old, err := changedMemory(p)
		if err != nil {
			return err
		}
		// Restoring the old memory replaces whatever of its chain is active,
		// so only while that is still the memory the edit made.
		if err := memoryStatus(ctx, q, row.TeamID, created, memory.Active); err != nil {
			return err
		}
		_, err = d.memory.RestoreIn(ctx, q, row.TeamID, *old.ID, by)
		return mapMemory(err)
	case memoryDrop:
		old, err := changedMemory(p)
		if err != nil {
			return err
		}
		// Likewise only while it is still the dropped memory: one a person
		// restored and edited since is theirs.
		if err := memoryStatus(ctx, q, row.TeamID, *old.ID, memory.Dropped); err != nil {
			return err
		}
		_, err = d.memory.RestoreIn(ctx, q, row.TeamID, *old.ID, by)
		return mapMemory(err)
	default:
		return fmt.Errorf("%q is not a kind of memory proposal", row.Kind)
	}
}

// changedMemory, madeMemory and createdMemory read a stored proposal's
// sides. Check holds a proposal to them when it is stored and approved, but a
// revert reads the row as stored, so a row missing one is an error, not a
// nil to follow.
func changedMemory(p Proposal) (MemoryState, error) {
	if p.Before.Memory == nil || p.Before.Memory.ID == nil {
		return MemoryState{}, fmt.Errorf("a %s proposal without the memory it changes", p.Row.Kind)
	}
	return *p.Before.Memory, nil
}

func madeMemory(p Proposal) (MemoryState, error) {
	if p.After.Memory == nil {
		return MemoryState{}, fmt.Errorf("a %s proposal without the memory it makes", p.Row.Kind)
	}
	return *p.After.Memory, nil
}

func createdMemory(p Proposal) (uuid.UUID, error) {
	if p.After.CreatedMemory == nil {
		return uuid.Nil, fmt.Errorf("an applied %s without the memory it made", p.Row.Kind)
	}
	return *p.After.CreatedMemory, nil
}

// lockMemoryOwner holds the owner a memory proposal writes to: every write to
// an owner's memories takes this lock first.
func lockMemoryOwner(ctx context.Context, q *db.Queries, teamID uuid.UUID, m MemoryState) error {
	agent, session, user, _ := m.Owner().IDs()
	return q.LockMemoryOwner(ctx, db.LockMemoryOwnerParams{
		TeamID: teamID, Scope: m.Scope, AgentID: agent, SessionID: session, UserID: user,
	})
}

// expectMemory is whether the memory is as the proposal shows it: an
// approver reads the before side, and approves a change to that text. Its
// state is the memory rules' to hold.
func expectMemory(ctx context.Context, q *db.Queries, teamID uuid.UUID, want MemoryState) error {
	m, err := q.GetMemory(ctx, db.GetMemoryParams{TeamID: teamID, ID: *want.ID})
	if err != nil {
		return mapChanged(err)
	}
	if now := MemoryNow(m); !now.sameOwner(want) || !now.sameFact(want) {
		return ErrChanged
	}
	return nil
}

func memoryStatus(ctx context.Context, q *db.Queries, teamID, id uuid.UUID, status string) error {
	m, err := q.GetMemory(ctx, db.GetMemoryParams{TeamID: teamID, ID: id})
	if err != nil {
		return mapChanged(err)
	}
	if m.Status != status {
		return ErrChanged
	}
	return nil
}

// mapMemory says a refusal of the memory rules in the proposals' terms: a
// memory or an owner gone, or in another state, is a target that changed;
// anything else is said as the rules say it.
func mapMemory(err error) error {
	switch memory.KindOf(err) {
	case 0:
		return err
	case memory.NotFound, memory.Conflict:
		return ErrChanged
	case memory.Invalid, memory.Limit, memory.Off:
		return ruleError{err.Error()}
	}
	return ruleError{err.Error()}
}

func memoryChanges(b, a *MemoryState) []Change {
	var out []Change
	text := func(m *MemoryState) any {
		if m == nil {
			return nil
		}
		return m.Text
	}
	always := func(m *MemoryState) string {
		if m != nil && m.Always {
			return "on"
		}
		return "off"
	}
	until := func(m *MemoryState) string {
		if m == nil || m.ValidUntil == nil {
			return "none"
		}
		return *m.ValidUntil
	}
	if bt, at := text(b), text(a); bt != at {
		out = append(out, Change{Field: "text", Type: "text", Before: bt, After: at})
	}
	if x, y := always(b), always(a); x != y {
		out = append(out, Change{Field: "always", Type: "value", Before: x, After: y})
	}
	if x, y := until(b), until(a); x != y {
		out = append(out, Change{Field: "valid_until", Type: "value", Before: x, After: y})
	}
	return out
}
