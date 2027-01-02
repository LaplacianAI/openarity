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

	// LiveQueue is for the runs that answer someone at their computer. They
	// wait for each line of it, so it is read ten times a second rather than
	// once, and nothing else holds its slots.
	LiveQueue         = "openarity-live-runs"
	liveRunsPerWorker = 16
	liveQueueEvery    = 100 * time.Millisecond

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
	TakeOverStaleRuns(ctx context.Context, staleSeconds float64) ([]db.TakeOverStaleRunsRow, error)
	ListDueApprovals(ctx context.Context, batch int32) ([]db.ListDueApprovalsRow, error)
	ListDueQuestions(ctx context.Context, batch int32) ([]db.ListDueQuestionsRow, error)
	ExpireQuestionOf(ctx context.Context, id, root uuid.UUID) (bool, *db.RequeueAnsweredRow, error)
	ListDueRoomWaits(ctx context.Context, arg db.ListDueRoomWaitsParams) ([]db.ListDueRoomWaitsRow, error)
	PushRoomWait(ctx context.Context, arg db.PushRoomWaitParams) (int64, error)
	InsertQueuedReply(ctx context.Context, arg db.InsertQueuedReplyParams) (int64, error)
	ListParkedWithLostDelegates(ctx context.Context, staleSeconds float64) ([]uuid.UUID, error)
	WakeParked(ctx context.Context, run uuid.UUID) (db.WakeForReportRow, bool, error)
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
	// kickHandovers has what a reply handed over delivered now.
	kickHandovers func(dbos.Client, uuid.UUID, int32) error
	// kickMemory has a run's memory request sorted now (RemembersWith).
	kickMemory func(dbos.Client, uuid.UUID) error
	// wakeBudget is how long a sweep starts tries for room: roomWakeBudget.
	wakeBudget time.Duration
	// stopBackground ends the life the executor's background delegates run
	// on (Drain); nil when the executor was given its own.
	stopBackground context.CancelFunc
}

func RunJob(e *Executor, s SweepStore, logger *slog.Logger) *Job {
	j := &Job{executor: e, store: s, logger: logger, wakeBudget: roomWakeBudget, queue: runQueue{places: s, logger: logger}}
	j.restart = j.restartRun
	j.resume = func(id uuid.UUID, attempt int32) error { return j.queue.put(j.dbos, j.dbos, id, attempt) }
	return j
}

// ReplyKicks has a channel run's replies sent as soon as they are written,
// each through a workflow of its own kind: named, as Answer and Queued have
// one type, and the queued line kicked as the answer would hold the answer
// back to the reply sweep.
type ReplyKicks struct {
	// Answer, once the run finishes.
	Answer func(dbos.Client, uuid.UUID) error
	// Event, each step the run tells, as it is told.
	Event func(dbos.Client, uuid.UUID, int32) error
	// File, each file the run sends, as it sends it.
	File func(dbos.Client, uuid.UUID, string) error
	// Queued, the run's queued line, as it is written.
	Queued func(dbos.Client, uuid.UUID) error
	// Handovers, what a reply hands to other agents, as it hands it.
	Handovers func(dbos.Client, uuid.UUID, int32) error
}

