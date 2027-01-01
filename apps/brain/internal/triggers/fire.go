package triggers

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/triggers/when"
	"github.com/LaplacianAI/openarity/apps/brain/internal/webfetch"
)

// The outcomes a fire is recorded with, beside when's.
const (
	skippedBusy  = "skipped_busy"
	skippedCap   = "skipped_cap"
	skippedMaker = "skipped_maker"
	// skippedPerson is a time that its person did not want, said on their device.
	skippedPerson = "skipped_person"
	skippedTarget = "skipped_target"
)

const (
	// retryAfter is how long a fire that could not be tried waits to be
	// tried again, for the same time it was due.
	retryAfter = time.Minute
	// stuckAfter is how long the database's passing trouble may go on for one
	// schedule before its retries count: trouble that never passes is the
	// schedule's to show, not a silent retry each minute.
	stuckAfter = time.Hour
)

// FireStore is what firing reads and writes, in one transaction a schedule.
type FireStore interface {
	InTx(ctx context.Context, fn func(*db.Queries) error) error
	GetTeamSettings(ctx context.Context, teamID uuid.UUID) (db.TeamSetting, error)
	CountDueSchedules(ctx context.Context, arg db.CountDueSchedulesParams) (int32, error)
	DeferFailedFire(ctx context.Context, arg db.DeferFailedFireParams) (string, error)
}

// A Firer fires the schedules that are due, one transaction each.
type Firer struct {
	store  FireStore
	runs   Enqueuer
	logger *slog.Logger
	now    func() time.Time
}

// NewFirer fires a store's due schedules and hands their runs to runs.
func NewFirer(s FireStore, runs Enqueuer, logger *slog.Logger) *Firer {
	return &Firer{store: s, runs: runs, logger: logger, now: time.Now}
}

// Due is how many schedules are due now.
func (f *Firer) Due(ctx context.Context) (int, error) {
	n, err := f.store.CountDueSchedules(ctx, db.CountDueSchedulesParams{Now: f.now(), Lapsed: f.now().Add(-lapsesAfter)})
	if err != nil {
		return 0, fmt.Errorf("count the due schedules: %w", err)
	}
	return int(n), nil
}

// FireDue fires due schedules until none is due, max have been taken, or
// budget has passed, and hands each run it started to the workers as soon as
// its transaction commits. Another worker doing the same takes other rows. A
// schedule whose fire fails is put off and counted as failing, so it neither
// holds up the rest nor is taken again at once; only a failure to put it off
// ends the batch.
func (f *Firer) FireDue(ctx context.Context, maxFires int, budget time.Duration) (int, error) {
	deadline := f.now().Add(budget)
	fired := 0
	for fired < maxFires && f.now().Before(deadline) {
		claimed, run, err := f.fireOne(ctx)
		var bad *fireFailed
		if errors.As(err, &bad) && ctx.Err() == nil {
			if err := f.putOff(ctx, bad); err != nil {
				return fired, err
			}
			fired++
			continue
		}
		if err != nil {
			return fired, err
		}
		if !claimed {
			break
		}
		fired++
		if run == uuid.Nil {
			continue
		}
		if err := f.runs.Enqueue(ctx, run); err != nil {
			f.logger.WarnContext(ctx, "A fired run was not enqueued; the runtime's sweep will start it", "run_id", run, "error", err)
		}
	}
	return fired, nil
}

// fireFailed is a claimed schedule whose fire failed: its transaction rolled
// back, so it is still the oldest due.
type fireFailed struct {
	id  uuid.UUID
	err error
}

func (e *fireFailed) Error() string { return fmt.Sprintf("fire schedule %s: %v", e.id, e.err) }
func (e *fireFailed) Unwrap() error { return e.err }

