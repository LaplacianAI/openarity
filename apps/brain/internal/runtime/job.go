package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

const (
	RunWorkflow   = "openarity.runtime.run"
	RunQueue      = "openarity-runs"
	runsPerWorker = 4

	// A run still waiting for a slot this long after it was queued says so
	// (queuedLine), through a check on a queue of its own: the check is
	// quick, and must not wait behind the runs it reports on.
	queuedWorkflow  = "openarity.runtime.queued"
	queuedQueue     = "openarity-queued"
	queuedPerWorker = 4
	queuedAfter     = 5 * time.Second

	sweepWorkflow  = "openarity.runtime.sweep"
	sweepSchedule  = "runtime-sweep"
	sweepCron      = "0 * * * * *"
	unstartedAfter = 30 * time.Second
	staleAfter     = 90 * time.Second
	expireBatch    = 100
)

// errNotDue is a request the sweep listed that this clock does not yet see
// past its time.
var errNotDue = errors.New("the request is not yet past its time")

type SweepStore interface {
	ListUnstartedRuns(ctx context.Context, olderThanSeconds float64) ([]db.ListUnstartedRunsRow, error)
	TakeOverStaleRuns(ctx context.Context, staleSeconds float64) ([]uuid.UUID, error)
	ListDueApprovals(ctx context.Context, batch int32) ([]db.ListDueApprovalsRow, error)
	ListDueQuestions(ctx context.Context, batch int32) ([]db.ListDueQuestionsRow, error)
	ExpireQuestionOf(ctx context.Context, id, root uuid.UUID) (bool, *db.RequeueAnsweredRow, error)
	ListDueRoomWaits(ctx context.Context, arg db.ListDueRoomWaitsParams) ([]db.ListDueRoomWaitsRow, error)
	PushRoomWait(ctx context.Context, arg db.PushRoomWaitParams) (int64, error)
	InsertQueuedReply(ctx context.Context, arg db.InsertQueuedReplyParams) (int64, error)
	TeamLoad
	TxStore
}

// TeamLoad reads how many root runs a run's team has queued or running
// besides it: where a new run goes in the run queue (priority).
type TeamLoad interface {
	TeamQueueLoad(ctx context.Context, runID uuid.UUID) (int64, error)
}

type Job struct {
	executor  *Executor
	store     SweepStore
	logger    *slog.Logger
	dbos      dbos.Context
	restart   func(uuid.UUID, int32) error
	resume    func(uuid.UUID, int32) error
	kick      func(dbos.Client, uuid.UUID) error
	kickEvent func(dbos.Client, uuid.UUID, int32) error
	kickFile  func(dbos.Client, uuid.UUID, string) error
	// kickMemory has a run's memory request sorted now (RemembersWith).
	kickMemory func(dbos.Client, uuid.UUID) error
	// wakeBudget is how long a sweep starts tries for room: roomWakeBudget.
	wakeBudget time.Duration
}

func RunJob(e *Executor, s SweepStore, logger *slog.Logger) *Job {
	j := &Job{executor: e, store: s, logger: logger, wakeBudget: roomWakeBudget}
	j.restart = j.restartRun
	j.resume = func(id uuid.UUID, attempt int32) error { return enqueue(j.dbos, s, id, attempt) }
	return j
}

// SendsReplies has a channel run's reply sent as soon as the run finishes,
// through kick, each step it tells as soon as it is told, through
// kickEvent, and each file it sends as it sends it, through kickFile. Without
// them replies wait for their sweep.
func (j *Job) SendsReplies(
	kick func(dbos.Client, uuid.UUID) error,
	kickEvent func(dbos.Client, uuid.UUID, int32) error,
	kickFile func(dbos.Client, uuid.UUID, string) error,
) *Job {
	j.kick, j.kickEvent, j.kickFile = kick, kickEvent, kickFile
	return j
}

// RemembersWith has each memory request a run makes sorted as soon as it is
// made, through kick. Without it requests wait for the memory job's sweep.
func (j *Job) RemembersWith(kick func(dbos.Client, uuid.UUID) error) *Job {
	j.kickMemory = kick
	return j
}

func (*Job) Name() string { return "runtime" }

