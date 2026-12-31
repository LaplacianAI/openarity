package runtime

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/robfig/cron/v3"
)

type oldLooks struct {
	before time.Time
	err    error
}

func (o *oldLooks) ForgetLooks(_ context.Context, before time.Time) (int64, error) {
	o.before = before
	return 2, o.err
}

// A window may hold anything, so it is there for as long as it may be of use, and no longer.
func TestOldWindowsAreDeleted(t *testing.T) {
	t.Parallel()
	s, now := &oldLooks{}, time.Now()
	j := NewOldLooksJob(s, quietLogger())
	if n, err := j.once(t.Context(), now); n != 2 || err != nil || !s.before.Equal(now.Add(-WindowsKept)) {
		t.Errorf("%d went that were there before %s, %v", n, s.before, err)
	}
	s.err = errors.New("connection refused")
	if _, err := j.once(t.Context(), now); !errors.Is(err, s.err) {
		t.Errorf("a failure is told as %v", err)
	}
	specs := j.schedules()
	if j.Name() != "looks.forget" || len(specs) != 1 || specs[0].ScheduleName != "looks-forget" || specs[0].WorkflowName != "openarity.looks.forget" || specs[0].AutomaticBackfill {
		t.Fatalf("schedules %+v", specs)
	}
	sched, err := cron.NewParser(cron.Second | cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow).Parse(specs[0].Schedule)
	if err != nil {
		t.Fatal(err)
	}
	first := sched.Next(now)
	if every := sched.Next(first).Sub(first); every != 5*time.Minute {
		t.Errorf("it runs every %s", every)
	}
}
