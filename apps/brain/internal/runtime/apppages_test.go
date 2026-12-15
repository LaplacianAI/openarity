package runtime

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// unreadPages deletes what it is told is left, a batch at a time.
type unreadPages struct {
	left int64
	err  error
	got  []db.DeleteUnreadAppPagesParams
}

func (u *unreadPages) DeleteUnreadAppPages(_ context.Context, arg db.DeleteUnreadAppPagesParams) (int64, error) {
	u.got = append(u.got, arg)
	n := min(u.left, int64(arg.Batch))
	u.left -= n
	return n, u.err
}

// Pages unread for AppPagesKeep are deleted a batch at a time until a batch
// comes back short.
func TestUnreadAppPagesAreDeletedUntilNoneAreLeft(t *testing.T) {
	t.Parallel()
	s := &unreadPages{left: appPagesBatch*2 + 3}
	now := time.Date(2026, 12, 15, 4, 20, 0, 0, time.UTC)

	n, err := DeleteUnreadAppPages(t.Context(), s, now, quietLogger())
	if err != nil || n != appPagesBatch*2+3 {
		t.Fatalf("deleted %d, %v; want every unread page", n, err)
	}
	if len(s.got) != 3 {
		t.Errorf("asked %d times, want 3", len(s.got))
	}
	for _, arg := range s.got {
		if !arg.Before.Equal(now.Add(-AppPagesKeep)) || arg.Batch != appPagesBatch {
			t.Errorf("asked %+v", arg)
		}
	}
}

// A day's work stops at its limit, and says so; the rest waits.
func TestDeletingUnreadAppPagesStopsAtItsDailyLimit(t *testing.T) {
	t.Parallel()
	s := &unreadPages{left: appPagesBatch * (appPagesMaxBatches + 5)}
	var log bytes.Buffer

	n, err := DeleteUnreadAppPages(t.Context(), s, time.Now(), slog.New(slog.NewTextHandler(&log, nil)))
	if err != nil || n != appPagesBatch*appPagesMaxBatches || len(s.got) != appPagesMaxBatches {
		t.Fatalf("deleted %d in %d batches, %v", n, len(s.got), err)
	}
	if !strings.Contains(log.String(), "daily limit") {
		t.Errorf("logged %q, want the limit named", log.String())
	}
}

// A batch that fails stops the day, with what was deleted before it.
func TestDeletingUnreadAppPagesStopsAtAFailure(t *testing.T) {
	t.Parallel()
	s := &unreadPages{err: errors.New("the database went away")}
	if _, err := DeleteUnreadAppPages(t.Context(), s, time.Now(), quietLogger()); err == nil || len(s.got) != 1 {
		t.Errorf("%v after %d batches, want the failure after one", err, len(s.got))
	}
}

// One daily schedule, by the names DBOS stores, in the six fields it reads.
func TestTheAppPagesJobRegistersOneDailySchedule(t *testing.T) {
	t.Parallel()
	specs := NewAppPagesJob(&unreadPages{}, quietLogger()).schedules()
	if len(specs) != 1 {
		t.Fatalf("%d schedules, want 1", len(specs))
	}
	s := specs[0]
	if s.ScheduleName != "app-pages-delete" || s.WorkflowName != "openarity.apps.pages.delete" || s.AutomaticBackfill {
		t.Errorf("schedule %+v", s)
	}
	parser := cron.NewParser(cron.Second | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)
	sched, err := parser.Parse(s.Schedule)
	if err != nil {
		t.Fatal(err)
	}
	from := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	first := sched.Next(from)
	if second := sched.Next(first); second.Sub(first) != 24*time.Hour {
		t.Errorf("runs at %v then %v, want once a day", first, second)
	}
}