func (j *Job) Register(d dbos.Context) ([]dbos.ScheduleSpec, error) {
	if j.executor == nil || j.store == nil {
		return nil, errors.New("the runtime job has no executor or no store, so every run it dequeued would fail")
	}

	// DBOS takes a queue's lowest priority first, then its oldest, whether
	// or not priority is enabled (priority); enabled, it says so.
	if _, err := dbos.RegisterQueue(d, RunQueue, dbos.WithWorkerConcurrency(runsPerWorker), dbos.WithPriorityEnabled()); err != nil {
		return nil, fmt.Errorf("registering the run queue: %w", err)
	}
	if _, err := dbos.RegisterQueue(d, queuedQueue, dbos.WithWorkerConcurrency(queuedPerWorker)); err != nil {
		return nil, fmt.Errorf("registering the queued-line queue: %w", err)
	}
	dbos.RegisterWorkflow(d, j.run, dbos.WithWorkflowName(RunWorkflow))
	dbos.RegisterWorkflow(d, j.queued, dbos.WithWorkflowName(queuedWorkflow))
	dbos.RegisterWorkflow(d, j.sweep, dbos.WithWorkflowName(sweepWorkflow))
	j.dbos = d
	j.executor.enqueue = func(id uuid.UUID, attempt int32) error { return enqueue(d, j.store, id, attempt) }
	if j.kick != nil {
		j.executor.kickReply = func(id uuid.UUID) error { return j.kick(d, id) }
	}
	if j.kickEvent != nil {
		j.executor.kickEvent = func(id uuid.UUID, seq int32) error { return j.kickEvent(d, id, seq) }
	}
	if j.kickFile != nil {
		j.executor.kickFile = func(id uuid.UUID, call string) error { return j.kickFile(d, id, call) }
	}
	if j.kickMemory != nil {
		j.executor.kickMemory = func(id uuid.UUID) error { return j.kickMemory(d, id) }
	}

	return []dbos.ScheduleSpec{j.schedule()}, nil
}

func (*Job) schedule() dbos.ScheduleSpec {
	return dbos.ScheduleSpec{
		ScheduleName:      sweepSchedule,
		Schedule:          sweepCron,
		WorkflowName:      sweepWorkflow,
		AutomaticBackfill: false,
	}
}

func (j *Job) run(ctx dbos.Context, runID string) (string, error) {
	id, err := uuid.Parse(runID)
	if err != nil {
		return "", fmt.Errorf("the run id %q is not a uuid: %w", runID, err)
	}
	worker := dbos.GetExecutorID(ctx)

	return dbos.RunAsStep(ctx, func(sctx context.Context) (string, error) {
		return runID, j.executor.Execute(sctx, id, worker)
	})
}

// queued says, once, that a run is still waiting for a slot, with how many
// runs are ahead of it, if it is. Its first attempt only: a resume goes ahead
// of every new run (priority) and has been heard from already.
func (j *Job) queued(ctx dbos.Context, runID string) (string, error) {
	id, err := uuid.Parse(runID)
	if err != nil {
		return "", fmt.Errorf("the run id %q is not a uuid: %w", runID, err)
	}
	return dbos.RunAsStep(ctx, func(sctx context.Context) (string, error) {
		return runID, j.sayQueued(sctx, j.dbos, id)
	})
}

// sayQueued reads the queue and kicks the reply through c.
func (j *Job) sayQueued(ctx context.Context, c dbos.Client, id uuid.UUID) error {
	ahead, waiting, err := aheadOf(c, id)
	if err != nil || !waiting {
		return err
	}
	n, err := j.store.InsertQueuedReply(ctx, db.InsertQueuedReplyParams{RunID: id, Text: queuedLine(ahead)})
	if err != nil {
		return fmt.Errorf("writing run %s's queued line: %w", id, err)
	}
	if n == 1 && j.kick != nil {
		if err := j.kick(c, id); err != nil {
			j.logger.WarnContext(ctx, "queued line not kicked; the reply sweep will send it", "run", id, "err", err)
		}
	}
	return nil
}

