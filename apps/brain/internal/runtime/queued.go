package runtime

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

const (
	// A run still waiting for a slot this long after it was queued says so
	// (queuedLine), through a check on a queue of its own: the check is
	// quick, and must not wait behind the runs it reports on.
	QueuedWorkflow = "openarity.runtime.queued"
	queuedQueue    = "openarity-queued"
	// queuedPerWorker is as many checks as a worker runs at once: each is
	// one read of the queue and one insert, so a few keep up with a burst.
	queuedPerWorker = 4
	queuedAfter     = 5 * time.Second
	// A check that failed (the store or DBOS unreachable for a moment) is
	// tried again queuedRetries times, queuedRetryAfter apart and doubling:
	// about 7 s in all, past which the line would be stale anyway.
	queuedRetries    = 3
	queuedRetryAfter = time.Second
)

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
	}, dbos.WithStepMaxRetries(queuedRetries), dbos.WithStepBaseInterval(queuedRetryAfter))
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
			j.queue.warn(ctx, "queued line not kicked; the reply sweep will send it", id, err)
		}
	}
	return nil
}

// aheadOf is how many runs the run queue takes before a run's first attempt,
// and whether that attempt is still waiting in it: the order DBOS takes them
// in, the lowest priority first, then the oldest; one queued in the same
// instant is not counted. It reads every run waiting in the queue, once per
// check: runs wait there only while every slot is taken, so the list is the
// backlog, not the runs there have been. Nothing bounds it: a burst of N
// messages makes N checks that each read N rows, which is what it costs to
// say each its true place.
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