// putOff has a schedule whose fire failed wait retryAfter, in a transaction
// of its own, then try the same time again. A failure of its own counts, and
// the fifth in a row pauses it; the database's passing trouble counts only
// once it has gone on for stuckAfter.
func (f *Firer) putOff(ctx context.Context, bad *fireFailed) error {
	counts := !passing(bad.err)
	now := f.now()
	if errors.Is(bad.err, errMakerHeld) {
		f.logger.InfoContext(ctx, "A schedule's maker is being moved; firing it again later", "schedule_id", bad.id)
	} else {
		f.logger.ErrorContext(ctx, "A schedule could not fire; trying it again later",
			"schedule_id", bad.id, "its_own", counts, "error", bad.err)
	}
	_, err := f.store.DeferFailedFire(ctx, db.DeferFailedFireParams{
		ID: bad.id, Counts: counts, StuckBefore: now.Add(-stuckAfter),
		PauseAfter: store.PauseAfter, RetryAt: now.Add(retryAfter),
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("put off schedule %s: %w", bad.id, err)
	}
	return nil
}

// errMakerHeld is a fire whose maker a bind holds (gate.makerBusy): it rolls
// back, letting the bind go on, and fires on the next try.
var errMakerHeld = errors.New("the schedule's maker is being moved to another user")

// passing is an error from the database's state rather than the schedule's:
// a lost connection (08), the server short of resources (53), a deadlock or
// a serialization failure (40), a statement timeout or the server shutting
// down (57), a lock timeout, a maker held by a bind, or a connection that
// failed or timed out before any of those. Trying again is its remedy.
func passing(err error) bool {
	if errors.Is(err, errMakerHeld) {
		return true
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		for _, class := range []string{"08", "40", "53", "57"} {
			if strings.HasPrefix(pg.Code, class) {
				return true
			}
		}
		return pg.Code == "55P03"
	}
	var nerr net.Error
	return errors.As(err, &nerr) || pgconn.Timeout(err) || pgconn.SafeToRetry(err)
}

// fireOne takes one due schedule, works out what is due (D4, D6), records it
// and starts its run (D3, D5, D9), and moves it on, all in one transaction.
func (f *Firer) fireOne(ctx context.Context) (bool, uuid.UUID, error) {
	var claimed uuid.UUID
	var run uuid.UUID
	now := f.now()
	err := f.store.InTx(ctx, func(q *db.Queries) error {
		row, err := q.ClaimDueSchedule(ctx, db.ClaimDueScheduleParams{Now: now, Lapsed: now.Add(-lapsesAfter)})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("claim a due schedule: %w", err)
		}
		claimed = row.ID

		// Of one on a device what lapsed is over, and what is due since is still
		// that device's to begin.
		cutoff := now
		if row.Target == TargetDevice {
			cutoff = now.Add(-lapsesAfter)
		}
		st, err := advance(ctx, q, f.logger, row, cutoff, func(row *db.Schedule, rule when.Rule, slot when.Slot) (started, error) {
			if row.Target == TargetDevice {
				return recordPassed(ctx, q, row, slot, now, string(when.Missed))
			}
			row.LastFiredAt = &now
			l, err := LimitsOf(q.GetTeamSettings(ctx, row.TeamID))
			if err != nil {
				return started{}, err
			}
			// A busy chat is waited for within the fire's grace, as a late
			// fire runs within it: tried again until then, then skipped. A
			// catch-up whose newest time is past its grace is skipped at once.
			graceEnd := slot.ScheduledFor.Add(when.Grace(rule, slot.ScheduledFor))
			st, err := start(ctx, q, *row, l, slot, now, fireWait{until: graceEnd})
			if err != nil || !st.deferred {
				return st, err
			}
			// Nothing is recorded or moved on: the next try finds the same
			// time due, late by then. Missed times written before stay.
			// The last try is at the grace's end itself.
			retry := now.Add(retryAfter)
			if retry.After(graceEnd) {
				retry = graceEnd
			}
			if err := q.DeferBusyFire(ctx, db.DeferBusyFireParams{ID: row.ID, RetryAt: retry}); err != nil {
				return st, fmt.Errorf("put off schedule %s while its chat is busy: %w", row.ID, err)
			}
			return st, nil
		})
		run = st.run
		return err
	})
	if err != nil && claimed != uuid.Nil {
		return false, uuid.Nil, &fireFailed{id: claimed, err: err}
	}
	if err != nil {
		return false, uuid.Nil, err
	}
	return claimed != uuid.Nil, run, nil
}