// SendsReplies has a channel run's replies sent through k as they are
// written. Without it replies wait for their sweep.
func (j *Job) SendsReplies(k ReplyKicks) *Job {
	j.kick, j.kickEvent, j.kickFile, j.kickQueued = k.Answer, k.Event, k.File, k.Queued
	j.kickHandovers = k.Handovers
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
	if _, err := dbos.RegisterQueue(d, LiveQueue, dbos.WithWorkerConcurrency(liveRunsPerWorker), dbos.WithPriorityEnabled(),
		dbos.WithQueueBasePollingInterval(liveQueueEvery)); err != nil {
		return nil, fmt.Errorf("registering the live run queue: %w", err)
	}
	if _, err := dbos.RegisterQueue(d, queuedQueue, dbos.WithWorkerConcurrency(queuedPerWorker)); err != nil {
		return nil, fmt.Errorf("registering the queued-line queue: %w", err)
	}
	dbos.RegisterWorkflow(d, j.run, dbos.WithWorkflowName(RunWorkflow))
	dbos.RegisterWorkflow(d, j.queued, dbos.WithWorkflowName(QueuedWorkflow))
	dbos.RegisterWorkflow(d, j.sweep, dbos.WithWorkflowName(sweepWorkflow))
	j.dbos = d
	// A delegate in the background runs on a life of the worker's, which
	// Drain ends as the worker stops; its row is then carried on elsewhere.
	if j.executor.life == nil {
		j.executor.life, j.stopBackground = context.WithCancel(d)
	}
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
	if j.kickHandovers != nil {
		j.executor.kickHandovers = func(id uuid.UUID, seq int32) error { return j.kickHandovers(d, id, seq) }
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

// Start sweeps once as the worker starts (worker.Starter): the runs the
// worker before it left as it stopped are carried on now, not at the next
// minute.
func (j *Job) Start(d dbos.Context) error {
	if _, err := dbos.RunWorkflow(d, j.sweep, dbos.ScheduledWorkflowInput{ScheduledTime: time.Now()}); err != nil {
		return fmt.Errorf("sweeping as the worker starts: %w", err)
	}
	return nil
}

// Drain stops the delegates running in the background here and waits for
// them, for at most within, so their last writes land before the process
// ends: false is one still stopping. The worker calls it once its workflows
// have stopped (worker.Drainer).
func (j *Job) Drain(within time.Duration) bool {
	j.executor.closeBackground()
	if j.stopBackground != nil {
		j.stopBackground()
	}
	return j.executor.waitBackgroundFor(within)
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
	// What was just taken over is restarted now, however young: the list holds
	// back a run made a moment ago, whose own start may be on its way. One that
	// does not restart is on a later sweep's list.
	for _, r := range taken {
		if run := db.ListUnstartedRunsRow(r); !slices.Contains(queued, run) {
			queued = append(queued, run)
		}
	}
	for _, r := range queued {
		if err := j.restart(r.ID, r.Attempt); err != nil {
			failed = append(failed, err)
		}
	}

	failed = append(failed, j.wakeParkedForLostDelegates(ctx)...)

	// Last: a try may wait on a provider for minutes, and runs already
	// queued should not wait behind it. A run a wake queues is enqueued
	// here, and one whose enqueue fails is restarted by a later sweep.
	return errors.Join(append(failed, j.wakeRoomWaits(ctx)...)...)
}

// wakeParkedForLostDelegates queues again each root parked for its
// delegates that nothing else will wake: a report whose wake was lost with
// its worker, no delegate left at work, or one whose worker stopped beating.
// Its resume reads the reports, or carries the lost one on. One woken
// meanwhile is no row, and fine.
func (j *Job) wakeParkedForLostDelegates(ctx context.Context) []error {
	parked, err := j.store.ListParkedWithLostDelegates(ctx, staleAfter.Seconds())
	if err != nil {
		return []error{fmt.Errorf("listing runs parked for lost delegates: %w", err)}
	}
	var failed []error
	for _, id := range parked {
		woke, ok, err := j.store.WakeParked(ctx, id)
		if err != nil {
			failed = append(failed, fmt.Errorf("waking run %s for its lost delegates: %w", id, err))
			continue
		}
		if !ok {
			continue
		}
		if err := j.resume(woke.ID, woke.Attempt); err != nil {
			failed = append(failed, err)
		}
	}
	return failed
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
	at := j.queue.place(j.dbos, id, attempt)
	if err := j.queue.putAt(j.dbos, j.dbos, id, attempt, at); err != nil {
		return err
	}
	if _, err := dbos.ResumeWorkflow[string](j.dbos, workflowID(id, attempt), dbos.WithResumeQueue(at.queue)); err != nil {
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
