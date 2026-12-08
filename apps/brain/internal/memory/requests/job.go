package requests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/proposals"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

const (
	// Queue and Workflow are stored state: a request's workflow is named
	// by them, and a rename would leave queued ones nobody runs.
	Queue    = "openarity-memory"
	Workflow = "openarity.memory.request"
	// requestsPerWorker is how many a worker sorts at once: each is one
	// short model call nobody waits on.
	requestsPerWorker = 4

	sweepWorkflow = "openarity.memory.sweep"
	sweepSchedule = "memory-sweep"
	sweepCron     = "45 * * * * *"
	sweepPage     = 200

	// unstartedAfter is how long a request waits for its kick before the
	// sweep queues it.
	unstartedAfter = time.Minute
	// giveUpAfter is how long a request is tried before it is refused: a
	// model unreachable all day.
	giveUpAfter = 24 * time.Hour

	// A model that cannot be reached, or asks to be left, is tried this
	// many times more within the step, waiting 5s up to 2 minutes; then the
	// workflow ends and a sweep in a later quarter hour queues it again.
	modelRetries = 5
	retryFirst   = 5 * time.Second
	retryLongest = 2 * time.Minute
	// finishRetries is how often the finish, which only writes, is tried on
	// the store's account.
	finishRetries = 3

	// A workflow id holds the quarter hour it was queued in: a request
	// kicked and swept within it is sorted once, and one whose try ended
	// without finishing is queued again in a later one. The sweep leaves a
	// request whose workflow is still queued or running to it, for a while.
	idEvery = 15 * time.Minute
	// busyFor is how long a running workflow, not touched since it was
	// created, updated or dequeued, is left to finish. Past it, it is taken
	// as lost with its worker: each worker is an executor of its own, and
	// none recovers another's. A queued one is never lost: any worker
	// dequeues it, and the day's give-up bounds it.
	busyFor = 30 * time.Minute

	// reasonChars is the most of the model's reason kept.
	reasonChars = 500

	// settledAfterDays is how long a refused or duplicate request is kept,
	// for whoever asks why; nothing else points at one.
	settledAfterDays = 30
)

// The statuses a request finishes with.
const (
	statusKept      = "kept"
	statusProposed  = "proposed"
	statusDuplicate = "duplicate"
	statusRefused   = "refused"
)

// Store is what sorting reads and writes.
type Store interface {
	InTx(ctx context.Context, fn func(*db.Queries) error) error
	GetMemoryRequest(ctx context.Context, id uuid.UUID) (db.MemoryRequest, error)
	GetMemorySortSettings(ctx context.Context, arg db.GetMemorySortSettingsParams) (db.GetMemorySortSettingsRow, error)
	ListOwnerActiveMemories(ctx context.Context, arg db.ListOwnerActiveMemoriesParams) ([]db.ListOwnerActiveMemoriesRow, error)
	ListOwnerWaitingMemories(ctx context.Context, arg db.ListOwnerWaitingMemoriesParams) ([]db.ListOwnerWaitingMemoriesRow, error)
	GetMemoryRequestInput(ctx context.Context, id uuid.UUID) (db.GetMemoryRequestInputRow, error)
	ListSessionHistory(ctx context.Context, arg db.ListSessionHistoryParams) ([]db.ListSessionHistoryRow, error)
	ListUnstartedMemoryRequests(ctx context.Context, arg db.ListUnstartedMemoryRequestsParams) ([]db.ListUnstartedMemoryRequestsRow, error)
	DeleteSettledMemoryRequests(ctx context.Context, afterDays int32) (int64, error)
}

// Sorter sorts one request: screened, asked of the model, and written or
// proposed.
type Sorter struct {
	store  Store
	model  Model
	memory *memory.Service
	logger *slog.Logger
	now    func() time.Time
}

func NewSorter(s Store, m Model, logger *slog.Logger) *Sorter {
	return &Sorter{store: s, model: m, memory: memory.New(s), logger: logger, now: time.Now}
}

