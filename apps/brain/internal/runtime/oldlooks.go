package runtime

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

// Names DBOS stores: renaming one orphans its schedule.
const (
	oldLooksWorkflow = "openarity.looks.forget"
	oldLooksSchedule = "looks-forget"
	oldLooksOften    = "15 */5 * * * *" // so that none is there for longer than WindowsKept and five minutes
)

// OldLooksStore is what the job deletes from.
type OldLooksStore interface {
	ForgetLooks(ctx context.Context, before time.Time) (int64, error)
}

// OldLooksJob deletes the windows that a run left for what comes next in its
// chat, once that is WindowsKept ago.
type OldLooksJob struct {
	store  OldLooksStore
	logger *slog.Logger
}

func NewOldLooksJob(s OldLooksStore, logger *slog.Logger) OldLooksJob {
	return OldLooksJob{store: s, logger: logger}
}

func (OldLooksJob) Name() string { return "looks.forget" }

func (j OldLooksJob) Register(d dbos.Context) ([]dbos.ScheduleSpec, error) {
	dbos.RegisterWorkflow(d, j.forget, dbos.WithWorkflowName(oldLooksWorkflow))
	return j.schedules(), nil
}

// No backfill: the next one deletes everything that aged out in between.
func (OldLooksJob) schedules() []dbos.ScheduleSpec {
	return []dbos.ScheduleSpec{{
		ScheduleName: oldLooksSchedule, Schedule: oldLooksOften, WorkflowName: oldLooksWorkflow, AutomaticBackfill: false,
	}}
}

func (j OldLooksJob) forget(ctx dbos.Context, _ dbos.ScheduledWorkflowInput) (int64, error) {
	return dbos.RunAsStep(ctx, func(sctx context.Context) (int64, error) { return j.once(sctx, time.Now()) })
}

func (j OldLooksJob) once(ctx context.Context, now time.Time) (int64, error) {
	n, err := j.store.ForgetLooks(ctx, now.Add(-WindowsKept))
	if err != nil {
		return 0, fmt.Errorf("deleting the windows of runs that are over: %w", err)
	}
	if n > 0 {
		j.logger.DebugContext(ctx, "Deleted windows of runs that are over", "windows", n)
	}
	return n, nil
}
