package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// maxTeamLoad caps what a team's runs going add to a new run's priority.
// Priority never ages: without a cap, a run queued behind twenty of its
// team's would sit at 21 and lose to every later run of a lighter team. At
// the cap a busy team's runs tie and go oldest first. It caps the rank, not
// the wait: a steady stream from lighter teams still goes first.
const maxTeamLoad = 8

// runQueue puts runs in the run queue, each in its place.
type runQueue struct {
	places Places
	logger *slog.Logger
}

// queuePlace is where a run's attempt goes, in which queue, and whether its
// queued check is worth queuing.
type queuePlace struct {
	queue    string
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
//
// A run that answers someone at their computer has a queue of its own
// (LiveQueue), at every attempt.
func (q runQueue) place(ctx context.Context, id uuid.UUID, attempt int32) queuePlace {
	at := queuePlace{queue: RunQueue, priority: 1, check: true}
	if q.places != nil {
		p, err := q.places.QueuePlace(ctx, id)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			at.check = false
		case err != nil:
			q.warn(ctx, "run queued at 1, and among all others: its team's runs could not be counted, nor who waits for it read", id, err)
		default:
			at.check = p.Says && !p.Live // the check looks in the run queue alone
			if p.Load > 0 {
				at.priority += uint(min(p.Load, maxTeamLoad)) //nolint:gosec // between 1 and maxTeamLoad
			}
			if p.Live {
				at.queue = LiveQueue
			}
		}
	}
	if attempt > 0 {
		at.priority, at.check = 0, false
	}
	return at
}

// put hands a run's attempt to the workers through c, in its place.
func (q runQueue) put(ctx context.Context, c dbos.Client, id uuid.UUID, attempt int32) error {
	return q.putAt(ctx, c, id, attempt, q.place(ctx, id, attempt))
}

// putAt hands a run's attempt to the workers through c, in a place, and
// queues its queued check to run after queuedAfter: the check waits in the
// database and holds no slot meanwhile. Both are keyed by the run, so
// putting it again, as the sweep does, queues neither twice. Only the run's
// own enqueue can fail the call: a check not queued loses its line, nothing
// more, and the caller would take it for the run lost.
func (q runQueue) putAt(ctx context.Context, c dbos.Client, id uuid.UUID, attempt int32, at queuePlace) error {
	if _, err := dbos.Enqueue[string](c, at.queue, RunWorkflow, id.String(),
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

// Enqueue hands a new run to the workers, as its first attempt, in its
// team's place.
func (q *Enqueuer) Enqueue(ctx context.Context, runID uuid.UUID) error {
	return q.queue.put(ctx, q.client, runID, 0)
}

// Resume hands a run that waited back to the workers, as its next attempt.
func (q *Enqueuer) Resume(ctx context.Context, runID uuid.UUID, attempt int32) error {
	return q.queue.put(ctx, q.client, runID, attempt)
}
