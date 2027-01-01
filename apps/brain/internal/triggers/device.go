package triggers

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/triggers/when"
)

// A schedule on a device is done there: an app or a page of its maker's is
// opened and worked, as when they say it aloud. The device keeps the time, as
// it may be asleep or without a network when that comes, and as only it knows
// whether its person is in the middle of something. It says that it is time, and
// the run begins, once for each time. What the times are is worked out here, so
// a device needs to know no rule, and nothing here knows what kind of device it is.

const (
	// lapsesAfter is how late a device may begin what was due while it was
	// asleep or off. After that the time is recorded as missed.
	lapsesAfter = 24 * time.Hour
	// clockSkew is how far the device's clock may be ahead of ours.
	clockSkew = time.Minute
)

// A DeviceSchedule is one that is done on a device, with its next time, or paused
// with none.
type DeviceSchedule = db.ListDeviceSchedulesRow

// DeviceSchedules is what is done on a device, the next first and the paused last.
func (s *Service) DeviceSchedules(ctx context.Context, device uuid.UUID) ([]DeviceSchedule, error) {
	rows, err := s.store.ListDeviceSchedules(ctx, device)
	if err != nil {
		return nil, fmt.Errorf("list a device's schedules: %w", err)
	}
	return rows, nil
}

// A DeviceCall is a device saying that it is time for one of its schedules:
// which time it means, and the window in front there, which the run is shown.
type DeviceCall struct {
	Team, Device, Schedule uuid.UUID
	For                    time.Time
	// Skip is that its person does not want it this time: nothing begins, and
	// it moves on to its next.
	Skip    bool
	Screen  string
	Picture []byte
}

// Begun is what came of that: the run, or none and why, in the words of a
// fire's outcome.
type Begun struct {
	Run     uuid.UUID
	Outcome string
}

// ItIsTime begins the run of a schedule on the device that says so. The same
// time said again, after a lost connection, is answered with what it led to.
// One that its agent, or its maker, is not free for yet is refused as Unavailable:
// the device says it again, until it lapses.
func (s *Service) ItIsTime(ctx context.Context, c DeviceCall) (Begun, error) {
	l, err := s.limits(ctx, c.Team)
	if err != nil {
		return Begun{}, err
	}
	var out Begun
	fresh := false
	err = s.store.InTx(ctx, func(q *db.Queries) error {
		// The device first: its sign-out takes the two in this order.
		if _, err := q.HoldLinkedDevice(ctx, c.Device); errors.Is(err, pgx.ErrNoRows) {
			return refuse(NotFound, "no such schedule on this device")
		} else if err != nil {
			return fmt.Errorf("hold the device: %w", err)
		}
		row, err := q.LockSchedule(ctx, db.LockScheduleParams{ID: c.Schedule, TeamID: c.Team})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("lock the schedule: %w", err)
		}
		if err != nil || row.DeviceID == nil || *row.DeviceID != c.Device {
			return refuse(NotFound, "no such schedule on this device")
		}
		if row.Status != Active || !row.NextFireAt.Equal(c.For) {
			out, err = ledTo(ctx, q, row.ID, c.For)
			return err
		}
		now := s.now()
		if early := c.For.Sub(now); early > clockSkew {
			return refuse(Conflict, "it is not time yet")
		} else if early > 0 {
			now = c.For
		}
		out = Begun{Outcome: string(when.Missed)}
		if _, err := advance(ctx, q, s.logger, row, now, func(row *db.Schedule, _ when.Rule, slot when.Slot) (started, error) {
			switch {
			case c.Skip:
				out.Outcome = skippedPerson
				return recordPassed(ctx, q, row, slot, now, skippedPerson)
			case now.Sub(slot.ScheduledFor) > lapsesAfter: // the clock here did not come to it yet
				return recordPassed(ctx, q, row, slot, now, string(when.Missed))
			}
			row.LastFiredAt = &now
			st, err := start(ctx, q, *row, l, slot, now, fireWait{until: c.For.Add(lapsesAfter)})
			switch {
			case errors.Is(err, errMakerHeld):
				return st, refuse(Unavailable, "the person who made this schedule is being moved to another user; try again in a moment")
			case err != nil:
				return st, err
			case st.deferred:
				return st, refuse(Unavailable, "its agent is at work in the chat; try again when it has finished")
			}
			out, fresh = Begun{Run: st.run, Outcome: st.outcome}, st.run != uuid.Nil
			return st, nil
		}); err != nil {
			return err
		}
		// Of very many that passed only the newest are recorded. The one it asked for is
		// one of them always, for it to be answered the same if it asks again.
		if _, err := q.InsertScheduleFire(ctx, db.InsertScheduleFireParams{
			ScheduleID: row.ID, TeamID: row.TeamID, ScheduledFor: c.For, FiredAt: now, Outcome: string(when.Missed),
		}); err != nil {
			return fmt.Errorf("record the time it was asked for: %w", err)
		}
		if !fresh || c.Screen == "" {
			return nil
		}
		if err := q.ShowComputer(ctx, db.ShowComputerParams{RunID: out.Run, Screen: c.Screen, Picture: c.Picture}); err != nil {
			return fmt.Errorf("keep the window in front: %w", err)
		}
		return nil
	})
	if err != nil {
		return Begun{}, err
	}
	if fresh {
		if err := s.runs.Enqueue(ctx, out.Run); err != nil {
			s.logger.WarnContext(ctx, "A device's run was not enqueued; the runtime's sweep will start it", "run_id", out.Run, "error", err)
		}
	}
	return out, nil
}

