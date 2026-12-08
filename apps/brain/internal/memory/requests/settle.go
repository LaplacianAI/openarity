package requests

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/proposals"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Finish writes what sorting decided, in one transaction holding the
// request: a person's own memory kept, any other proposed, or the request
// marked a duplicate or refused. A request already finished, or held by
// another worker finishing it, is left.
//
// Its locks come in memory's order with the request's row after the
// membership: a person's membership, the request, the owner's memories,
// then a memory's row. A removal deletes the membership before the
// person's requests, so the two meet first on the membership and never
// hold one each of the other's.
func (s *Sorter) Finish(ctx context.Context, id uuid.UUID, o Outcome) error {
	if o.Done {
		return nil
	}
	return s.store.InTx(ctx, func(q *db.Queries) error {
		if err := holdMember(ctx, q, id); err != nil {
			return err
		}
		req, err := q.ClaimMemoryRequest(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("holding the memory request: %w", err)
		}
		done, err := s.finish(ctx, q, req, o)
		if err != nil {
			return err
		}
		return q.FinishMemoryRequest(ctx, done)
	})
}

// holdMember takes a person's own request's membership, before its row. A
// request's team, scope and person never change, so the membership read
// here is the one settle checks. One gone, or a request gone, is left to
// the claim and settle that follow.
func holdMember(ctx context.Context, q *db.Queries, id uuid.UUID) error {
	req, err := q.GetMemoryRequest(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading the memory request: %w", err)
	}
	if memory.Scope(req.Scope) != memory.User || req.UserID == nil {
		return nil
	}
	_, err = q.ShareTeamMember(ctx, db.ShareTeamMemberParams{TeamID: req.TeamID, UserID: *req.UserID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("holding the person's membership: %w", err)
	}
	return nil
}

func (s *Sorter) finish(ctx context.Context, q *db.Queries, req db.MemoryRequest, o Outcome) (db.FinishMemoryRequestParams, error) {
	r, err := s.settle(ctx, q, req, o)
	return r.params(req.ID), err
}

// settled is how a request finished.
type settled struct {
	status                        string
	reason                        string
	memory, proposal, duplicateOf *uuid.UUID
}

func refusal(reason string) settled { return settled{status: statusRefused, reason: reason} }

func (r settled) params(id uuid.UUID) db.FinishMemoryRequestParams {
	p := db.FinishMemoryRequestParams{ID: id, Status: r.status, MemoryID: r.memory, ProposalID: r.proposal, DuplicateOf: r.duplicateOf}
	if r.reason != "" {
		p.Reason = &r.reason
	}
	return p
}

// settling is a request being finished: the transaction holding it, whose
// memory it asks for, and the team's settings as they are now.
type settling struct {
	q     *db.Queries
	req   db.MemoryRequest
	owner memory.Owner
	set   db.GetMemorySortSettingsRow
}

func (s *Sorter) settle(ctx context.Context, q *db.Queries, req db.MemoryRequest, o Outcome) (settled, error) {
	if o.Refused != "" {
		return refusal(o.Refused), nil
	}
	set, err := q.GetMemorySortSettings(ctx, sortSettings(req.TeamID))
	if err != nil {
		return settled{}, fmt.Errorf("reading the team's settings: %w", err)
	}
	if !set.Memory {
		return refusal("memory is off for this team"), nil
	}
	owner, _, err := ownerOf(req)
	if err != nil {
		return refusal(err.Error()), nil
	}
	// Everything below reads the owner's memories, and those waiting, under
	// the owner's locks, as writing one does: requests finished at once see
	// each other's.
	if err := memory.HoldOwner(ctx, q, req.TeamID, owner); err != nil {
		if memory.KindOf(err) == memory.NotFound {
			return refusal(memory.MayNotKeep), nil
		}
		return settled{}, err
	}
	st := settling{q: q, req: req, owner: owner, set: set}

	if o.Relation == relationDuplicate {
		same, err := s.repeats(ctx, st, o)
		if err != nil || same.status != "" {
			return same, err
		}
		// What it repeats is gone since: it is new, in the model's words or,
		// with none, the request's own.
		if o.Text == "" {
			o.Text = req.Text
		}
		o.Relation, o.Target, o.Waiting = relationNew, nil, false
	}
	drop := req.Text == "" && o.Text == "" && o.Relation == relationCorrects
	// The model wrote the text kept: it meets the rules the request met.
	if why := screen(o.Text, int(set.MaxChars), drop); why != "" {
		return refusal(why), nil
	}
	until, err := s.until(o.ValidUntil, set.Timezone)
	if err != nil {
		return refusal(err.Error()), nil
	}
	target, why, err := s.target(ctx, st, o)
	if err != nil || why != "" {
		return refusal(why), err
	}

	draft := memory.Draft{Text: o.Text, Always: req.Always, ValidUntil: until}
	if owner.Scope == memory.User {
		if may, err := s.mayKeep(ctx, st); err != nil || !may {
			return refusal(memory.MayNotKeep), err
		}
	}
	if target == nil {
		if same, err := s.same(ctx, st, draft); err != nil || same.status != "" {
			return same, err
		}
	}
	if owner.Scope == memory.User {
		return s.keep(ctx, st, draft, target)
	}
	return s.propose(ctx, st, o.Reason, draft, target)
}

const waitingReason = "the same is waiting for approval"

// repeats is a duplicate settled, while what it repeats is still there and
// the same fact: a memory still active, the owner's and not ended, or a
// proposal still waiting, with the request's always and last day. Gone or
// different, it settles nothing, and the request is taken as new.
func (s *Sorter) repeats(ctx context.Context, st settling, o Outcome) (settled, error) {
	if o.Target == nil {
		return settled{}, nil
	}
	asked := fact{always: st.req.Always, until: o.ValidUntil}
	if o.Waiting {
		waiting, err := s.waiting(ctx, st.q, st.req.TeamID, st.owner, st.set)
		if err != nil {
			return settled{}, err
		}
		for _, r := range waiting {
			if r.ID == *o.Target && (fact{always: r.Always, until: r.ValidUntil}).flagsMatch(asked) {
				return settled{status: statusDuplicate, reason: waitingReason, proposal: o.Target}, nil
			}
		}
		return settled{}, nil
	}
	m, err := s.activeOf(ctx, st, *o.Target)
	if err != nil || m == nil {
		return settled{}, err
	}
	until := ""
	if m.ValidUntil.Valid {
		until = m.ValidUntil.Time.Format(time.DateOnly)
	}
	ended := until != "" && until < s.today(st.set.Timezone).Time.Format(time.DateOnly)
	if ended || !(fact{always: m.Always, until: until}).flagsMatch(asked) {
		return settled{}, nil
	}
	return settled{status: statusDuplicate, duplicateOf: o.Target}, nil
}

// activeOf is the memory id names while it is active and the owner's; nil
// when it is gone, replaced, or another owner's.
func (s *Sorter) activeOf(ctx context.Context, st settling, id uuid.UUID) (*db.Memory, error) {
	m, err := st.q.GetMemory(ctx, db.GetMemoryParams{TeamID: st.req.TeamID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading memory %s: %w", id, err)
	}
	if m.Status != memory.Active || memory.OwnerOf(m) != st.owner {
		return nil, nil
	}
	return &m, nil
}

// ownerLists reads an owner's memories; the store does, and a transaction.
type ownerLists interface {
	ListOwnerActiveMemories(ctx context.Context, arg db.ListOwnerActiveMemoriesParams) ([]db.ListOwnerActiveMemoriesRow, error)
	ListOwnerWaitingMemories(ctx context.Context, arg db.ListOwnerWaitingMemoriesParams) ([]db.ListOwnerWaitingMemoriesRow, error)
}

// lists is an owner's memories that hold today, newest first, and those
// proposed for it and waiting for approval.
func (s *Sorter) lists(ctx context.Context, r ownerLists, team uuid.UUID, owner memory.Owner, set db.GetMemorySortSettingsRow) ([]db.ListOwnerActiveMemoriesRow, []db.ListOwnerWaitingMemoriesRow, error) {
	active, err := s.active(ctx, r, team, owner, set)
	if err != nil {
		return nil, nil, err
	}
	waiting, err := s.waiting(ctx, r, team, owner, set)
	return active, waiting, err
}

// active is an owner's memories that hold today, newest first.
func (s *Sorter) active(ctx context.Context, r ownerLists, team uuid.UUID, owner memory.Owner, set db.GetMemorySortSettingsRow) ([]db.ListOwnerActiveMemoriesRow, error) {
	agentID, sessionID, userID := owner.IDs()
	rows, err := r.ListOwnerActiveMemories(ctx, db.ListOwnerActiveMemoriesParams{
		TeamID: team, Scope: string(owner.Scope), AgentID: agentID, SessionID: sessionID, UserID: userID,
		Today: s.today(set.Timezone), PageSize: set.MaxPerOwner,
	})
	if err != nil {
		return nil, fmt.Errorf("reading the owner's memories: %w", err)
	}
	return rows, nil
}

// waiting is the new memories proposed for an owner, waiting for approval,
// that would hold today, newest first. A person's own memory is kept, never
// proposed, so none waits for one.
func (s *Sorter) waiting(ctx context.Context, r ownerLists, team uuid.UUID, owner memory.Owner, set db.GetMemorySortSettingsRow) ([]db.ListOwnerWaitingMemoriesRow, error) {
	if owner.Scope == memory.User {
		return nil, nil
	}
	agentID, sessionID, _ := owner.IDs()
	rows, err := r.ListOwnerWaitingMemories(ctx, db.ListOwnerWaitingMemoriesParams{
		TeamID: team, Scope: string(owner.Scope), AgentID: agentID, SessionID: sessionID,
		Today: s.today(set.Timezone), PageSize: set.MaxPerOwner,
	})
	if err != nil {
		return nil, fmt.Errorf("reading the owner's memories waiting for approval: %w", err)
	}
	return rows, nil
}

// today is the day a memory's last day is held to while it is sorted: the
// team's, or UTC's, which memories are read by, whichever is later. A last
// day before it has passed.
func (s *Sorter) today(zoneName string) pgtype.Date {
	now := s.now()
	day := now.In(zone(zoneName)).Format(time.DateOnly)
	if utc := now.UTC().Format(time.DateOnly); utc > day {
		day = utc
	}
	t, _ := time.Parse(time.DateOnly, day)
	return pgtype.Date{Time: t, Valid: true}
}

// same is a new memory settled as a duplicate of one that says the same
// already: one that holds today, or one waiting for approval. Read under the
// owner's lock, it catches what was kept, approved or proposed since the
// request was sorted, by another request for the same fact as well.
func (s *Sorter) same(ctx context.Context, st settling, d memory.Draft) (settled, error) {
	draft := fact{text: d.Text, always: d.Always}
	if d.ValidUntil != nil {
		draft.until = d.ValidUntil.Format(time.DateOnly)
	}
	active, waiting, err := s.lists(ctx, st.q, st.req.TeamID, st.owner, st.set)
	if err != nil {
		return settled{}, err
	}
	for _, m := range active {
		if (fact{text: m.Text, always: m.Always, until: m.ValidUntil}).same(draft) {
			id := m.ID
			return settled{status: statusDuplicate, duplicateOf: &id}, nil
		}
	}
	for _, w := range waiting {
		if (fact{text: w.Text, always: w.Always, until: w.ValidUntil}).same(draft) {
			id := w.ID
			return settled{status: statusDuplicate, reason: waitingReason, proposal: &id}, nil
		}
	}
	return settled{}, nil
}

// fact is what makes two memories say the same: their text, whether every
// prompt carries them, and their last day ("" for none).
type fact struct {
	text   string
	always bool
	until  string
}

// same is the same text but for case and spacing, with the same flags.
func (f fact) same(o fact) bool {
	return f.flagsMatch(o) && strings.EqualFold(oneLine(f.text), oneLine(o.text))
}

func (f fact) flagsMatch(o fact) bool { return f.always == o.always && f.until == o.until }

// target is the memory the outcome replaces or corrects, read again now: one
// gone, replaced or another owner's since it was asked is refused.
func (s *Sorter) target(ctx context.Context, st settling, o Outcome) (*db.Memory, string, error) {
	if o.Target == nil {
		return nil, "", nil
	}
	m, err := s.activeOf(ctx, st, *o.Target)
	if err != nil {
		return nil, "", fmt.Errorf("reading the memory it %s: %w", o.Relation, err)
	}
	if m == nil {
		return nil, "the memory it " + o.Relation + " changed since it was asked", nil
	}
	return m, "", nil
}

// until reads the date a fact ends, refusing one passed already: in the
// team's zone, or in UTC, which memories are read by, whichever is later.
func (s *Sorter) until(day, zoneName string) (*time.Time, error) {
	if day == "" {
		return nil, nil
	}
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return nil, fmt.Errorf("its end date %q is not a date", day)
	}
	if day < s.today(zoneName).Time.Format(time.DateOnly) {
		return nil, fmt.Errorf("its end date %s has passed", day)
	}
	return &t, nil
}

// mayKeep is whether the person who asked may keep a memory of their own,
// as they may write one by hand: a guest, or someone who has left, may not.
func (s *Sorter) mayKeep(ctx context.Context, st settling) (bool, error) {
	may, err := st.q.MemberMay(ctx, db.MemberMayParams{TeamID: st.req.TeamID, UserID: st.owner.UserID, Action: memory.WriteAction})
	if err != nil {
		return false, fmt.Errorf("checking the person may keep a memory: %w", err)
	}
	return may, nil
}

// keep writes a person's own memory, which they asked for themselves: a new
// one, one replacing another, or one deleted that was wrong.
func (s *Sorter) keep(ctx context.Context, st settling, d memory.Draft, target *db.Memory) (settled, error) {
	req, owner := st.req, st.owner
	from := memory.Origin{By: owner.UserID, Source: memory.SourceRun, FromRun: req.RunID}
	var (
		m   db.Memory
		err error
	)
	switch {
	case target == nil:
		m, err = s.memory.AddIn(ctx, st.q, req.TeamID, owner, d, from)
	case d.Text == "":
		n, err := st.q.DeleteUserMemory(ctx, db.DeleteUserMemoryParams{TeamID: req.TeamID, ID: target.ID, UserID: &owner.UserID})
		if err != nil {
			return settled{}, fmt.Errorf("deleting the memory it corrects: %w", err)
		}
		if n == 0 {
			return refusal("the memory it corrects changed since it was asked"), nil
		}
		return settled{status: statusKept, reason: "the memory it corrects was deleted"}, nil
	default:
		m, err = s.memory.EditIn(ctx, st.q, req.TeamID, target.ID, d, from)
	}
	if memory.KindOf(err) != 0 {
		return refusal(err.Error()), nil
	}
	if err != nil {
		return settled{}, err
	}
	return settled{status: statusKept, memory: &m.ID}, nil
}

// propose puts any other memory in the Improvements queue: a new one, an
// edit of the memory it replaces or corrects, or a drop of one that was
// wrong with nothing true to keep.
func (s *Sorter) propose(ctx context.Context, st settling, why string, d memory.Draft, target *db.Memory) (settled, error) {
	req := st.req
	next := &proposals.MemoryState{Scope: string(st.owner.Scope), Text: d.Text, Always: d.Always}
	next.AgentID, next.SessionID, _ = st.owner.IDs()
	if d.ValidUntil != nil {
		day := d.ValidUntil.Format(time.DateOnly)
		next.ValidUntil = &day
	}

	n := proposals.Proposed{
		TeamID: req.TeamID, Why: orSaid(why, "A run asked to remember this."),
		Hypothesis: "Runs that reach this memory know it without being told again.",
		Outsider:   req.Outsider, MemoryRequestID: &req.ID,
	}
	if req.RunID != nil {
		n.RunIDs = []uuid.UUID{*req.RunID}
	}
	switch {
	case target == nil:
		n.Kind, n.After = proposals.KindMemoryNew, proposals.Snapshot{Memory: next}
	case d.Text == "":
		before := proposals.MemoryNow(*target)
		n.Kind, n.Before = proposals.KindMemoryDrop, proposals.Snapshot{Memory: &before}
	default:
		before := proposals.MemoryNow(*target)
		n.Kind, n.Before, n.After = proposals.KindMemoryEdit, proposals.Snapshot{Memory: &before}, proposals.Snapshot{Memory: next}
	}
	p, err := proposals.Create(ctx, st.q, n)
	if proposals.Refused(err) {
		return refusal(err.Error()), nil
	}
	if err != nil {
		return settled{}, fmt.Errorf("proposing the memory: %w", err)
	}
	return settled{status: statusProposed, proposal: &p.ID}, nil
}