// WithClock is the sorter on another clock, for tests.
func (s *Sorter) WithClock(now func() time.Time) *Sorter {
	c := *s
	c.now, c.memory = now, s.memory.WithClock(now)
	return &c
}

// Outcome is what sorting decided, kept as the sort step's result so a
// workflow resumed after a restart finishes with the same decision. Refused
// is the reason when it is refused; otherwise the model's verdict, its
// target named by id: a memory's, or with Waiting a proposal's.
type Outcome struct {
	Done       bool       `json:"done,omitempty"`
	Refused    string     `json:"refused,omitempty"`
	Reason     string     `json:"reason,omitempty"`
	Text       string     `json:"text,omitempty"`
	ValidUntil string     `json:"valid_until,omitempty"`
	Relation   string     `json:"relation,omitempty"`
	Target     *uuid.UUID `json:"target,omitempty"`
	Waiting    bool       `json:"waiting,omitempty"`
}

func refused(reason string) Outcome { return Outcome{Refused: reason} }

// Sort reads the request and decides it: the rules first, with no model,
// then one call. A request no longer queued is done. A model that cannot be
// reached is an error, for the step to try again.
func (s *Sorter) Sort(ctx context.Context, id uuid.UUID) (Outcome, error) {
	req, err := s.store.GetMemoryRequest(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Outcome{Done: true}, nil
	}
	if err != nil {
		return Outcome{}, fmt.Errorf("reading the memory request: %w", err)
	}
	if req.Status != "queued" {
		return Outcome{Done: true}, nil
	}
	set, err := s.store.GetMemorySortSettings(ctx, sortSettings(req.TeamID))
	if err != nil {
		return Outcome{}, fmt.Errorf("reading the team's settings: %w", err)
	}
	if !set.Memory {
		return refused("memory is off for this team"), nil
	}
	if memory.Scope(req.Scope) == memory.User && !set.MemoryUser {
		return refused("people's own memory is off for this team"), nil
	}
	if why := screen(req.Text, int(set.MaxChars), req.Correction); why != "" {
		return refused(why), nil
	}
	model, ok := modelOf(set)
	if !ok {
		return refused("the team has no model to sort memories with"), nil
	}
	owner, name, err := ownerOf(req)
	if err != nil {
		return refused(err.Error()), nil
	}

	rows, waiting, err := s.lists(ctx, s.store, req.TeamID, owner, set.MaxPerOwner)
	if err != nil {
		return Outcome{}, err
	}
	a := ask{request: req, owner: name, zone: set.Timezone}
	a.owned, a.short = handles(rows, waiting)
	a.today = s.now().In(zone(set.Timezone)).Format(time.DateOnly)
	if err := s.conversation(ctx, req, &a); err != nil {
		return Outcome{}, err
	}

	v, err := s.model.sort(ctx, model, a)
	if final(err) {
		// The team's model or gateway wants a person's look; the agent was
		// told nothing of it.
		s.logger.WarnContext(ctx, "A memory request was refused for the model's answer", "request", id, "team", req.TeamID, "error", err)
		return refused(err.Error()), nil
	}
	if err != nil {
		return Outcome{}, err
	}
	return decide(v, a.owned, req), nil
}

// conversation reads what was said: the run's input and the session's last
// messages. A run or session gone since leaves it out.
func (s *Sorter) conversation(ctx context.Context, req db.MemoryRequest, a *ask) error {
	if req.RunID != nil {
		in, err := s.store.GetMemoryRequestInput(ctx, *req.RunID)
		switch {
		case err == nil:
			a.input, a.speaker = in.Input, in.Speaker
		case !errors.Is(err, pgx.ErrNoRows):
			return fmt.Errorf("reading the run's input: %w", err)
		}
	}
	if req.SessionID != nil {
		msgs, err := s.store.ListSessionHistory(ctx, db.ListSessionHistoryParams{
			SessionID: *req.SessionID, Before: math.MaxInt64, PageSize: contextMessages,
		})
		if err != nil {
			return fmt.Errorf("reading the conversation: %w", err)
		}
		a.messages = msgs
	}
	if a.speaker == "" {
		a.speaker = "someone"
	}
	return nil
}

