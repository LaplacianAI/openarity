package schedules

import (
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/cli/internal/cli"
	"github.com/LaplacianAI/openarity/apps/cli/internal/client"
	"github.com/LaplacianAI/openarity/apps/cli/internal/command/trigger"
)

func whenSays(w client.ScheduleWhen, zone string) string {
	switch w.Kind {
	case client.Every:
		if w.EverySeconds != nil {
			return "every " + trigger.LengthSays(*w.EverySeconds)
		}
	case client.Cron:
		if w.Cron != nil {
			return cli.Safe(*w.Cron)
		}
	case client.At:
		if w.At != nil {
			return "once, " + trigger.In(*w.At, zone)
		}
	}
	return cli.Safe(string(w.Kind))
}

func nextSays(s client.Schedule) string {
	switch {
	case s.NextFireAt != nil:
		return trigger.In(*s.NextFireAt, s.Timezone)
	case len(s.Upcoming) > 0 && s.Status == client.ScheduleStatusProposed:
		return "once confirmed"
	}
	return "-"
}

// lateFrom is how long after it was due a fire is worth saying so: under it,
// it is the wait for the next tick.
const lateFrom = 2 * time.Minute

// fireNote is what a fire's outcome does not say: how late its run started,
// and that its chat was what was busy.
func fireNote(f client.ScheduleFire, inChat func() bool) string {
	if f.Outcome == client.ScheduleFireOutcomeSkippedBusy && inChat() {
		return "the chat stayed busy"
	}
	if late := f.FiredAt.Sub(f.ScheduledFor); f.RunID != nil && late >= lateFrom {
		return trigger.LengthSays(int64(late.Round(time.Minute)/time.Second)) + " late"
	}
	return ""
}

func upcomingSays(s client.Schedule) string {
	times := make([]string, 0, len(s.Upcoming))
	for _, at := range s.Upcoming {
		times = append(times, trigger.In(at, s.Timezone))
	}
	return strings.Join(times, ", ")
}
