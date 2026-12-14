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
	QueuedWorkflow = "openarity.runtime.queued"
	queuedQueue    = "openarity-queued"
	// queuedPerWorker is as many checks as a worker runs at once: each is
	// one read of the queue and one insert, so a few keep up with a burst.
	queuedPerWorker = 4
	queuedAfter     = 5 * time.Second
	// queuedRetries is how often a check that failed (the store or DBOS
	// unreachable for a moment) is tried again before its line is dropped.
	queuedRetries = 3

	// maxTeamLoad caps what a team's runs going add to a new run's priority.
	// Priority never ages: without a cap, a run queued behind twenty of its
	// team's would sit at 21 and lose to every later run of a lighter team.
	// At the cap a busy team's runs tie and go oldest first. It caps the
	// rank, not the wait: a steady stream from lighter teams still goes first.
	maxTeamLoad = 8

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
	Places
	TxStore
}

// Places reads where a new run goes in the run queue: its team's root runs
// queued or running besides it, and whether it may say it is waiting.
type Places interface {
	QueuePlace(ctx context.Context, runID uuid.UUID) (db.QueuePlaceRow, error)
}

type Job struct {
	executor  *Executor
	store     SweepStore
	logger    *slog.Logger
	dbos      dbos.Context
	restart   func(uuid.UUID, int32) error
	resume    func(uuid.UUID, int32) error
	queue     runQueue
	kick      func(dbos.Client, uuid.UUID) error
	kickEvent func(dbos.Client, uuid.UUID, int32) error
	// kickQueued has a run's queued line sent now. Not kick: that is the
	// answer's workflow, keyed by the run, and a line sent through it first
	// would leave the answer's kick a repeat of a finished workflow.
	kickQueued func(dbos.Client, uuid.UUID) error
	kickFile   func(dbos.Client, uuid.UUID, string) error
	// kickMemory has a run's memory request sorted now (RemembersWith).
	kickMemory func(dbos.Client, uuid.UUID) error
	// wakeBudget is how long a sweep starts tries for room: roomWakeBudget.
	wakeBudget time.Duration
}

func RunJob(e *Executor, s SweepStore, logger *slog.Logger) *Job {
	j := &Job{executor: e, store: s, logger: logger, wakeBudget: roomWakeBudget, queue: runQueue{places: s, logger: logger}}
	j.restart = j.restartRun
	j.resume = func(id uuid.UUID, attempt int32) error { return j.queue.put(j.dbos, j.dbos, id, attempt) }
	return j
}

// SendsReplies has a channel run's reply sent as soon as the run finishes,
// through kick, each step it tells as soon as it is told, through
// kickEvent, each file it sends as it sends it, through kickFile, and its
// queued line as it is written, through kickQueued. Without them replies
// wait for their sweep.
func (j *Job) SendsReplies(
	kick func(dbos.Client, uuid.UUID) error,
	kickEvent func(dbos.Client, uuid.UUID, int32) error,
	kickFile func(dbos.Client, uuid.UUID, string) error,
	kickQueued func(dbos.Client, uuid.UUID) error,
) *Job {
	j.kick, j.kickEvent, j.kickFile, j.kickQueued = kick, kickEvent, kickFile, kickQueued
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
	dbos.RegisterWorkflow(d, j.queued, dbos.WithWorkflowName(QueuedWorkflow))
	dbos.RegisterWorkflow(d, j.sweep, dbos.WithWorkflowName(sweepWorkflow))
	j.dbos = d
	j.executor.enqueue = func(id uuid.UUID, attempt int32) error { return j.queue.put(d, d, id, attempt) }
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
	}, dbos.WithStepMaxRetries(queuedRetries))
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
	if n == 1 && j.kickQueued != nil {
		if err := j.kickQueued(c, id); err != nil {
			j.logger.WarnContext(ctx, "queued line not kicked; the reply sweep will send it", "run", id, "err", err)
		}
	}
	return nil
}