// aheadOf is how many runs the run queue takes before a run's first attempt,
// and whether that attempt is still waiting in it: the order DBOS takes them
// in, the lowest priority first, then the oldest.
func aheadOf(c dbos.Client, id uuid.UUID) (int, bool, error) {
	queued, err := dbos.ListWorkflows(c,
		dbos.WithFilterQueueName(RunQueue),
		dbos.WithFilterStatus(dbos.WorkflowStatusEnqueued),
		dbos.WithFilterLoadInput(false))
	if err != nil {
		return 0, false, fmt.Errorf("listing the run queue: %w", err)
	}
	mine := workflowID(id, 0)
	i := slices.IndexFunc(queued, func(w dbos.WorkflowStatus) bool { return w.ID == mine })
	if i < 0 {
		return 0, false, nil
	}
	me := queued[i]
	ahead := 0
	for _, w := range queued {
		if w.Priority < me.Priority || (w.Priority == me.Priority && w.CreatedAt.Before(me.CreatedAt)) {
			ahead++
		}
	}
	return ahead, true, nil
}

// queuedLine is what a run still waiting for a slot says: how many runs are
// ahead of it, never a guess at how long.
func queuedLine(ahead int) string {
	switch ahead {
	case 0:
		return "You're next in line. I'll start as soon as a slot frees."
	case 1:
		return "You're in line behind 1 run. I'll start as soon as a slot frees."
	default:
		return fmt.Sprintf("You're in line behind %d runs. I'll start as soon as a slot frees.", ahead)
	}
}

func (j *Job) sweep(ctx dbos.Context, in dbos.ScheduledWorkflowInput) (string, error) {
	return dbos.RunAsStep(ctx, func(sctx context.Context) (string, error) {
		return in.ScheduledTime.UTC().Format(time.RFC3339), j.sweepOnce(sctx)
	})
}

func (j *Job) sweepOnce(ctx context.Context) error {
	taken, err := j.store.TakeOverStaleRuns(ctx, staleAfter.Seconds())
	if err != nil {
		return fmt.Errorf("taking over stale runs: %w", err)
	}
	if len(taken) > 0 {
		j.logger.WarnContext(ctx, "Took over runs whose worker stopped heartbeating", "runs", len(taken))
	}

	// Expired first: a run its expiry queues again is enqueued here, and
	// one whose enqueue fails is found below on a later sweep.
	failed := append(j.expire(ctx), j.expireQuestions(ctx)...)

	queued, err := j.store.ListUnstartedRuns(ctx, unstartedAfter.Seconds())
	if err != nil {
		failed = append(failed, fmt.Errorf("listing unstarted runs: %w", err))
	}
	for _, r := range queued {
		if err := j.restart(r.ID, r.Attempt); err != nil {
			failed = append(failed, err)
		}
	}

	// Last: a try may wait on a provider for minutes, and runs already
	// queued should not wait behind it. A run a wake queues is enqueued
	// here, and one whose enqueue fails is restarted by a later sweep.
	return errors.Join(append(failed, j.wakeRoomWaits(ctx)...)...)
}

// expire ends the requests nobody answered in time, each as a late answer
// ends one: the session held first, then the request, so the sweep and a
// person answering never deadlock; and the run resumed to say so. A request
// the brain's clock does not yet see as due, its clock behind the
// database's, is left for a later sweep.
func (j *Job) expire(ctx context.Context) []error {
	due, err := j.store.ListDueApprovals(ctx, expireBatch)
	if err != nil {
		return []error{fmt.Errorf("listing requests past their time: %w", err)}
	}
	var failed []error
	expired := 0
	for _, a := range due {
		_, again, err := decideApproval(ctx, j.store, decision{
			ID: a.ID, TeamID: a.TeamID,
			Allowed: func(db.Approval) error { return errNotDue },
		})
		switch {
		case errors.Is(err, ErrExpired):
			expired++
		case errors.Is(err, errNotDue), errors.Is(err, ErrNotPending), errors.Is(err, pgx.ErrNoRows):
			// Not yet due by this clock, answered meanwhile, or deleted.
			continue
		default:
			failed = append(failed, fmt.Errorf("expiring request %s: %w", a.ID, err))
			continue
		}
		if again == nil {
			continue
		}
		if err := j.resume(again.ID, again.Attempt); err != nil {
			failed = append(failed, err)
		}
	}
	if expired > 0 {
		j.logger.InfoContext(ctx, "Expired requests nobody answered in time", "requests", expired)
	}
	return failed
}

