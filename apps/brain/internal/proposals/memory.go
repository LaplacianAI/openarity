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
	switch kind {
	case KindMemoryNew:
		if b != nil || a == nil || a.ID != nil {
			return refuse("a memory_new makes one memory, and replaces none")
		}
	case KindMemoryEdit:
		if b == nil || a == nil || b.ID == nil || a.ID != nil {
			return refuse("a memory_edit names the memory it replaces, and makes one")
		}
		if !b.sameOwner(*a) {
			return refuse("a memory_edit keeps the memory's owner")
		}
		if b.sameFact(*a) {
			return refuse("the proposal changes nothing")
		}
	case KindMemoryDrop:
		if b == nil || a != nil || b.ID == nil {
			return refuse("a memory_drop names the memory it drops, and makes none")
		}
	case KindInstructions, KindDescription, KindSkillGrant, KindSkillDrop, KindSkillNew, KindSkillEdit,
		KindServerGrant, KindServerDrop, KindToolsNarrow, KindBuiltinTool, KindToolNote, KindLimits, KindDelegation, KindPattern:
		return refuse("%q is not a kind of memory proposal", kind)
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
			return err
		}
		from.FromRun = run
	}

	var made db.Memory
	switch Kind(row.Kind) {
	case KindMemoryNew:
		draft, err := p.After.Memory.draft()
		if err != nil {
			return err
		}
		if made, err = d.memory.AddIn(ctx, q, row.TeamID, p.After.Memory.Owner(), draft, from); err != nil {
			return mapMemory(err)
		}
	case KindMemoryEdit:
		if err := expectMemory(ctx, q, row.TeamID, *p.Before.Memory); err != nil {
			return err
		}
		draft, err := p.After.Memory.draft()
		if err != nil {
			return err
		}
		if made, err = d.memory.EditIn(ctx, q, row.TeamID, *p.Before.Memory.ID, draft, from); err != nil {
			return mapMemory(err)
		}
	case KindMemoryDrop:
		if err := expectMemory(ctx, q, row.TeamID, *p.Before.Memory); err != nil {
			return err
		}
		return mapMemory(d.memory.DropIn(ctx, q, row.TeamID, *p.Before.Memory.ID, by))
	case KindInstructions, KindDescription, KindSkillGrant, KindSkillDrop, KindSkillNew, KindSkillEdit,
		KindServerGrant, KindServerDrop, KindToolsNarrow, KindBuiltinTool, KindToolNote, KindLimits, KindDelegation, KindPattern:
		return fmt.Errorf("%q is not a kind of memory proposal", row.Kind)
	default:
		return fmt.Errorf("%q is not a kind of memory proposal", row.Kind)
	}

	// The revert needs the memory this made.
	snap := p.After
	snap.CreatedMemory = &made.ID
	raw, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	return q.SetImprovementProposalAfter(ctx, db.SetImprovementProposalAfterParams{ID: row.ID, After: raw})
}

// revertMemory puts back what an applied memory proposal changed, refusing
// when the memory has changed since.
func (d Decider) revertMemory(ctx context.Context, q *db.Queries, p Proposal, by uuid.UUID) error {
	row := p.Row
	switch Kind(row.Kind) {
	case KindMemoryNew:
		if p.After.CreatedMemory == nil {
			return errors.New("an applied memory_new without the memory it made")
		}
		// Refused, as changed, unless the memory it made is still active.
		return mapMemory(d.memory.DropIn(ctx, q, row.TeamID, *p.After.CreatedMemory, by))
	case KindMemoryEdit:
		if p.After.CreatedMemory == nil {
			return errors.New("an applied memory_edit without the memory it made")
		}
		// Restoring the old memory replaces whatever of its chain is active,
		// so only while that is still the memory the edit made.
		if err := memoryStatus(ctx, q, row.TeamID, *p.After.CreatedMemory, memory.Active); err != nil {
			return err
		}
		_, err := d.memory.RestoreIn(ctx, q, row.TeamID, *p.Before.Memory.ID, by)
		return mapMemory(err)
	case KindMemoryDrop:
		// Likewise only while it is still the dropped memory: one a person
		// restored and edited since is theirs.
		if err := memoryStatus(ctx, q, row.TeamID, *p.Before.Memory.ID, memory.Dropped); err != nil {
			return err
		}
		_, err := d.memory.RestoreIn(ctx, q, row.TeamID, *p.Before.Memory.ID, by)
		return mapMemory(err)
	case KindInstructions, KindDescription, KindSkillGrant, KindSkillDrop, KindSkillNew, KindSkillEdit,
		KindServerGrant, KindServerDrop, KindToolsNarrow, KindBuiltinTool, KindToolNote, KindLimits, KindDelegation, KindPattern:
		return fmt.Errorf("%q is not a kind of memory proposal", row.Kind)
	}
	return fmt.Errorf("%q is not a kind of memory proposal", row.Kind)
}

// lockMemoryOwner holds the owner a memory proposal writes to: every write to
// an owner's memories takes this lock first.
func lockMemoryOwner(ctx context.Context, q *db.Queries, teamID uuid.UUID, m MemoryState) error {
	agent, session, user := m.Owner().IDs()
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