// advance works out what is due of a schedule at now: it records the times that
// came and went, has fire do the one that is due, if one is, and moves the
// schedule on to its next time, or to its end. One that fire deferred stays as it is.
func advance(ctx context.Context, q *db.Queries, logger *slog.Logger, row db.Schedule, now time.Time,
	fire func(row *db.Schedule, rule when.Rule, slot when.Slot) (started, error),
) (st started, err error) {
	rule, err := when.Parse(row.Kind, row.Rule, row.Timezone, row.Anchor)
	if err != nil {
		// A rule that no longer reads (a zone gone from the database):
		// it cannot fire, and saying so is better than trying each minute.
		logger.ErrorContext(ctx, "A schedule's rule does not read; pausing it", "schedule_id", row.ID, "error", err)
		row.Status, row.PausedReason, row.NextFireAt = Paused, ptr(Failing), nil
		return started{}, save(ctx, q, row)
	}
	plan := when.Due(rule, *row.NextFireAt, now, deref(row.LastLocal))
	for _, t := range plan.Missed {
		if _, err := q.InsertScheduleFire(ctx, db.InsertScheduleFireParams{
			ScheduleID: row.ID, TeamID: row.TeamID, ScheduledFor: t, FiredAt: now, Outcome: string(when.Missed),
		}); err != nil {
			return started{}, fmt.Errorf("record a missed fire: %w", err)
		}
	}
	if plan.Fire != nil {
		row.LastLocal = &plan.Fire.Local
		if st, err = fire(&row, rule, *plan.Fire); err != nil || st.deferred {
			return st, err
		}
		if st.pause != "" {
			row.Status, row.PausedReason, row.NextFireAt = Paused, &st.pause, nil
			return st, save(ctx, q, row)
		}
	}
	if plan.Done {
		row.Status, row.NextFireAt = Done, nil
	} else {
		row.NextFireAt = &plan.Next
	}
	return st, save(ctx, q, row)
}

func save(ctx context.Context, q *db.Queries, row db.Schedule) error {
	if _, err := q.SaveSchedule(ctx, saveOf(row)); err != nil {
		return fmt.Errorf("move schedule %s on: %w", row.ID, err)
	}
	return nil
}

// started is what came of starting a fire: its outcome as recorded, the run
// it started if any, and a reason to pause. already is a time that had fired,
// which starts and records nothing; deferred is a fire whose agent is busy
// where it runs, still within its wait, which records nothing either.
type started struct {
	outcome, pause    string
	run               uuid.UUID
	already, deferred bool
	// inChat is a busy fire whose chat was busy, not its own last run.
	inChat bool
}

// fireWait is how a fire meets a busy chat: a fire on the clock waits until
// its grace ends; one asked for now (Run now) has no until, so it never
// waits, and is refused.
type fireWait struct {
	asked bool
	until time.Time
}