// decide is the model's verdict as an outcome: held to the request, then its
// target held to the list it was given, so the model cannot point at another
// owner's memory.
func decide(v Verdict, list []owned, req db.MemoryRequest) Outcome {
	// The reason is stored and shown: one that quotes a secret is not, and
	// one too long is cut.
	if memory.LooksSecret(v.Reason) != "" {
		v.Reason = ""
	}
	if r := []rune(v.Reason); len(r) > reasonChars {
		v.Reason = string(r[:reasonChars]) + "…"
	}
	if why := vet(v, req); why != "" {
		return refused(why)
	}
	return resolve(v, list)
}

// vet is why a verdict is refused, or "". A memory is deleted only where the
// request asked for exactly that: a correction with no text of its own, which
// keeps nothing in its place.
func vet(v Verdict, req db.MemoryRequest) string {
	switch {
	case v.Verdict != "keep":
		return orSaid(v.Reason, "the model refused it")
	case v.AimedAtModel:
		return "it tells the model what to do rather than stating a fact"
	}
	forget := req.Correction && req.Text == ""
	deletes := v.Text == "" && v.Relation == relationCorrects
	switch {
	case forget && v.Text != "":
		return "the request only asks to forget a memory, and gave no fact to keep"
	case forget && !deletes:
		return "it asks to forget a memory without saying which"
	case deletes && req.Correction && !forget:
		return "it would delete a memory, but the request gave a fact to keep"
	case deletes && !req.Correction:
		return "it would delete a memory, which only a correction may"
	case v.Text == "" && v.Relation == relationNew && req.Correction:
		return "it corrects a memory without saying which"
	}
	return ""
}

// resolve is the verdict's target as an id: one it was not shown is refused,
// and only a duplicate may name one waiting for approval.
func resolve(v Verdict, list []owned) Outcome {
	o := Outcome{Reason: v.Reason, Text: v.Text, ValidUntil: v.ValidUntil, Relation: v.Relation}
	switch v.Relation {
	case relationNew:
		return o
	case relationDuplicate, relationReplaces, relationCorrects:
		for _, m := range list {
			if m.handle != v.Target {
				continue
			}
			if m.waiting && v.Relation != relationDuplicate {
				return refused("the memory it " + v.Relation + " is not kept yet")
			}
			id := m.id
			o.Target, o.Waiting = &id, m.waiting
			return o
		}
		return refused("the memory it " + v.Relation + " is not one of its owner's")
	}
	return refused(fmt.Sprintf("%q is not how a request relates to a memory", v.Relation))
}

func orSaid(s, otherwise string) string {
	if s == "" {
		return otherwise
	}
	return s
}

// ownerOf is whose memory a request asks for, and how the model is told of
// it. An agent or a conversation deleted since leaves no owner.
func ownerOf(req db.MemoryRequest) (memory.Owner, string, error) {
	switch memory.Scope(req.Scope) {
	case memory.User:
		if req.UserID == nil {
			return memory.Owner{}, "", errors.New("the person who asked is gone")
		}
		return memory.Owner{Scope: memory.User, UserID: *req.UserID}, "the person who asked, as their own memory", nil
	case memory.Conversation:
		if req.SessionID == nil {
			return memory.Owner{}, "", errors.New("the conversation it was asked in is gone")
		}
		return memory.Owner{Scope: memory.Conversation, SessionID: *req.SessionID}, "this group conversation", nil
	case memory.Agent:
		if req.AgentID == nil {
			return memory.Owner{}, "", errors.New("the agent that asked is gone")
		}
		return memory.Owner{Scope: memory.Agent, AgentID: *req.AgentID}, "the agent that asked", nil
	case memory.Team:
		return memory.Owner{Scope: memory.Team}, "the whole team", nil
	}
	return memory.Owner{}, "", fmt.Errorf("%q is not a scope", req.Scope)
}

