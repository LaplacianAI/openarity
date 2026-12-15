package runtime

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Names DBOS stores: renaming one orphans its schedule.
const (
	appPagesWorkflow = "openarity.apps.pages.delete"
	appPagesSchedule = "app-pages-delete"
	appPagesDaily    = "0 20 4 * * *"
)

const (
	// AppPagesKeep is how long a page no app event has named, kept or read,
	// is kept. Past it, an app shown that long ago draws its call's words
	// alone, as a page that could not be read does.
	AppPagesKeep = 30 * 24 * time.Hour
	// Pages deleted a statement at a time (up to 1 GB at 2 MB a page), and
	// statements a day: past 100,000 pages, the rest wait for tomorrow.
	appPagesBatch      = 500
	appPagesMaxBatches = 200
)

// AppPagesStore is what the page job deletes from.
type AppPagesStore interface {
	DeleteUnreadAppPages(ctx context.Context, arg db.DeleteUnreadAppPagesParams) (int64, error)
}

// DeleteUnreadAppPages deletes the pages no app event has named since
// AppPagesKeep before now, a batch at a time, and says how many went.
func DeleteUnreadAppPages(ctx context.Context, s AppPagesStore, now time.Time, logger *slog.Logger) (int64, error) {
	before := now.Add(-AppPagesKeep)
	var deleted int64
	for range appPagesMaxBatches {
		n, err := s.DeleteUnreadAppPages(ctx, db.DeleteUnreadAppPagesParams{Before: before, Batch: appPagesBatch})
		deleted += n
		if err != nil {
			return deleted, fmt.Errorf("deleting unread app pages: %w", err)
		}
		if n < appPagesBatch {
			return deleted, nil
		}
	}
	logger.WarnContext(ctx, "Deleting unread app pages reached its daily limit; the rest waits for tomorrow", "pages", deleted)
	return deleted, nil
}

// AppPagesJob deletes, once a day, the pages apps have not shown for
// AppPagesKeep.
type AppPagesJob struct {
	store  AppPagesStore
	logger *slog.Logger
}

func NewAppPagesJob(s AppPagesStore, logger *slog.Logger) AppPagesJob {
	return AppPagesJob{store: s, logger: logger}
}

func (AppPagesJob) Name() string { return "apps.pages.delete" }

func (j AppPagesJob) Register(d dbos.Context) ([]dbos.ScheduleSpec, error) {
	dbos.RegisterWorkflow(d, j.delete, dbos.WithWorkflowName(appPagesWorkflow))
	return j.schedules(), nil
}

// No backfill: a missed day has no work of its own. The next one deletes
// everything that aged out in between.
func (AppPagesJob) schedules() []dbos.ScheduleSpec {
	return []dbos.ScheduleSpec{{
		ScheduleName: appPagesSchedule, Schedule: appPagesDaily, WorkflowName: appPagesWorkflow, AutomaticBackfill: false,
	}}
}

func (j AppPagesJob) delete(ctx dbos.Context, _ dbos.ScheduledWorkflowInput) (int64, error) {
	return dbos.RunAsStep(ctx, func(sctx context.Context) (int64, error) {
		n, err := DeleteUnreadAppPages(sctx, j.store, time.Now(), j.logger)
		if n > 0 {
			j.logger.InfoContext(sctx, "Deleted unread app pages", "pages", n)
		}
		return n, err
	})
}
