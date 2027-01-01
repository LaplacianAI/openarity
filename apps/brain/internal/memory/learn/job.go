package learn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/memory/requests"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

const (
	// Stored state: a queued reading is found by these names.
	readQueue = "openarity-learning"
	// ReadWorkflow is a reading's, whose record holds what it found.
	ReadWorkflow = "openarity.memory.read"
	// readingsPerWorker is how many conversations a worker reads at once:
	// each is one model call nobody waits on.
	readingsPerWorker = 2

	sweepWorkflow = "openarity.memory.learn"
	sweepSchedule = "memory-learn"
	sweepCron     = "20 */10 * * * *"
	sweepPage     = 200

	// Within a try, a model that cannot be reached is asked this many times
	// more, waiting 5s up to 2 minutes.
	modelRetries = 5
	retryFirst   = 5 * time.Second
	retryLongest = 2 * time.Minute
	storeRetries = 3

	// idEvery is how often a stretch that failed is tried again: a workflow
	// id holds the span it was queued in, so the sweeps within one queue a
	// stretch once.
	idEvery = 4 * time.Hour
)

// Job reads conversations once they have gone quiet.
type Job struct {
	reader *Reader
	// enqueue queues a conversation's next stretch, and sort a fact found in
	// one; set once the job registers, and by tests.
	enqueue func(d db.ListDueReadingsRow, at time.Time) error
	sort    func(request uuid.UUID) error
}

// NewJob reads with r.
func NewJob(r *Reader) *Job { return &Job{reader: r} }

// Name is the job's name in the worker.
func (*Job) Name() string { return "learn" }

// Register names the job's queue, workflows and schedule.
func (j *Job) Register(d dbos.Context) ([]dbos.ScheduleSpec, error) {
	if j.reader == nil {
		return nil, errors.New("the learning job has no reader, so no conversation would be read")
	}
	if _, err := dbos.RegisterQueue(d, readQueue, dbos.WithWorkerConcurrency(readingsPerWorker)); err != nil {
		return nil, fmt.Errorf("registering the learning queue: %w", err)
	}
	dbos.RegisterWorkflow(d, j.read, dbos.WithWorkflowName(ReadWorkflow))
	dbos.RegisterWorkflow(d, j.sweep, dbos.WithWorkflowName(sweepWorkflow))
	j.enqueue = func(r db.ListDueReadingsRow, at time.Time) error { return enqueue(d, r, at) }
	j.sort = func(id uuid.UUID) error { return requests.Kick(d, id) }
	return []dbos.ScheduleSpec{j.schedule()}, nil
}

// No backfill: a missed tick has no work of its own; the next finds it.
func (*Job) schedule() dbos.ScheduleSpec {
	return dbos.ScheduleSpec{ScheduleName: sweepSchedule, Schedule: sweepCron, WorkflowName: sweepWorkflow, AutomaticBackfill: false}
}

func (j *Job) sweep(ctx dbos.Context, in dbos.ScheduledWorkflowInput) (string, error) {
	return dbos.RunAsStep(ctx, func(sctx context.Context) (string, error) {
		return in.ScheduledTime.UTC().Format(time.RFC3339), j.sweepOnce(sctx, in.ScheduledTime)
	})
}

// sweepOnce queues the next stretch of every conversation that is due. One
// with more than a stretch unread has the rest found by the next sweeps.
func (j *Job) sweepOnce(ctx context.Context, now time.Time) error {
	var failed []error
	after := uuid.Nil
	for {
		rows, err := due(ctx, j.reader.store, after, sweepPage)
		if err != nil {
			return errors.Join(append(failed, err)...)
		}
		for _, d := range rows {
			if err := j.enqueue(d, now); err != nil {
				failed = append(failed, err)
			}
		}
		if len(rows) < sweepPage {
			return errors.Join(failed...)
		}
		after = rows[len(rows)-1].ID
	}
}

// read reads one stretch and saves what it found, each a step of its own: a
// restart between them saves the same facts rather than asking again.
func (j *Job) read(ctx dbos.Context, input string) (string, error) {
	team, session, err := parseInput(input)
	if err != nil {
		return input, err
	}
	raw, failed := dbos.RunAsStep(ctx, func(sctx context.Context) (string, error) {
		found, err := j.reader.Read(sctx, session, team)
		if err != nil {
			return "", err
		}
		b, err := json.Marshal(found)
		return string(b), err
	}, dbos.WithStepName("read"), dbos.WithStepMaxRetries(modelRetries),
		dbos.WithStepBaseInterval(retryFirst), dbos.WithStepMaxInterval(retryLongest),
		dbos.WithStepRetryPredicate(func(err error) bool { return !requests.Final(err) && !errors.Is(err, context.Canceled) }))
	if failed != nil {
		if ctx.Err() != nil || errors.Is(failed, context.Canceled) {
			return input, failed // The worker is stopping: not the model's failure.
		}
		return dbos.RunAsStep(ctx, func(sctx context.Context) (string, error) {
			return input, j.reader.Failed(sctx, session, team, failed)
		}, dbos.WithStepName("count the failure"), dbos.WithStepMaxRetries(storeRetries))
	}
	return dbos.RunAsStep(ctx, func(sctx context.Context) (string, error) {
		return input, j.save(sctx, raw)
	}, dbos.WithStepName("save"), dbos.WithStepMaxRetries(storeRetries))
}

// save keeps a reading and has its facts sorted. A kick lost is the memory
// job's own sweep's to make good.
func (j *Job) save(ctx context.Context, raw string) error {
	var found Reading
	if err := json.Unmarshal([]byte(raw), &found); err != nil {
		return fmt.Errorf("reading what was found: %w", err)
	}
	added, err := j.reader.Save(ctx, found)
	if err != nil {
		return err
	}
	if !found.Done {
		j.reader.logger.InfoContext(ctx, "A conversation was read", "session", found.Session, "team", found.Team, "facts", len(added))
	}
	for _, id := range added {
		if err := j.sort(id); err != nil {
			j.reader.logger.WarnContext(ctx, "A found fact could not be queued at once; the sweep will", "request", id, "error", err)
		}
	}
	return nil
}

// workflowID is a stretch's reading queued at a time: one for each place the
// conversation was read to, and one more for each span it goes on failing.
func workflowID(d db.ListDueReadingsRow, at time.Time) string {
	return fmt.Sprintf("learn:%s:%d:%s", d.ID, d.ReadTo, at.UTC().Truncate(idEvery).Format("2006010215"))
}

func input(d db.ListDueReadingsRow) string { return d.TeamID.String() + ":" + d.ID.String() }

func parseInput(s string) (team, session uuid.UUID, err error) {
	t, rest, _ := strings.Cut(s, ":")
	if team, err = uuid.Parse(t); err == nil {
		session, err = uuid.Parse(rest)
	}
	if err != nil {
		return uuid.Nil, uuid.Nil, fmt.Errorf("the input %q is not team:conversation: %w", s, err)
	}
	return team, session, nil
}

func enqueue(c dbos.Client, d db.ListDueReadingsRow, at time.Time) error {
	_, err := dbos.Enqueue[string](c, readQueue, ReadWorkflow, input(d), dbos.WithEnqueueWorkflowID(workflowID(d, at)))
	if err != nil {
		return fmt.Errorf("queueing conversation %s to be read: %w", d.ID, err)
	}
	return nil
}