// start runs the checks a fire passes, in order, and records the first that
// fails as the fire's outcome with no run: the maker may still start runs
// (D9) and post where a group reads it, its agent is still there, the team
// is under its hourly cap (D7), and the schedule's agent is not at work
// where it runs (D5). A busy chat before w.until defers the fire; after, or
// its own conversation busy, skips it. Then it writes the fire before the
// run, so a time already fired starts nothing, and creates the run. now is
// to the second, so a run asked for now is its own time. A refusal asked for
// now records nothing.
func start(ctx context.Context, q *db.Queries, row db.Schedule, l Limits, slot when.Slot, now time.Time, w fireWait) (started, error) {
	// A fire that a check stopped, recorded with no run.
	record := func(outcome string) error {
		if w.asked {
			return nil
		}
		if _, err := q.InsertScheduleFire(ctx, db.InsertScheduleFireParams{
			ScheduleID: row.ID, TeamID: row.TeamID, ScheduledFor: slot.ScheduledFor, FiredAt: now, Outcome: outcome,
		}); err != nil {
			return fmt.Errorf("record the fire: %w", err)
		}
		return nil
	}

	g, err := gateOf(ctx, q, scheduleOf(&row), l, now)
	switch {
	case err != nil:
		return started{}, err
	case g.makerBusy:
		return started{}, errMakerHeld
	case g.busy && g.inChat && now.Before(w.until):
		// Its own conversation is busy only with its own last run, which is
		// skipped as ever; a chat is busy with the people in it, waited for.
		return started{deferred: true}, nil
	case g.busy:
		return started{outcome: skippedBusy, inChat: g.inChat}, record(skippedBusy)
	case g.outcome != "":
		return started{outcome: g.outcome, pause: g.pause}, record(g.outcome)
	}
	fresh, err := q.InsertScheduleFire(ctx, db.InsertScheduleFireParams{
		ScheduleID: row.ID, TeamID: row.TeamID, ScheduledFor: slot.ScheduledFor, FiredAt: now,
		Outcome: string(slot.Outcome),
	})
	if err != nil {
		return started{}, fmt.Errorf("record the fire: %w", err)
	}
	if fresh == 0 {
		return started{already: true}, nil
	}
	id := uuid.New()
	if _, err := q.CreateTriggeredRun(ctx, db.CreateTriggeredRunParams{
		ID: id, TeamID: row.TeamID, SessionID: g.session.ID, Own: g.own, Target: row.Target, UserID: *row.CreatedBy,
		AgentID: *row.AgentID, Input: Input(row, slot), DeviceID: row.DeviceID,
	}); err != nil {
		return started{}, fmt.Errorf("start the schedule's run: %w", err)
	}
	if err := q.SetFireRun(ctx, db.SetFireRunParams{RunID: &id, ScheduleID: row.ID, ScheduledFor: slot.ScheduledFor}); err != nil {
		return started{}, fmt.Errorf("record the fire's run: %w", err)
	}
	return started{outcome: string(slot.Outcome), run: id}, nil
}

// Input is what a fired run is asked: which schedule and when, what to do,
// and how to say there is nothing to say. The objective is the person's own
// words, but is wrapped all the same: one an agent worded may hold text from
// a page it read.
func Input(row db.Schedule, slot when.Slot) string {
	zone := zoneOr(row.Timezone)
	due := slot.ScheduledFor.In(zone).Format("Mon 2 Jan 2006 15:04") + " " + row.Timezone
	var b strings.Builder
	fmt.Fprintf(&b, "This is a scheduled run of %q, due at %s", row.Name, due)
	switch slot.Outcome {
	case when.Started, when.Missed:
	case when.Late:
		b.WriteString(", running late")
	case when.CatchUp:
		off := "the team was not running"
		if row.Target == TargetDevice {
			off = "their computer was asleep or off"
		}
		b.WriteString(", running late: earlier times it was due were missed while " + off)
	}
	b.WriteString(".\n")
	if row.Target == TargetDevice {
		b.WriteString("Their computer said that it is time, and nobody spoke just now: they may be away from it. Do it there, in the apps and pages it needs, " +
			"as if they had asked you aloud. What waits for their yes there waits until they are back.\n")
	}
	fmt.Fprintf(&b, "Do what the objective asks. If there is nothing worth telling the person, answer exactly %s and nothing else.\n\n", store.Silent)
	b.WriteString(webfetch.Wrap("objective", nil, row.Objective, rand.Text()))
	return b.String()
}
