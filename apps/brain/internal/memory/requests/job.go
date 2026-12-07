package requests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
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
	// without finishing is queued again in a later one. A quarter is longer
	// than a try's retries, so a sweep seldom queues one still trying.
	idEvery = 15 * time.Minute

	// settledAfter is how long a refused or duplicate request is kept, for
	// whoever asks why; nothing else points at one.
	settledAfterDays = 30

	// memoryWrite is what keeping a memory of one's own takes, as writing
	// it by hand does: a guest keeps none.
	memoryWrite = "memory:write"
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
	GetMemorySortSettings(ctx context.Context, teamID uuid.UUID) (db.GetMemorySortSettingsRow, error)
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
	set, err := s.store.GetMemorySortSettings(ctx, req.TeamID)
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

	agentID, sessionID, userID := owner.IDs()
	rows, err := s.store.ListOwnerActiveMemories(ctx, db.ListOwnerActiveMemoriesParams{
		TeamID: req.TeamID, Scope: string(owner.Scope), AgentID: agentID, SessionID: sessionID, UserID: userID,
		PageSize: set.MaxPerOwner,
	})
	if err != nil {
		return Outcome{}, fmt.Errorf("reading the owner's memories: %w", err)
	}
	// A person's own memory is kept, never proposed, so none waits.
	var waiting []db.ListOwnerWaitingMemoriesRow
	if owner.Scope != memory.User {
		waiting, err = s.store.ListOwnerWaitingMemories(ctx, db.ListOwnerWaitingMemoriesParams{
			TeamID: req.TeamID, Scope: string(owner.Scope), AgentID: agentID, SessionID: sessionID, PageSize: set.MaxPerOwner,
		})
		if err != nil {
			return Outcome{}, fmt.Errorf("reading the owner's memories waiting for approval: %w", err)
		}
	}
	a := ask{request: req, owner: name, owned: handles(rows, waiting), zone: set.Timezone}
	a.today = s.now().In(zone(set.Timezone)).Format(time.DateOnly)
	if err := s.conversation(ctx, req, &a); err != nil {
		return Outcome{}, err
	}

	v, err := s.model.sort(ctx, model, a)
	if final(err) {
		return refused(err.Error()), nil
	}
	if err != nil {
		return Outcome{}, err
	}
	return decide(v, a.owned, req.Correction), nil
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

// decide is the model's verdict as an outcome, its target held to the list
// it was given: a target it was not shown is refused, so the model cannot
// point at another owner's memory. Only a request that is a correction may
// delete one, and only a duplicate may name one waiting for approval.
func decide(v Verdict, list []owned, correction bool) Outcome {
	// The reason is stored and shown; one that quotes a secret is not.
	if secretReason(v.Reason) != "" {
		v.Reason = ""
	}
	if v.Verdict != "keep" {
		return refused(orSaid(v.Reason, "the model refused it"))
	}
	if v.AimedAtModel {
		return refused("it tells the model what to do rather than stating a fact")
	}
	switch {
	case v.Text == "" && v.Relation == relationCorrects && !correction:
		return refused("it would delete a memory, which only a correction may")
	case v.Text == "" && v.Relation == relationNew && correction:
		return refused("it corrects a memory without saying which")
	}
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
	out := db.FinishMemoryRequestParams{ID: req.ID}
	if o.Refused != "" {
		return refusedFor(out, o.Refused), nil
	}
	if o.Relation == relationDuplicate {
		return duplicateOf(out, o), nil
	}

	set, err := q.GetMemorySortSettings(ctx, req.TeamID)
	if err != nil {
		return out, fmt.Errorf("reading the team's settings: %w", err)
	}
	if !set.Memory {
		return refusedFor(out, "memory is off for this team"), nil
	}
	drop := req.Correction && o.Text == "" && o.Relation == relationCorrects
	// The model wrote the text kept: it meets the rules the request met.
	if why := screen(o.Text, int(set.MaxChars), drop); why != "" {
		return refusedFor(out, why), nil
	}
	until, err := s.until(o.ValidUntil, set.Timezone)
	if err != nil {
		return refusedFor(out, err.Error()), nil
	}
	owner, _, err := ownerOf(req)
	if err != nil {
		return refusedFor(out, err.Error()), nil
	}
	target, why, err := s.target(ctx, q, req, owner, o)
	if err != nil || why != "" {
		return refusedFor(out, why), err
	}

	draft := memory.Draft{Text: o.Text, Always: req.Always, ValidUntil: until}
	if owner.Scope == memory.User {
		return s.keep(ctx, q, req, owner, draft, target, out)
	}
	return s.propose(ctx, q, req, owner, o.Reason, draft, target, out)
}

func refusedFor(out db.FinishMemoryRequestParams, reason string) db.FinishMemoryRequestParams {
	out.Status, out.Reason = statusRefused, &reason
	return out
}

