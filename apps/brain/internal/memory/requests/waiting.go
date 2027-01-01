package requests

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Answers is a person answering what was found in their private chats: kept as
// their own memory, shared with the team as a proposal, or declined. Only they
// can: to anyone else, an admin included, a fact is not there.
type Answers struct {
	store memory.Store
	sorts *Sorter
}

// NewAnswers answers found facts in s.
func NewAnswers(s memory.Store) *Answers {
	return &Answers{store: s, sorts: &Sorter{memory: memory.New(s), now: time.Now}}
}

// WithClock is the answers on another clock, for tests.
func (a *Answers) WithClock(now func() time.Time) *Answers {
	c := *a
	c.sorts = a.sorts.WithClock(now)
	return &c
}

// Answered is what became of a fact: a memory of the person's own, a proposal
// waiting for an approver, or, with known, one that was there already.
type Answered struct {
	Scope    memory.Scope
	Memory   *uuid.UUID
	Proposal *uuid.UUID
	Known    bool
}

// errAnswered is a fact that is not waiting for this person.
var errAnswered = &memory.Error{Kind: memory.NotFound, Msg: "that suggestion is gone: it was answered or updated already, or was never yours"}

// Keep keeps a fact waiting for user, in their own words when text is given:
// one about them as their own memory, one for the team or an agent proposed to
// the team's approvers.
func (a *Answers) Keep(ctx context.Context, team, user, id uuid.UUID, text *string) (Answered, error) {
	var out Answered
	err := a.keeping(ctx, team, user, id, func(st settling) (settled, error) {
		out.Scope = st.owner.Scope
		d := asSettled(st.req).draft
		if text != nil {
			d.Text = strings.TrimSpace(*text)
		}
		if err := memory.Screen(d.Text, int(st.set.MaxChars), false); err != nil {
			return settled{}, err
		}
		if d.ValidUntil != nil && d.ValidUntil.Format(time.DateOnly) < st.day {
			return settled{}, &memory.Error{Kind: memory.Conflict, Msg: "it held until " + d.ValidUntil.Format(time.DateOnly) + ", which has passed: decline it"}
		}
		r, err := a.sorts.keepFound(ctx, st, d)
		out.Memory, out.Proposal, out.Known = r.memory, r.proposal, r.status == statusDuplicate
		if r.duplicateOf != nil {
			out.Memory = r.duplicateOf
		}
		return r, err
	})
	if err != nil {
		return Answered{}, err
	}
	return out, nil
}

// Decline turns a fact waiting for user down: it is not suggested again. It
// takes nothing of whose memory it would be, so one for an agent deleted since
// can still be turned down.
func (a *Answers) Decline(ctx context.Context, team, user, id uuid.UUID) error {
	return a.store.InTx(ctx, func(q *db.Queries) error {
		if err := memory.HoldOwner(ctx, q, team, memory.Owner{Scope: memory.User, UserID: user}); err != nil {
			return err
		}
		req, err := holdWaiting(ctx, q, team, user, id)
		if err != nil {
			return err
		}
		r := asSettled(req)
		r.status = statusDeclined
		return q.SettleFoundRequest(ctx, r.foundParams(req))
	})
}

// holdWaiting is a fact waiting for user, held until the transaction ends.
func holdWaiting(ctx context.Context, q *db.Queries, team, user, id uuid.UUID) (db.MemoryRequest, error) {
	req, err := q.LockFoundRequest(ctx, db.LockFoundRequestParams{ID: id, TeamID: team})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !waitsFor(req, team, user)) {
		return db.MemoryRequest{}, errAnswered
	}
	if err != nil {
		return db.MemoryRequest{}, fmt.Errorf("holding the fact: %w", err)
	}
	return req, nil
}

// keeping holds a fact waiting for user, and whose memory it would be, and
// writes what do makes of it. Its locks come in the order a finish takes them:
// the team, the person and their membership, the owner's memories, then the
// fact.
func (a *Answers) keeping(ctx context.Context, team, user, id uuid.UUID, do func(settling) (settled, error)) error {
	return a.store.InTx(ctx, func(q *db.Queries) error {
		if err := memory.HoldOwner(ctx, q, team, memory.Owner{Scope: memory.User, UserID: user}); err != nil {
			return err
		}
		req, err := q.GetMemoryRequest(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !waitsFor(req, team, user)) {
			return errAnswered
		}
		if err != nil {
			return fmt.Errorf("reading the fact: %w", err)
		}
		owner, _, err := ownerOf(req)
		if err != nil {
			return &memory.Error{Kind: memory.Conflict, Msg: err.Error() + ": decline it"}
		}
		if owner.Scope != memory.User {
			if err := memory.HoldOwner(ctx, q, team, owner); err != nil {
				return err
			}
		}
		if req, err = holdWaiting(ctx, q, team, user, id); err != nil {
			return err
		}
		set, err := q.GetMemorySortSettings(ctx, SortSettings(team))
		if err != nil {
			return fmt.Errorf("reading the team's settings: %w", err)
		}
		r, err := do(settling{q: q, req: req, owner: owner, set: set, day: heldDay(a.sorts.now(), set.Timezone)})
		if err != nil {
			return err
		}
		return q.SettleFoundRequest(ctx, r.foundParams(req))
	})
}

func waitsFor(req db.MemoryRequest, team, user uuid.UUID) bool {
	return req.Source == SourceFound && req.Status == statusWaiting && req.TeamID == team && req.UserID != nil && *req.UserID == user
}

// keepFound writes a fact its person said yes to.
func (s *Sorter) keepFound(ctx context.Context, st settling, d memory.Draft) (settled, error) {
	var target *db.Memory
	if st.req.Changes != nil {
		var err error
		if target, err = s.activeOf(ctx, st, *st.req.Changes); err != nil {
			return settled{}, err
		}
	}
	if target == nil {
		active, proposed, err := lists(ctx, st.q, st.req.TeamID, st.owner, st.set, st.day)
		if err != nil {
			return settled{}, err
		}
		for _, m := range active {
			if saysSame(m.Text, d.Text) {
				return settled{status: statusDuplicate, duplicateOf: &m.ID, draft: d}, nil
			}
		}
		for _, p := range proposed {
			if saysSame(p.Text, d.Text) {
				return settled{status: statusDuplicate, reason: waitingReason, proposal: &p.ID, draft: d}, nil
			}
		}
	}
	if st.owner.Scope != memory.User {
		r, err := s.propose(ctx, st, asSettled(st.req).reason, d, target)
		if err == nil && r.status == statusRefused {
			return settled{}, &memory.Error{Kind: memory.Conflict, Msg: r.reason}
		}
		r.draft = d
		return r, err
	}
	from := memory.Origin{By: st.owner.UserID, Source: memory.SourceFound}
	var (
		m   db.Memory
		err error
	)
	if target == nil {
		m, err = s.memory.AddIn(ctx, st.q, st.req.TeamID, st.owner, d, from)
	} else {
		d.Always = target.Always
		m, err = s.memory.EditIn(ctx, st.q, st.req.TeamID, target.ID, d, from)
	}
	if err != nil {
		return settled{}, err
	}
	return settled{status: statusKept, memory: &m.ID, draft: d}, nil
}