// aheadOf is how many runs the run queue takes before a run's first attempt,
// and whether that attempt is still waiting in it: the order DBOS takes them
// in, the lowest priority first, then the oldest; one queued in the same
// instant is not counted. It reads every run waiting in the queue, once per
// check: runs wait there only while every slot is taken, so the list is the
// backlog, tens at most on a worker of 4, not the runs there have been.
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
	if err := j.queue.put(j.dbos, j.dbos, id, attempt); err != nil {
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

// runQueue puts runs in the run queue, each in its place.
type runQueue struct {
	places Places
	logger *slog.Logger
}

// queuePlace is where a run's attempt goes in the run queue, and whether
// its queued check is worth queuing.
type queuePlace struct {
	priority uint
	check    bool
}

// place reads where a run's attempt goes. DBOS takes the lowest priority
// first, then the oldest, and every run once had 0. A new run goes behind
// its team's runs already queued or running, plus one (at most maxTeamLoad
// of them), so a team with nothing going is taken before another team's
// fifth. A resume (attempt > 0) has 0: it holds work already started, and
// goes first, with no check, as it has been heard from. A run the sweep
// enqueues again at attempt 0 keeps the place of its first enqueue if DBOS
// has it: its enqueue is ON CONFLICT and never changes a priority. A place
// that cannot be read puts the run at 1, behind resumes only, and queues its
// check, which decides for itself: fairness is not a reason to hold it back.
func (q runQueue) place(ctx context.Context, id uuid.UUID, attempt int32) queuePlace {
	if attempt > 0 {
		return queuePlace{priority: 0}
	}
	if q.places == nil {
		return queuePlace{priority: 1, check: true}
	}
	p, err := q.places.QueuePlace(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return queuePlace{priority: 1}
	case err != nil:
		q.warn(ctx, "run queued at 1: its team's runs could not be counted", id, err)
		return queuePlace{priority: 1, check: true}
	}
	load := uint(0)
	if p.Load > 0 {
		load = uint(min(p.Load, maxTeamLoad)) //nolint:gosec // between 1 and maxTeamLoad
	}
	return queuePlace{priority: load + 1, check: p.Says}
}

// put hands a run's attempt to the workers through c, in its place, and
// queues its queued check to run after queuedAfter: the check waits in the
// database and holds no slot meanwhile. Both are keyed by the run, so
// putting it again, as the sweep does, queues neither twice. Only the run's
// own enqueue can fail the call: a check not queued loses its line, nothing
// more, and the caller would take it for the run lost.
func (q runQueue) put(ctx context.Context, c dbos.Client, id uuid.UUID, attempt int32) error {
	at := q.place(ctx, id, attempt)
	if _, err := dbos.Enqueue[string](c, RunQueue, RunWorkflow, id.String(),
		dbos.WithEnqueueWorkflowID(workflowID(id, attempt)),
		dbos.WithEnqueuePriority(at.priority)); err != nil {
		return fmt.Errorf("enqueuing run %s: %w", id, err)
	}
	if !at.check {
		return nil
	}
	if _, err := dbos.Enqueue[string](c, queuedQueue, QueuedWorkflow, id.String(),
		dbos.WithEnqueueWorkflowID("queued:"+id.String()),
		dbos.WithEnqueueDelay(queuedAfter)); err != nil {
		q.warn(ctx, "queued check not queued; the run is, and will say nothing of its wait", id, err)
	}
	return nil
}

func (q runQueue) warn(ctx context.Context, msg string, id uuid.UUID, err error) {
	if q.logger != nil {
		q.logger.WarnContext(ctx, msg, "run", id, "err", err)
	}
}

// EnqueueRunWith hands a new run to the workers, as its first attempt, in
// its team's place: how another job's run (a schedule's) reaches the run
// queue. places may be nil: the run goes at 1.
func EnqueueRunWith(places Places, logger *slog.Logger) func(dbos.Client, uuid.UUID) error {
	q := runQueue{places: places, logger: logger}
	return func(c dbos.Client, id uuid.UUID) error { return q.put(c, c, id, 0) }
}

// Enqueuer hands runs to the workers from outside them: the inbox, the API.
type Enqueuer struct {
	client dbos.Client
	queue  runQueue
}

// NewEnqueuer enqueues through c, placing each run by places (nil: every new
// run at 1) and warning through logger of a place or a check it lost.
func NewEnqueuer(c dbos.Client, places Places, logger *slog.Logger) *Enqueuer {
	return &Enqueuer{client: c, queue: runQueue{places: places, logger: logger}}
}

func (q *Enqueuer) Enqueue(ctx context.Context, runID uuid.UUID) error {
	return q.queue.put(ctx, q.client, runID, 0)
}

// Resume hands a run that waited back to the workers, as its next attempt.
func (q *Enqueuer) Resume(ctx context.Context, runID uuid.UUID, attempt int32) error {
	return q.queue.put(ctx, q.client, runID, attempt)
}