// duplicateOf marks a request that says what a memory says already, or what
// one waiting for approval does: that proposal is the one it went into.
func duplicateOf(out db.FinishMemoryRequestParams, o Outcome) db.FinishMemoryRequestParams {
	out.Status = statusDuplicate
	if o.Waiting {
		reason := "the same is waiting for approval"
		out.ProposalID, out.Reason = o.Target, &reason
		return out
	}
	out.DuplicateOf = o.Target
	return out
}

// target is the memory the outcome replaces or corrects, read again now: one
// gone, replaced or another owner's since it was asked is refused.
func (s *Sorter) target(ctx context.Context, q *db.Queries, req db.MemoryRequest, owner memory.Owner, o Outcome) (*db.Memory, string, error) {
	if o.Target == nil {
		return nil, "", nil
	}
	m, err := q.GetMemory(ctx, db.GetMemoryParams{TeamID: req.TeamID, ID: *o.Target})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (m.Status != memory.Active || memory.OwnerOf(m) != owner)) {
		return nil, "the memory it " + o.Relation + " changed since it was asked", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("reading the memory it %s: %w", o.Relation, err)
	}
	return &m, "", nil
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

// keep writes a person's own memory, which they asked for themselves: a new
// one, one replacing another, or one deleted that was wrong. They may keep
// one only while they may write their own by hand.
func (s *Sorter) keep(ctx context.Context, q *db.Queries, req db.MemoryRequest, owner memory.Owner, d memory.Draft, target *db.Memory, out db.FinishMemoryRequestParams) (db.FinishMemoryRequestParams, error) {
	may, err := q.MemberMay(ctx, db.MemberMayParams{TeamID: req.TeamID, UserID: owner.UserID, Action: memoryWrite})
	if err != nil {
		return out, fmt.Errorf("checking the person may keep a memory: %w", err)
	}
	if !may {
		return refusedFor(out, "the person who asked may not keep memories of their own (memory:write)"), nil
	}
	from := memory.Origin{By: owner.UserID, Source: memory.SourceRun, FromRun: req.RunID}
	var m db.Memory
	switch {
	case target == nil:
		m, err = s.memory.AddIn(ctx, q, req.TeamID, owner, d, from)
	case d.Text == "":
		if _, err := q.DeleteUserMemory(ctx, db.DeleteUserMemoryParams{TeamID: req.TeamID, ID: target.ID, UserID: &owner.UserID}); err != nil {
			return out, fmt.Errorf("deleting the memory it corrects: %w", err)
		}
		reason := "the memory it corrects was deleted"
		out.Status, out.Reason = statusKept, &reason
		return out, nil
	default:
		m, err = s.memory.EditIn(ctx, q, req.TeamID, target.ID, d, from)
	}
	if memory.KindOf(err) != 0 {
		return refusedFor(out, err.Error()), nil
	}
	if err != nil {
		return out, err
	}
	out.Status, out.MemoryID = statusKept, &m.ID
	return out, nil
}

// propose puts any other memory in the Improvements queue: a new one, an
// edit of the memory it replaces or corrects, or a drop of one that was
// wrong with nothing true to keep.
func (s *Sorter) propose(ctx context.Context, q *db.Queries, req db.MemoryRequest, owner memory.Owner, why string, d memory.Draft, target *db.Memory, out db.FinishMemoryRequestParams) (db.FinishMemoryRequestParams, error) {
	next := &proposals.MemoryState{Scope: string(owner.Scope), Text: d.Text, Always: d.Always}
	next.AgentID, next.SessionID, _ = owner.IDs()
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
	p, err := proposals.Create(ctx, q, n)
	if proposals.Refused(err) {
		return refusedFor(out, err.Error()), nil
	}
	if err != nil {
		return out, fmt.Errorf("proposing the memory: %w", err)
	}
	out.Status, out.ProposalID = statusProposed, &p.ID
	return out, nil
}

// Job sorts requests off the memory queue, and sweeps up those whose kick
// was lost.
type Job struct {
	sorter *Sorter
	// enqueue queues a request on the memory queue; set once the job
	// registers, and by tests.
	enqueue func(id uuid.UUID, at time.Time) error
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
// run, refuses those tried for a day, and deletes those settled a month
// ago.
func (j *Job) sweepOnce(ctx context.Context, now time.Time) error {
	var failed []error
	after := db.ListUnstartedMemoryRequestsParams{AfterSeconds: int32(unstartedAfter.Seconds()), PageSize: sweepPage}
	for {
		rows, err := j.sorter.store.ListUnstartedMemoryRequests(ctx, after)
		if err != nil {
			return errors.Join(append(failed, fmt.Errorf("listing unsorted memory requests: %w", err))...)
		}
		for _, r := range rows {
			if now.Sub(r.CreatedAt) > giveUpAfter {
				err = j.sorter.Finish(ctx, r.ID, refused("it could not be sorted within a day: the team's model failed every try"))
			} else {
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
	if _, err := j.sorter.store.DeleteSettledMemoryRequests(ctx, settledAfterDays); err != nil {
		failed = append(failed, fmt.Errorf("deleting settled memory requests: %w", err))
	}
	return errors.Join(failed...)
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