// expireQuestions ends the questions nobody answered in time, each under
// its root's session as an answer is written, and resumes the root to say
// so once nothing else of its tree waits.
func (j *Job) expireQuestions(ctx context.Context) []error {
	due, err := j.store.ListDueQuestions(ctx, expireBatch)
	if err != nil {
		return []error{fmt.Errorf("listing questions past their time: %w", err)}
	}
	var failed []error
	expired := 0
	for _, q := range due {
		ok, again, err := j.store.ExpireQuestionOf(ctx, q.ID, q.RootRunID)
		if err != nil {
			failed = append(failed, fmt.Errorf("expiring question %s: %w", q.ID, err))
			continue
		}
		if ok {
			expired++
		}
		if again == nil {
			continue
		}
		if err := j.resume(again.ID, again.Attempt); err != nil {
			failed = append(failed, err)
		}
	}
	if expired > 0 {
		j.logger.InfoContext(ctx, "Expired questions nobody answered in time", "questions", expired)
	}
	return failed
}

func (j *Job) restartRun(id uuid.UUID, attempt int32) error {
	if err := enqueue(j.dbos, j.store, id, attempt); err != nil {
		return err
	}
	if _, err := dbos.ResumeWorkflow[string](j.dbos, workflowID(id, attempt), dbos.WithResumeQueue(RunQueue)); err != nil {
		return fmt.Errorf("resuming run %s: %w", id, err)
	}
	return nil
}

// workflowID is the DBOS workflow a run's attempt runs as. A finished
// workflow's id is an idempotency key and never runs again, so a run resumed
// after waiting for an approval is a workflow of its own: the run's id for
// its first attempt, and the id and the attempt after.
func workflowID(id uuid.UUID, attempt int32) string {
	if attempt == 0 {
		return id.String()
	}
	return fmt.Sprintf("%s:%d", id, attempt)
}

// priority is where a run's attempt goes in the run queue: DBOS takes the
// lowest number first, then the oldest, and every run once had 0. A new run
// goes behind its team's runs already queued or running, plus one, so a
// team with nothing going is taken before another team's fifth. A resume,
// or a run the sweep starts again, has 0: it holds work already started.
// A load that cannot be read leaves the run at 1, ahead of no resume: its
// place is a matter of fairness, and the run still runs.
func priority(ctx context.Context, load TeamLoad, id uuid.UUID, attempt int32) uint {
	if attempt > 0 {
		return 0
	}
	if load == nil {
		return 1
	}
	n, err := load.TeamQueueLoad(ctx, id)
	if err != nil || n < 0 {
		return 1
	}
	return uint(n) + 1
}

// enqueue hands a run's attempt to the workers, in its place (priority). A
// first attempt also queues its queued check, to run after queuedAfter: it
// waits in the database and holds no slot meanwhile. Both are keyed by the
// run, so enqueuing again, as the sweep does, queues neither twice.
func enqueue(c dbos.Client, load TeamLoad, id uuid.UUID, attempt int32) error {
	_, err := dbos.Enqueue[string](c, RunQueue, RunWorkflow, id.String(),
		dbos.WithEnqueueWorkflowID(workflowID(id, attempt)),
		dbos.WithEnqueuePriority(priority(c, load, id, attempt)))
	if err != nil {
		return fmt.Errorf("enqueuing run %s: %w", id, err)
	}
	if attempt > 0 {
		return nil
	}
	if _, err := dbos.Enqueue[string](c, queuedQueue, queuedWorkflow, id.String(),
		dbos.WithEnqueueWorkflowID("queued:"+id.String()),
		dbos.WithEnqueueDelay(queuedAfter)); err != nil {
		return fmt.Errorf("queuing run %s's queued line (the run itself is queued): %w", id, err)
	}
	return nil
}

// EnqueueRunWith hands a new run to the workers, as its first attempt, in
// its team's place: how another job's run (a schedule's) reaches the run
// queue.
func EnqueueRunWith(load TeamLoad) func(dbos.Client, uuid.UUID) error {
	return func(c dbos.Client, id uuid.UUID) error { return enqueue(c, load, id, 0) }
}

type Enqueuer struct {
	client dbos.Client
	load   TeamLoad
}

func NewEnqueuer(c dbos.Client, load TeamLoad) *Enqueuer { return &Enqueuer{client: c, load: load} }

func (q *Enqueuer) Enqueue(_ context.Context, runID uuid.UUID) error {
	return enqueue(q.client, q.load, runID, 0)
}

// Resume hands a run that waited back to the workers, as its next attempt.
func (q *Enqueuer) Resume(_ context.Context, runID uuid.UUID, attempt int32) error {
	return enqueue(q.client, q.load, runID, attempt)
}