// SwitchOnDevice pauses a schedule on the device that it is done on, or resumes
// it: its person does so there. One that is so already stays as it is.
func (s *Service) SwitchOnDevice(ctx context.Context, team, user, device, schedule uuid.UUID, on bool) error {
	who, ref := Who{Team: team, User: user}, Ref{ID: schedule}
	v, err := s.Schedule(ctx, who, ref)
	if err != nil && KindOf(err) != NotFound {
		return err
	}
	if err != nil || v.DeviceID == nil || *v.DeviceID != device {
		return refuse(NotFound, "no such schedule on this device")
	}
	switch {
	case on == (v.Status == Active):
		return nil
	case on:
		_, err = s.Resume(ctx, who, ref)
	default:
		_, err = s.Pause(ctx, who, ref)
	}
	return err
}

// ledTo is what a time led to that a schedule is past already.
func ledTo(ctx context.Context, q *db.Queries, schedule uuid.UUID, at time.Time) (Begun, error) {
	is, err := q.FireOfTime(ctx, db.FireOfTimeParams{ScheduleID: schedule, ScheduledFor: at})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Begun{}, refuse(Conflict, "this schedule is not due at that time; read the list again")
	case err != nil:
		return Begun{}, fmt.Errorf("read what that time led to: %w", err)
	case is.RunID != nil: // which may be over by now
		return Begun{Run: *is.RunID, Outcome: string(when.Started)}, nil
	case is.CaughtUpRun != nil:
		return Begun{Run: *is.CaughtUpRun, Outcome: string(when.CatchUp)}, nil
	case is.CaughtUp != "":
		return Begun{Outcome: is.CaughtUp}, nil
	}
	return Begun{Outcome: is.Outcome}, nil
}

// recordPassed records a time of a schedule that its device did not begin, and why.
func recordPassed(ctx context.Context, q *db.Queries, row *db.Schedule, slot when.Slot, now time.Time, outcome string) (started, error) {
	if _, err := q.InsertScheduleFire(ctx, db.InsertScheduleFireParams{
		ScheduleID: row.ID, TeamID: row.TeamID, ScheduledFor: slot.ScheduledFor, FiredAt: now, Outcome: outcome,
	}); err != nil {
		return started{}, fmt.Errorf("record a time its device let pass: %w", err)
	}
	st, linked := started{outcome: outcome}, false
	if row.DeviceID != nil {
		var err error
		if linked, err = q.DeviceIsLinked(ctx, *row.DeviceID); err != nil {
			return started{}, fmt.Errorf("check the device of a time that passed: %w", err)
		}
	}
	if !linked { // signed out, or its row is gone: nothing will ever begin it
		st.pause = DeviceGone
	}
	return st, nil
}

// placeDevice is the caller's own device, and their chat on its channel, which is
// one on all their devices. The agent answers there, so it has a bot there.
func (s *Service) placeDevice(ctx context.Context, who Who, t Target, sp *speaker) (*placed, error) {
	d, err := s.store.GetLinkedDevice(ctx, db.GetLinkedDeviceParams{ID: t.DeviceID, TeamID: who.Team, UserID: who.User})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, refuse(Invalid, "that is no device of yours that is linked to this team")
	}
	if err != nil {
		return nil, fmt.Errorf("read the device: %w", err)
	}
	as := sp.on(d.ChannelID)
	if as.is == noBot {
		return nil, sp.noBotOn(d.ChannelName)
	}
	return &placed{
		target: TargetDevice, label: clipped(d.Name, maxLabel), channel: d.ChannelID, device: &d.ID,
		ref: who.User.String(), kind: string(gateway.SessionDirect), user: &who.User, bot: as.own(),
	}, nil
}

// deviceLinked refuses to start one whose device nobody can begin it on.
func deviceLinked(ctx context.Context, q *db.Queries, t trigger) error {
	if t.target != TargetDevice {
		return nil
	}
	if t.device != nil {
		_, err := q.HoldLinkedDevice(ctx, *t.device)
		if err == nil {
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("check the device of the %s: %w", t.noun, err)
		}
	}
	return refuse(Conflict, "the device this %s runs on is signed out; delete it and make another", t.noun)
}