// sortSettings asks for a team's settings, memory's defaults where it saved
// none.
func sortSettings(team uuid.UUID) db.GetMemorySortSettingsParams {
	return db.GetMemorySortSettingsParams{TeamID: team, DefaultMaxChars: memory.DefaultMaxChars, DefaultMaxPerOwner: memory.DefaultMaxPerOwner}
}

func zone(name string) *time.Location {
	if l, err := time.LoadLocation(name); err == nil {
		return l
	}
	return time.UTC
}

// Finish writes what sorting decided, in one transaction holding the
// request: a person's own memory kept, any other proposed, or the request
// marked a duplicate or refused. A request already finished, or held by
// another worker finishing it, is left.
func (s *Sorter) Finish(ctx context.Context, id uuid.UUID, o Outcome) error {
	if o.Done {
		return nil
	}
	return s.store.InTx(ctx, func(q *db.Queries) error {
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
	// the owner's lock, as writing one does: requests finished at once see
	// each other's. The locks are taken in memory's order, a person's
	// membership before the owner's.
	if owner.Scope == memory.User {
		_, err := q.ShareTeamMember(ctx, db.ShareTeamMemberParams{TeamID: req.TeamID, UserID: owner.UserID})
		if errors.Is(err, pgx.ErrNoRows) {
			return refusal(memory.MayNotKeep), nil
		}
		if err != nil {
			return settled{}, fmt.Errorf("holding the person's membership: %w", err)
		}
	}
	agentID, sessionID, userID := owner.IDs()
	if err := q.LockMemoryOwner(ctx, db.LockMemoryOwnerParams{
		TeamID: req.TeamID, Scope: string(owner.Scope), AgentID: agentID, SessionID: sessionID, UserID: userID,
	}); err != nil {
		return settled{}, fmt.Errorf("holding the owner's memories: %w", err)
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
		_, waiting, err := s.lists(ctx, st.q, st.req.TeamID, st.owner, st.set.MaxPerOwner)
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
	ended := until != "" && until < memory.Today(s.now()).Time.Format(time.DateOnly)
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
// proposed for it and waiting for approval. A person's own memory is kept,
// never proposed, so none waits for one.
func (s *Sorter) lists(ctx context.Context, r ownerLists, team uuid.UUID, owner memory.Owner, page int32) ([]db.ListOwnerActiveMemoriesRow, []db.ListOwnerWaitingMemoriesRow, error) {
	agentID, sessionID, userID := owner.IDs()
	active, err := r.ListOwnerActiveMemories(ctx, db.ListOwnerActiveMemoriesParams{
		TeamID: team, Scope: string(owner.Scope), AgentID: agentID, SessionID: sessionID, UserID: userID,
		Today: memory.Today(s.now()), PageSize: page,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("reading the owner's memories: %w", err)
	}
	if owner.Scope == memory.User {
		return active, nil, nil
	}
	waiting, err := r.ListOwnerWaitingMemories(ctx, db.ListOwnerWaitingMemoriesParams{
		TeamID: team, Scope: string(owner.Scope), AgentID: agentID, SessionID: sessionID, PageSize: page,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("reading the owner's memories waiting for approval: %w", err)
	}
	return active, waiting, nil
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
	active, waiting, err := s.lists(ctx, st.q, st.req.TeamID, st.owner, st.set.MaxPerOwner)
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
	now := s.now()
	if day < now.In(zone(zoneName)).Format(time.DateOnly) || day < now.UTC().Format(time.DateOnly) {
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

// Job sorts requests off the memory queue, and sweeps up those whose kick
// was lost.
type Job struct {
	sorter *Sorter
	// enqueue queues a request on the memory queue; set once the job
	// registers, and by tests.
	enqueue func(id uuid.UUID, at time.Time) error
	// busy is the requests whose workflow is queued or running and was
	// touched since a time, which the sweep leaves to it; nil, it leaves
	// none.
	busy func(since time.Time) (map[uuid.UUID]bool, error)
}

func NewJob(s *Sorter) *Job { return &Job{sorter: s} }

func (*Job) Name() string { return "memory" }

func (j *Job) Register(d dbos.Context) ([]dbos.ScheduleSpec, error) {
	if j.sorter == nil {
		return nil, errors.New("the memory job has no sorter, so no request would be sorted")
	}
	if _, err := dbos.RegisterQueue(d, Queue, dbos.WithWorkerConcurrency(requestsPerWorker)); err != nil {
		return nil, fmt.Errorf("registering the memory queue: %w", err)
	}
	dbos.RegisterWorkflow(d, j.request, dbos.WithWorkflowName(Workflow))
	dbos.RegisterWorkflow(d, j.sweep, dbos.WithWorkflowName(sweepWorkflow))
	j.enqueue = func(id uuid.UUID, at time.Time) error { return enqueue(d, id, at) }
	j.busy = func(since time.Time) (map[uuid.UUID]bool, error) { return busy(d, since) }
	return []dbos.ScheduleSpec{j.schedule()}, nil
}

// No backfill: a missed tick has no work of its own; the next finds it.
func (*Job) schedule() dbos.ScheduleSpec {
	return dbos.ScheduleSpec{ScheduleName: sweepSchedule, Schedule: sweepCron, WorkflowName: sweepWorkflow, AutomaticBackfill: false}
}

func (j *Job) request(ctx dbos.Context, input string) (string, error) {
	id, err := uuid.Parse(input)
	if err != nil {
		return input, fmt.Errorf("the request id %q is not a uuid: %w", input, err)
	}
	raw, err := dbos.RunAsStep(ctx, func(sctx context.Context) (string, error) {
		o, err := j.sorter.Sort(sctx, id)
		if err != nil {
			return "", err
		}
		b, err := json.Marshal(o)
		return string(b), err
	}, dbos.WithStepName("sort"), dbos.WithStepMaxRetries(modelRetries),
		dbos.WithStepBaseInterval(retryFirst), dbos.WithStepMaxInterval(retryLongest),
		dbos.WithStepRetryPredicate(func(err error) bool { return !errors.Is(err, context.Canceled) }))
	if err != nil {
		return input, err
	}
	var o Outcome
	if err := json.Unmarshal([]byte(raw), &o); err != nil {
		return input, fmt.Errorf("reading what sorting decided: %w", err)
	}
	out, err := dbos.RunAsStep(ctx, func(sctx context.Context) (string, error) {
		return input, j.sorter.Finish(sctx, id, o)
	}, dbos.WithStepName("finish"), dbos.WithStepMaxRetries(finishRetries))
	if err == nil && !o.Done {
		// Never the text, nor the model's reason: what someone said.
		j.sorter.logger.InfoContext(ctx, "A memory request was sorted", "request", id, "refused", o.Refused != "", "relation", o.Relation)
	}
	return out, err
}

func (j *Job) sweep(ctx dbos.Context, in dbos.ScheduledWorkflowInput) (string, error) {
	return dbos.RunAsStep(ctx, func(sctx context.Context) (string, error) {
		return in.ScheduledTime.UTC().Format(time.RFC3339), j.sweepOnce(sctx, in.ScheduledTime)
	})
}

// sweepOnce queues every request still queued after its kick should have
// run and not being sorted now, refuses those tried for a day, and once an
// hour deletes those settled a month ago.
func (j *Job) sweepOnce(ctx context.Context, now time.Time) error {
	var failed []error
	var running map[uuid.UUID]bool
	if j.busy != nil {
		var err error
		// Without the list, every request is queued: one sorted already is
		// finished once all the same.
		if running, err = j.busy(now.Add(-busyFor)); err != nil {
			failed = append(failed, fmt.Errorf("listing the memory requests being sorted: %w", err))
		}
	}
	after := db.ListUnstartedMemoryRequestsParams{AfterSeconds: int32(unstartedAfter.Seconds()), PageSize: sweepPage}
	for {
		rows, err := j.sorter.store.ListUnstartedMemoryRequests(ctx, after)
		if err != nil {
			return errors.Join(append(failed, fmt.Errorf("listing unsorted memory requests: %w", err))...)
		}
		for _, r := range rows {
			switch {
			case now.Sub(r.CreatedAt) > giveUpAfter:
				err = j.sorter.Finish(ctx, r.ID, refused("it could not be sorted within a day: the team's model failed every try"))
			case running[r.ID]:
				continue
			default:
				err = j.enqueue(r.ID, now)
			}
			if err != nil {
				failed = append(failed, err)
			}
		}
		if len(rows) < sweepPage {
			break
		}
		last := rows[len(rows)-1]
		after.AfterCreated, after.AfterID = last.CreatedAt, last.ID
	}
	if err := j.purgeSettled(ctx, now); err != nil {
		failed = append(failed, err)
	}
	return errors.Join(failed...)
}

// purgeSettled deletes, on the hour, the requests refused or found a
// duplicate a month ago.
func (j *Job) purgeSettled(ctx context.Context, now time.Time) error {
	if now.UTC().Minute() != 0 {
		return nil
	}
	if _, err := j.sorter.store.DeleteSettledMemoryRequests(ctx, settledAfterDays); err != nil {
		return fmt.Errorf("deleting settled memory requests: %w", err)
	}
	return nil
}

// busy is the requests whose workflow DBOS has queued, delayed or running,
// touched since a time.
func busy(c dbos.Client, since time.Time) (map[uuid.UUID]bool, error) {
	ws, err := dbos.ListWorkflows(c, dbos.WithFilterName(Workflow),
		dbos.WithFilterStatus(dbos.WorkflowStatusEnqueued, dbos.WorkflowStatusPending, dbos.WorkflowStatusDelayed),
		dbos.WithFilterLoadInput(false), dbos.WithFilterLoadOutput(false))
	if err != nil {
		return nil, err
	}
	return busyIn(ws, since), nil
}

// busyIn is the requests of the workflows still in hand: queued or delayed,
// or running and touched since a time (created, updated or dequeued). A
// running one untouched since is taken as lost.
func busyIn(ws []dbos.WorkflowStatus, since time.Time) map[uuid.UUID]bool {
	out := make(map[uuid.UUID]bool, len(ws))
	for _, w := range ws {
		queued := w.Status == dbos.WorkflowStatusEnqueued || w.Status == dbos.WorkflowStatusDelayed
		if !queued && w.CreatedAt.Before(since) && w.UpdatedAt.Before(since) && w.StartedAt.Before(since) {
			continue
		}
		if id, ok := requestOf(w.ID); ok {
			out[id] = true
		}
	}
	return out
}

// requestOf is the request a workflow id names, as workflowID wrote it.
func requestOf(workflow string) (uuid.UUID, bool) {
	rest, ok := strings.CutPrefix(workflow, "memory:")
	if !ok {
		return uuid.Nil, false
	}
	raw, _, _ := strings.Cut(rest, ":")
	id, err := uuid.Parse(raw)
	return id, err == nil
}

// workflowID is a request's workflow queued at a time: one a quarter hour.
func workflowID(id uuid.UUID, at time.Time) string {
	return "memory:" + id.String() + ":" + at.UTC().Truncate(idEvery).Format("200601021504")
}

func enqueue(c dbos.Client, id uuid.UUID, at time.Time) error {
	_, err := dbos.Enqueue[string](c, Queue, Workflow, id.String(), dbos.WithEnqueueWorkflowID(workflowID(id, at)))
	if err != nil {
		return fmt.Errorf("queueing memory request %s: %w", id, err)
	}
	return nil
}

// Kick has a request sorted now rather than at the sweep. Its workflow id
// holds the quarter hour, so a kick and a sweep within it sort it once.
func Kick(c dbos.Client, id uuid.UUID) error { return enqueue(c, id, time.Now()) }
