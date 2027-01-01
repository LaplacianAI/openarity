package requests

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/proposals"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/holds"
)

// Finish writes what sorting decided, in one transaction holding the
// request: a person's own memory and what is known of someone in a chat kept,
// any other proposed, or the request marked a duplicate or refused. A request already finished, or held by
// another worker finishing it, is left.
//
// Its locks come in memory's order with the request's row after the
// membership: the team, the person, their membership (as a memory write
// takes them, in the order of store/members.go), the request, the owner's
// memories, then a memory's row. A removal or a bind locks the person
// before their membership, so the two meet first on the person and never
// hold one each of the other's.
func (s *Sorter) Finish(ctx context.Context, id uuid.UUID, o Outcome) error {
	_, err := s.finish(ctx, id, o)
	return err
}

// finish is Finish, and whether it was this call that finished the request.
// A request a sender's bind moved to another person between reading it and
// holding it is held again, for whoever it names now.
func (s *Sorter) finish(ctx context.Context, id uuid.UUID, o Outcome) (bool, error) {
	if o.Done {
		return false, nil
	}
	// The first try, then once more for each bind that moved the request
	// between its read and its claim, as for a run's user.
	for range holds.Tries {
		finished, err := s.finishOnce(ctx, id, o)
		if !errors.Is(err, errAskerMoved) {
			return finished, err
		}
	}
	return false, fmt.Errorf("memory request %s kept moving to another person while it was held: %w", id, errAskerMoved)
}

// errAskerMoved is a request claimed naming someone other than the person
// held for it: the transaction is rolled back and tried again.
var errAskerMoved = errors.New("the memory request moved to another person")

// afterAskerRead, when set, runs between a finish reading its request and
// holding the request's person: a test lands a bind there.
var afterAskerRead func()

func (s *Sorter) finishOnce(ctx context.Context, id uuid.UUID, o Outcome) (bool, error) {
	var finished bool
	err := s.store.InTx(ctx, func(q *db.Queries) error {
		if o.SaidBy != nil {
			there, err := holdSpeaker(ctx, q, id, *o.SaidBy)
			if err != nil {
				return err
			}
			if !there {
				o = refused("who said it is gone")
			}
		}
		held, err := holdAskersMembership(ctx, q, id)
		if err != nil {
			return err
		}
		req, err := q.ClaimMemoryRequest(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("holding the memory request: %w", err)
		}
		if namesAsker(req) && (held == nil || *held != *req.UserID) {
			return errAskerMoved
		}
		r, err := s.settle(ctx, q, req, o)
		if err != nil {
			return err
		}
		if req.Source == SourceFound {
			err = q.SettleFoundRequest(ctx, r.foundParams(req))
		} else {
			err = q.FinishMemoryRequest(ctx, r.params(req.ID))
		}
		if err != nil {
			return err
		}
		finished = true
		return nil
	})
	// finished is set as the transaction's last step, before it commits: a
	// failed commit leaves it true, so it counts only with no error.
	return finished && err == nil, err
}

// holdSpeaker holds who said what is kept, before anything that names them is
// written, in the order store/members.go takes a team and its people; false
// when they are gone.
func holdSpeaker(ctx context.Context, q *db.Queries, id, speaker uuid.UUID) (bool, error) {
	req, err := q.GetMemoryRequest(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil // The claim finds it gone.
	}
	if err != nil {
		return false, fmt.Errorf("reading the memory request: %w", err)
	}
	if err := q.KeyShareTeam(ctx, req.TeamID); err != nil {
		return false, fmt.Errorf("holding the team: %w", err)
	}
	_, err = q.KeyShareUser(ctx, speaker)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("holding who said it: %w", err)
	}
	return true, nil
}

