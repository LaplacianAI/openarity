package requests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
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
	// dequeues it, and the day's give-up bounds it. A try still waiting out
	// its model's retries past it is queued again beside itself; both
	// finish on a request still queued, so it settles once.
	busyFor = 30 * time.Minute

	// reasonChars is the most of the model's reason kept.
	reasonChars = 500

	// settledAfterDays is how long a refused or duplicate request is kept,
	// for whoever asks why; nothing else points at one.
	settledAfterDays = 30

	// heldForDays is how long a guess is held for somebody to repeat it.
	heldForDays = 60
)

// The statuses a request finishes with.
const (
	statusKept      = "kept"
	statusProposed  = "proposed"
	statusDuplicate = "duplicate"
	statusRefused   = "refused"

	// The two a request waits to be sorted in: a run's, and a found fact's,
	// which a brain that knows nothing of those leaves alone.
	statusQueued   = "queued"
	statusUnsorted = "unsorted"

	// A found fact's alone: only a guess yet, waiting for its person's yes, or
	// turned down by them.
	statusHeld     = "held"
	statusWaiting  = "waiting"
	statusDeclined = "declined"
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
	DeleteLapsedFacts(ctx context.Context, afterDays int32) (int64, error)
	foundReads
	aboutReads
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
	// SaidBy is who said what is kept of someone in a chat, who is not always
	// the one who asked.
	SaidBy *uuid.UUID `json:"said_by,omitempty"`
	// Hold is a found fact to keep back until it comes up again, and Match
	// the one found before that it says the same as, or updates.
	Hold  bool       `json:"hold,omitempty"`
	Match *uuid.UUID `json:"match,omitempty"`
}

func refused(reason string) Outcome { return Outcome{Refused: reason} }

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
				err = j.giveUp(ctx, r)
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

// gaveUp is why a request tried for a day is refused. Which of the two it
// was is in the worker's log, not here.
const gaveUp = "it was not sorted within a day: the team's model failed every try, or no worker took it"

// giveUp refuses a request tried for a day, and says so in the log when it
// was this that finished it, not another worker meanwhile. A queue no
// worker reads looks the same from here as a model failing every try.
func (j *Job) giveUp(ctx context.Context, r db.ListUnstartedMemoryRequestsRow) error {
	finished, err := j.sorter.finish(ctx, r.ID, refused(gaveUp))
	if finished {
		j.sorter.logger.WarnContext(ctx, "A memory request was given up after a day", "request", r.ID, "team", r.TeamID)
	}
	return err
}

// purgeSettled deletes, on the hour, the guesses nobody repeated in two
// months, what was found in conversations deleted since, and the requests refused or found a duplicate a month ago.
func (j *Job) purgeSettled(ctx context.Context, now time.Time) error {
	if now.UTC().Minute() != 0 {
		return nil
	}
	if _, err := j.sorter.store.DeleteLapsedFacts(ctx, heldForDays); err != nil {
		return fmt.Errorf("deleting facts that lapsed: %w", err)
	}
	if _, err := j.sorter.store.DeleteSettledMemoryRequests(ctx, settledAfterDays); err != nil {
		return fmt.Errorf("deleting settled memory requests: %w", err)
	}
	return nil
}

// busy is the requests whose workflow DBOS has in hand, as InHand reads
// them.
func busy(c dbos.Client, since time.Time) (map[uuid.UUID]bool, error) {
	ws, err := dbos.ListWorkflows(c, dbos.WithFilterName(Workflow),
		dbos.WithFilterStatus(dbos.WorkflowStatusEnqueued, dbos.WorkflowStatusPending, dbos.WorkflowStatusDelayed),
		dbos.WithFilterLoadInput(false), dbos.WithFilterLoadOutput(false))
	if err != nil {
		return nil, err
	}
	return InHand(ws, since, requestOf), nil
}

// InHand is what the workflows still in hand are for, as named reads it from
// their ids: those queued or delayed, or running and touched since a time
// (created, updated or dequeued). A running one untouched since is taken as
// lost.
func InHand(ws []dbos.WorkflowStatus, since time.Time, named func(workflow string) (uuid.UUID, bool)) map[uuid.UUID]bool {
	out := make(map[uuid.UUID]bool, len(ws))
	for _, w := range ws {
		if lost(w, since) {
			continue
		}
		if id, ok := named(w.ID); ok {
			out[id] = true
		}
	}
	return out
}

// lost is a running workflow untouched since a time: not created, updated or
// dequeued since. A queued or delayed one is never lost.
func lost(w dbos.WorkflowStatus, since time.Time) bool {
	if w.Status == dbos.WorkflowStatusEnqueued || w.Status == dbos.WorkflowStatusDelayed {
		return false
	}
	return w.CreatedAt.Before(since) && w.UpdatedAt.Before(since) && w.StartedAt.Before(since)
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