// holdAskersMembership takes the team, the person a request is for and
// their membership, when it is for their own memory, or who in a chat it is
// about, before the request's row: the order memory.ownerIn takes them in, users before the rows that
// name them. It returns the person held, if any. A request's team and scope
// never change, but its person does when a sender's bind carries them to
// another user (store.CarryUser): read before the request is held, it may
// name someone else by the claim, which the caller checks. A person gone, a
// membership gone, or a request gone is left to the claim and settle that
// follow.
func holdAskersMembership(ctx context.Context, q *db.Queries, id uuid.UUID) (*uuid.UUID, error) {
	req, err := q.GetMemoryRequest(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the memory request: %w", err)
	}
	if afterAskerRead != nil {
		afterAskerRead()
	}
	if memory.Scope(req.Scope) == memory.About {
		// Held before the request's row, as deleting them takes the two.
		_, err := q.HoldChatPerson(ctx, db.HoldChatPersonParams{ID: *req.PersonID, TeamID: req.TeamID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("holding who the request is about: %w", err)
		}
		return nil, nil
	}
	if !namesAsker(req) {
		return nil, nil
	}
	if err := q.KeyShareTeam(ctx, req.TeamID); err != nil {
		return nil, fmt.Errorf("holding the team: %w", err)
	}
	_, err = q.KeyShareUser(ctx, *req.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("holding the person: %w", err)
	}
	_, err = q.ShareTeamMember(ctx, db.ShareTeamMemberParams{TeamID: req.TeamID, UserID: *req.UserID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("holding the person's membership: %w", err)
	}
	return req.UserID, nil
}

// namesAsker is a request its person's to forget: for their own memory, or
// found in their private chat, whosever memory it would be.
func namesAsker(req db.MemoryRequest) bool {
	return req.UserID != nil && (memory.Scope(req.Scope) == memory.User || req.Source == SourceFound)
}

// settled is how a request finished.
type settled struct {
	status                        string
	reason                        string
	memory, proposal, duplicateOf *uuid.UUID
	// A found fact's alone: how it reads now and until when, the memory it
	// would replace, the one found before that it repeats, and outsider.
	draft           memory.Draft
	changes, sameAs *uuid.UUID
	// outsider is that what it took the place of came from a chat with an
	// outsider in it, whoever spoke in its own.
	outsider bool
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
// memory it asks for, the team's settings as they are now, and the day a
// memory is held to, read once.
type settling struct {
	q     *db.Queries
	req   db.MemoryRequest
	owner memory.Owner
	set   db.GetMemorySortSettingsRow
	day   string
}

func (s *Sorter) settle(ctx context.Context, q *db.Queries, req db.MemoryRequest, o Outcome) (settled, error) {
	if o.Refused != "" {
		return refusal(o.Refused), nil
	}
	set, err := q.GetMemorySortSettings(ctx, SortSettings(req.TeamID))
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
		// HoldOwner is NotFound only for a person's own memory, when they
		// are no longer in the team, and for someone in a chat deleted since.
		if memory.KindOf(err) == memory.NotFound {
			if owner.Scope == memory.About {
				return refusal(personGone), nil
			}
			return refusal(memory.MayNotKeep), nil
		}
		return settled{}, err
	}
	st := settling{q: q, req: req, owner: owner, set: set, day: heldDay(s.now(), set.Timezone)}
	if req.Source == SourceFound {
		return s.settleFound(ctx, st, o)
	}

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
	if why := screen(owner.Scope, o.Text, int(set.MaxChars), drop); why != "" {
		return refusal(why), nil
	}
	until, err := ends(o.ValidUntil, st.day)
	if err != nil {
		return refusal(err.Error()), nil
	}
	target, why, err := s.target(ctx, st, o)
	if err != nil {
		return settled{}, err
	}
	if why != "" {
		return refusal(why), nil
	}

	draft := memory.Draft{Text: o.Text, Always: req.Always, ValidUntil: until}
	switch why, err := mayAsk(ctx, st.q, req); {
	case err != nil:
		return settled{}, err
	case why != "":
		return refusal(why), nil
	}
	by := req.UserID
	if owner.Scope == memory.About {
		by = o.SaidBy
		if why, err := mayTell(ctx, st, by, target); err != nil || why != "" {
			return refusal(why), err
		}
	}
	if target == nil {
		if same, err := s.same(ctx, st, draft); err != nil || same.status != "" {
			return same, err
		}
	}
	if keepsUnasked(owner.Scope) {
		return s.keep(ctx, st, draft, target, *by)
	}
	return s.propose(ctx, st, o.Reason, draft, target)
}

// mayTell is why what by said of someone may not be kept, or "": they may
// speak only of themselves, or it changes what is not theirs to: a line a
// person wrote, or, for one who speaks only of themselves, one someone else said.
func mayTell(ctx context.Context, st settling, by *uuid.UUID, target *db.Memory) (string, error) {
	if by == nil {
		return "nobody in the conversation said it", nil
	}
	p, found, err := personOf(ctx, st.q, st.req)
	if err != nil {
		return "", err
	}
	if !found {
		return personGone, nil
	}
	may, err := maySay(ctx, st.q, st.req, *by, p)
	if err != nil {
		return "", err
	}
	if !may {
		return memory.OnlyOfThemselves, nil
	}
	if target == nil {
		return "", nil
	}
	if target.Source == memory.SourcePerson {
		return "a person wrote what it changes, so that stays", nil
	}
	ofAnyone, err := memory.MaySay(ctx, st.q, st.req.TeamID, *by, nil)
	if err != nil {
		return "", err
	}
	if !ofAnyone && (target.CreatedBy == nil || *target.CreatedBy != *by) {
		return "someone else said what it changes, and this person may change only what they said", nil
	}
	return "", nil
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
		waiting, err := waitingOn(ctx, st.q, st.req.TeamID, st.owner, st.set, st.day)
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
	ended := until != "" && until < st.day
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

// same is a new memory settled as a duplicate of one that says the same
// already: one that holds today, or one waiting for approval. Read under the
// owner's lock, it catches what was kept, approved or proposed since the
// request was sorted, by another request for the same fact as well.
func (s *Sorter) same(ctx context.Context, st settling, d memory.Draft) (settled, error) {
	draft := fact{text: d.Text, always: d.Always}
	if d.ValidUntil != nil {
		draft.until = d.ValidUntil.Format(time.DateOnly)
	}
	active, waiting, err := lists(ctx, st.q, st.req.TeamID, st.owner, st.set, st.day)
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

// ends reads the date a fact ends, refusing one before held: the day
// heldDay gives, the team's or UTC's, whichever is later.
func ends(day, held string) (*time.Time, error) {
	if day == "" {
		return nil, nil
	}
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return nil, fmt.Errorf("its end date %q is not a date", day)
	}
	if day < held {
		return nil, fmt.Errorf("its end date %s has passed", day)
	}
	return &t, nil
}

// keep writes a person's own memory, which they asked for themselves, or what
// one said of someone in the chat: a new one, one replacing another, or one
// that was wrong, deleted when it is the person's own and dropped when not. by
// is who said it.
func (s *Sorter) keep(ctx context.Context, st settling, d memory.Draft, target *db.Memory, by uuid.UUID) (settled, error) {
	req, owner := st.req, st.owner
	from := memory.Origin{By: by, Source: memory.SourceRun, FromRun: req.RunID, OfSelf: ofSelf(req, by)}
	var (
		m   db.Memory
		err error
	)
	switch {
	case target == nil:
		m, err = s.memory.AddIn(ctx, st.q, req.TeamID, owner, d, from)
	case d.Text == "" && owner.Scope == memory.About:
		if err := s.memory.DropIn(ctx, st.q, req.TeamID, target.ID, by); err != nil {
			return settled{}, fmt.Errorf("dropping the memory it corrects: %w", err)
		}
		return settled{status: statusKept, reason: "the memory it corrects was dropped"}, nil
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

// unsaidWhy is why a memory is proposed when the model gave no reason.
func unsaidWhy(req db.MemoryRequest) string {
	if req.Source == SourceFound {
		return "It came up in a conversation."
	}
	return "A run asked to remember this."
}

// memoryExpects is every memory proposal's expectation. The dashboard leaves this
// sentence out of the card, matching it word for word (MEMORY_EXPECTS in its
// lib/improvements.ts), so a change here changes it there too.
const memoryExpects = "Runs that reach this memory know it without being told again."

// propose puts any other memory in the Improvements queue: a new one, an
// edit of the memory it replaces or corrects, or a drop of one that was
// wrong with nothing true to keep.
func (s *Sorter) propose(ctx context.Context, st settling, why string, d memory.Draft, target *db.Memory) (settled, error) {
	req := st.req
	next := &proposals.MemoryState{Scope: string(st.owner.Scope), Text: d.Text, Always: d.Always}
	ids := st.owner.IDs()
	next.AgentID, next.SessionID = ids.Agent, ids.Session
	if d.ValidUntil != nil {
		day := d.ValidUntil.Format(time.DateOnly)
		next.ValidUntil = &day
	}

	n := proposals.Proposed{
		TeamID: req.TeamID, Why: orSaid(why, unsaidWhy(req)),
		Hypothesis: memoryExpects,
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
