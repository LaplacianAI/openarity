package triggers

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/triggers/when"
)

// desk is the maker with a device of theirs linked, on a channel where quill
// has a bot, and mute has none.
type desk struct {
	*world
	channel, device, mute uuid.UUID
}

func newDesk(t *testing.T) *desk {
	t.Helper()
	d := &desk{world: newWorld(t)}
	d.scan(t, &d.channel, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'device', 'Openarity app') RETURNING id`, d.team)
	d.exec(t, `INSERT INTO bots (id, team_id, channel_id, name, agent_id) VALUES (gen_random_uuid(), $1, $2, 'Quill', $3)`, d.team, d.channel, quill)
	d.scan(t, &d.mute, `INSERT INTO agents (id, team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES (gen_random_uuid(), $1, 'mute', 'test/model', 1024, 'react', 5) RETURNING id`, d.team)
	d.device = d.link(t, d.maker, "Dana's laptop")
	return d
}

func (d *desk) link(t *testing.T, who uuid.UUID, name string) (id uuid.UUID) {
	t.Helper()
	d.scan(t, &id, `INSERT INTO devices (team_id, channel_id, user_id, name, platform, key_hash, linked_at, last_seen_at)
		VALUES ($1, $2, $3, $4, 'linux', decode(md5(random()::text), 'hex'), now(), now()) RETURNING id`, d.team, d.channel, who, name)
	return id
}

func (d *desk) signsOut(t *testing.T, device uuid.UUID) {
	t.Helper()
	d.exec(t, `UPDATE devices SET spent_key_hash = key_hash, key_hash = NULL, signed_out_at = now() WHERE id = $1`, device)
}

// daily is a schedule on the device, due at nine each day.
func (d *desk) daily(t *testing.T, name string) ScheduleView {
	t.Helper()
	return d.make(t, ScheduleInput{
		AgentID: quill, Name: name, Objective: "Export the report.", When: When{Kind: when.Cron, Cron: "0 9 * * *"},
		Target: Target{Kind: TargetDevice, DeviceID: d.device},
	})
}

func (d *desk) says(t *testing.T, id uuid.UUID, at time.Time) (Begun, error) {
	t.Helper()
	return d.service.ItIsTime(t.Context(), DeviceCall{Team: d.team, Device: d.device, Schedule: id, For: at, Screen: "App: Reports.", Picture: []byte{0xff, 0xd8}})
}

func nextIs(s DeviceSchedule, at time.Time) bool {
	return s.NextFireAt != nil && s.NextFireAt.Equal(at)
}

var nine = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

// A schedule on a device begins when that says it is time, and never by the clock
// here: the device may be asleep, or its person in the middle of something. The
// run works that device, sees the window in front, and answers in the chat there.
func TestADeviceBeginsItsSchedule(t *testing.T) {
	t.Parallel()

	d := newDesk(t)
	v := d.daily(t, "Report")
	if v.Target != TargetDevice || v.TargetLabel != "Dana's laptop" || v.DeviceID == nil || *v.DeviceID != d.device {
		t.Fatalf("made %+v", v.Schedule)
	}
	list, err := d.service.DeviceSchedules(t.Context(), d.device)
	if err != nil || len(list) != 1 || list[0].Name != "Report" || list[0].AgentName != "quill" || !nextIs(list[0], nine) {
		t.Fatalf("the device is to begin %+v, %v", list, err)
	}
	if _, err := d.says(t, v.ID, nine); KindOf(err) != Conflict {
		t.Errorf("half an hour early: %v", err)
	}
	d.clock = nine.Add(20 * time.Second)
	if n, err := d.firer.FireDue(t.Context(), 10, time.Minute); err != nil || n != 0 {
		t.Fatalf("the clock here began %d, %v", n, err)
	}

	got, err := d.says(t, v.ID, nine)
	if err != nil || got.Run == uuid.Nil || got.Outcome != "started" {
		t.Fatalf("ItIsTime = %+v, %v", got, err)
	}
	var device, user uuid.UUID
	var input, screen, ref, provider string
	d.scan(t, &device, `SELECT device_id FROM runs WHERE id = $1`, got.Run)
	d.scan(t, &input, `SELECT input FROM runs WHERE id = $1`, got.Run)
	d.scan(t, &screen, `SELECT screen FROM looks WHERE run_id = $1 AND look = '' AND picture IS NOT NULL`, got.Run)
	d.scan(t, &user, `SELECT s.user_id FROM runs r JOIN sessions s ON s.id = r.session_id AND s.schedule_id IS NULL WHERE r.id = $1`, got.Run)
	d.scan(t, &ref, `SELECT s.provider_ref FROM runs r JOIN sessions s ON s.id = r.session_id WHERE r.id = $1`, got.Run)
	d.scan(t, &provider, `SELECT c.provider FROM runs r JOIN sessions s ON s.id = r.session_id JOIN channels c ON c.id = s.channel_id WHERE r.id = $1`, got.Run)
	if device != d.device || user != d.maker || ref != d.maker.String() || provider != "device" || screen != "App: Reports." {
		t.Errorf("it works %s for %s in the chat %s on %s, and sees %q", device, user, ref, provider, screen)
	}
	if !strings.Contains(input, "Export the report.") || !strings.Contains(input, "may be away") {
		t.Errorf("it is asked %q", input)
	}
	if d.runs.count() != 1 {
		t.Errorf("%d runs were handed to the workers", d.runs.count())
	}

	// The answer got lost, and it says so again.
	again, err := d.says(t, v.ID, nine)
	if err != nil || again.Run != got.Run || d.runs.count() != 1 {
		t.Errorf("said again: %+v, %v, and %d runs", again, err, d.runs.count())
	}
	if list, _ := d.service.DeviceSchedules(t.Context(), d.device); len(list) != 1 || !nextIs(list[0], nine.Add(24*time.Hour)) {
		t.Errorf("next it is to begin %+v", list)
	}
}

// Only its own device begins one, and only while it is linked.
func TestNoOtherDeviceBeginsIt(t *testing.T) {
	t.Parallel()

	d := newDesk(t)
	v := d.daily(t, "Report")
	d.clock = nine
	mine := d.device
	for name, device := range map[string]uuid.UUID{
		"another of theirs": d.link(t, d.maker, "Phone"), "somebody else's": d.link(t, d.other, "Laptop"), "none": uuid.New(),
	} {
		d.device = device
		if _, err := d.says(t, v.ID, nine); KindOf(err) != NotFound {
			t.Errorf("%s: %v", name, err)
		}
		if list, err := d.service.DeviceSchedules(t.Context(), device); err != nil || len(list) != 0 {
			t.Errorf("%s is to begin %+v, %v", name, list, err)
		}
	}
	d.device = mine
	in := hourly("elsewhere")
	other := d.make(t, in)
	if _, err := d.says(t, other.ID, *other.NextFireAt); KindOf(err) != NotFound {
		t.Errorf("one that is on no device: %v", err)
	}

	d.signsOut(t, d.device)
	if _, err := d.says(t, v.ID, nine); KindOf(err) != NotFound {
		t.Errorf("signed out: %v", err)
	}
	got, err := d.service.Schedule(t.Context(), d.who(), Ref{ID: v.ID})
	if err != nil || got.Status != Paused || deref(got.PausedReason) != DeviceGone || got.NextFireAt != nil {
		t.Errorf("once its device is signed out it is %s for %q, %v", got.Status, deref(got.PausedReason), err)
	}
	_, err = d.service.Resume(t.Context(), d.who(), Ref{ID: v.ID})
	kindIs(t, err, Conflict, "signed out")
	if d.runs.count() != 0 {
		t.Errorf("%d runs began", d.runs.count())
	}
}

// A device that slept says it late, and the newest of what passed runs. After a day the time is over, and
// recorded so, whether or not the device ever comes back.
func TestADeviceThatSlept(t *testing.T) {
	t.Parallel()

	d := newDesk(t)
	late := d.daily(t, "Late")
	d.clock = nine.Add(5 * time.Hour)
	if got, err := d.says(t, late.ID, nine); err != nil || got.Run == uuid.Nil || got.Outcome != "catch_up" {
		t.Errorf("five hours late: %+v, %v", got, err)
	}

	d.clock = nine.Add(-30 * time.Minute)
	long := d.daily(t, "Long")
	d.clock = nine.Add(25 * time.Hour)
	if n, err := d.firer.Due(t.Context()); err != nil || n != 1 {
		t.Errorf("%d lapsed, %v; want the one", n, err)
	}
	if n, err := d.firer.FireDue(t.Context(), 10, time.Minute); err != nil || n != 1 {
		t.Fatalf("FireDue took %d, %v", n, err)
	}
	if got := d.fires(t, long.ID); got["missed"] != 1 || len(got) != 1 {
		t.Errorf("what it let pass is %v, want the first missed, and not the one of an hour ago", got)
	}
	list, err := d.service.DeviceSchedules(t.Context(), d.device)
	if err != nil || !slices.ContainsFunc(list, func(s DeviceSchedule) bool { return s.ID == long.ID && nextIs(s, nine.Add(24*time.Hour)) }) {
		t.Errorf("next it is to begin %+v, %v", list, err)
	}
	if got, err := d.says(t, long.ID, nine); err != nil || got.Run != uuid.Nil || got.Outcome != "missed" {
		t.Errorf("for a time that is over: %+v, %v", got, err)
	}
	d.exec(t, `UPDATE runs SET status = 'succeeded', finished_at = now()`)
	if got, err := d.says(t, long.ID, nine.Add(24*time.Hour)); err != nil || got.Run == uuid.Nil || got.Outcome != "late" {
		t.Errorf("for the one of an hour ago: %+v, %v", got, err)
	}
	if d.runs.count() != 2 {
		t.Errorf("%d runs began, want two", d.runs.count())
	}

	// Its device's row is gone, as with its channel: nothing ever begins it.
	d.exec(t, `DELETE FROM runs`)
	d.exec(t, `DELETE FROM devices WHERE id = $1`, d.device)
	d.clock = nine.Add(80 * time.Hour)
	if _, err := d.firer.FireDue(t.Context(), 10, time.Minute); err != nil {
		t.Fatalf("FireDue: %v", err)
	}
	if got, err := d.service.Schedule(t.Context(), d.who(), Ref{ID: long.ID}); err != nil || got.Status != Paused || deref(got.PausedReason) != DeviceGone {
		t.Errorf("with its device gone it is %s for %q, %v", got.Status, deref(got.PausedReason), err)
	}
}

// What a device says of a time that the schedule is past is answered with what that time led to, and never with
// the run of another one.
func TestATimeIsAnsweredWithItsOwn(t *testing.T) {
	t.Parallel()

	d := newDesk(t)
	v := d.daily(t, "Report")
	day := 24 * time.Hour
	d.clock = nine
	if _, err := d.service.ItIsTime(t.Context(), DeviceCall{Team: d.team, Device: d.device, Schedule: v.ID, For: nine, Skip: true}); err != nil {
		t.Fatal(err)
	}
	d.clock = nine.Add(day)
	second, err := d.says(t, v.ID, d.clock)
	if err != nil || second.Run == uuid.Nil {
		t.Fatalf("the second day: %+v, %v", second, err)
	}
	d.finish(t, second.Run, "succeeded", "Done.")
	d.clock = nine.Add(4*day + time.Hour) // the third and the fourth day passed, and the newest is caught up
	third, err := d.says(t, v.ID, nine.Add(2*day))
	if err != nil || third.Run == uuid.Nil || third.Outcome != "late" && third.Outcome != "catch_up" {
		t.Fatalf("days later: %+v, %v", third, err)
	}
	for name, c := range map[string]struct {
		at      time.Time
		run     uuid.UUID
		outcome string
	}{
		"the one that was left out":   {nine, uuid.Nil, "skipped_person"},
		"one that ran, and is over":   {nine.Add(day), second.Run, "started"},
		"one caught up with a later":  {nine.Add(2 * day), third.Run, "catch_up"},
		"the later one that ran then": {nine.Add(4 * day), third.Run, "started"},
	} {
		if got, err := d.says(t, v.ID, c.at); err != nil || got.Run != c.run || got.Outcome != c.outcome {
			t.Errorf("%s: %+v, %v, want %s %s", name, got, err, c.run, c.outcome)
		}
	}
	if _, err := d.says(t, v.ID, nine.Add(-day)); KindOf(err) != Conflict {
		t.Errorf("one that never was: %v", err)
	}
}

// Of very many times that passed not all are recorded, and yet the one that the device asked for is answered the
// same when it asks again: with the run that began, or why none did.
func TestTheSameAnswerForATimeLongAgo(t *testing.T) {
	t.Parallel()

	d := newDesk(t)
	hours := d.make(t, ScheduleInput{
		AgentID: quill, Name: "Hourly", Objective: "Look.", When: When{Kind: when.Every, Every: time.Hour},
		Target: Target{Kind: TargetDevice, DeviceID: d.device},
	})
	first := *hours.NextFireAt
	d.clock = first.Add(23*time.Hour + time.Minute)
	got, err := d.says(t, hours.ID, first)
	if err != nil || got.Run == uuid.Nil {
		t.Fatalf("ItIsTime = %+v, %v", got, err)
	}
	if again, err := d.says(t, hours.ID, first); err != nil || again.Run != got.Run || d.runs.count() != 1 {
		t.Errorf("said again: %+v, %v, want the run %s", again, err, got.Run)
	}

	days := d.make(t, ScheduleInput{
		AgentID: quill, Name: "Twice", Objective: "Look.", When: When{Kind: when.Every, Every: 6 * time.Hour},
		Target: Target{Kind: TargetDevice, DeviceID: d.device},
	})
	from := *days.NextFireAt
	d.clock = from.Add(13 * time.Hour)
	call := DeviceCall{Team: d.team, Device: d.device, Schedule: days.ID, For: from, Skip: true}
	for range 2 {
		if got, err := d.service.ItIsTime(t.Context(), call); err != nil || got.Run != uuid.Nil || got.Outcome != "skipped_person" {
			t.Errorf("not wanted: %+v, %v", got, err)
		}
	}
}

// A time that is over a day old is missed, also where the device says it before the clock here came to it.
func TestADayLateIsMissed(t *testing.T) {
	t.Parallel()

	d := newDesk(t)
	v := d.make(t, ScheduleInput{
		AgentID: quill, Name: "Report", Objective: "Export it.", When: When{Kind: when.Cron, Cron: "0 9 1 * *"}, // once a month
		Target: Target{Kind: TargetDevice, DeviceID: d.device},
	})
	d.clock = nine.Add(24*time.Hour + time.Minute)
	if got, err := d.says(t, v.ID, nine); err != nil || got.Run != uuid.Nil || got.Outcome != "missed" || d.runs.count() != 0 {
		t.Errorf("a day and a minute late: %+v, %v, and %d runs", got, err, d.runs.count())
	}
	if list, err := d.service.DeviceSchedules(t.Context(), d.device); err != nil || len(list) != 1 || !list[0].NextFireAt.After(d.clock) {
		t.Errorf("next it is to begin %+v, %v", list, err)
	}
}

// A sign-out that is on its way is waited for: else what is made or resumed meanwhile stays active on a device
// that is signed out, and is missed each time for ever.
func TestNoneIsActiveOnADeviceThatSignsOut(t *testing.T) {
	t.Parallel()

	for name, does := range map[string]func(d *desk, v ScheduleView) error{
		"resumed": func(d *desk, v ScheduleView) error {
			_, err := d.service.Resume(t.Context(), d.who(), Ref{ID: v.ID})
			return err
		},
		"made": func(d *desk, _ ScheduleView) error {
			_, err := d.service.CreateSchedule(t.Context(), d.who(), Origin{}, ScheduleInput{
				AgentID: quill, Name: "Another", Objective: "Export it.", When: When{Kind: when.Cron, Cron: "0 9 * * *"},
				Target: Target{Kind: TargetDevice, DeviceID: d.device},
			})
			return err
		},
		"a watcher made": func(d *desk, _ ScheduleView) error {
			_, err := d.service.CreateWatcher(t.Context(), d.who(), Origin{}, WatcherInput{
				Name: "Export", Objective: "Tell me.", Source: SourceWindow, Place: "Editor",
				AgentID: quill, Target: Target{Kind: TargetDevice, DeviceID: d.device},
			})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			d := newDesk(t)
			v := d.daily(t, "Report")
			if _, err := d.service.Pause(t.Context(), d.who(), Ref{ID: v.ID}); err != nil {
				t.Fatal(err)
			}
			out, err := pgx.Connect(t.Context(), d.dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = out.Close(t.Context()) }()
			tx, err := out.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(t.Context(), `UPDATE devices SET spent_key_hash = key_hash, key_hash = NULL, signed_out_at = now() WHERE id = $1`, d.device); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- does(d, v) }()
			for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				var waits bool
				d.scan(t, &waits, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock')`)
				if waits {
					break
				}
				select {
				case err := <-done:
					t.Fatalf("it did not wait for the sign-out: %v", err)
				default:
				}
				if time.Now().After(end) {
					t.Fatal("it neither waits nor ends")
				}
			}
			if err := tx.Commit(t.Context()); err != nil {
				t.Fatal(err)
			}
			kindIs(t, <-done, Conflict, "signed out")
			if n := d.count(t, `SELECT (SELECT count(*) FROM schedules WHERE status = 'active') + (SELECT count(*) FROM watchers WHERE status = 'active')`); n != 0 {
				t.Errorf("%d are active on a device that is signed out", n)
			}
		})
	}
}

// One that is active all the same is paused as its time lapses, and what a run on that device hands on goes nowhere.
func TestASignedOutDeviceIsNoticed(t *testing.T) {
	t.Parallel()

	d := newDesk(t)
	v := d.daily(t, "Report")
	d.clock = nine
	got, err := d.says(t, v.ID, nine)
	if err != nil || got.Run == uuid.Nil {
		t.Fatalf("ItIsTime = %+v, %v", got, err)
	}
	if out, err := d.store.FromSignedOutDevice(t.Context(), got.Run); err != nil || out {
		t.Errorf("while it is linked: %v, %v", out, err)
	}
	d.signsOut(t, d.device)
	if out, err := d.store.FromSignedOutDevice(t.Context(), got.Run); err != nil || !out {
		t.Errorf("once it is signed out: %v, %v", out, err)
	}
	d.exec(t, `UPDATE schedules SET status = 'active', paused_reason = NULL, next_fire_at = $2 WHERE id = $1`, v.ID, nine.Add(24*time.Hour))
	d.clock = nine.Add(49 * time.Hour)
	if _, err := d.firer.FireDue(t.Context(), 10, time.Minute); err != nil {
		t.Fatalf("FireDue: %v", err)
	}
	if got, err := d.service.Schedule(t.Context(), d.who(), Ref{ID: v.ID}); err != nil || got.Status != Paused || deref(got.PausedReason) != DeviceGone {
		t.Errorf("it is %s for %q, %v", got.Status, deref(got.PausedReason), err)
	}
}

// "Not today" leaves out one time, and the next stays: an hourly one would lose a day if its device only said
// nothing.
func TestOneTimeIsLeftOut(t *testing.T) {
	t.Parallel()

	d := newDesk(t)
	v := d.daily(t, "Report")
	d.clock = nine
	call := DeviceCall{Team: d.team, Device: d.device, Schedule: v.ID, For: nine, Skip: true}
	if got, err := d.service.ItIsTime(t.Context(), call); err != nil || got.Run != uuid.Nil || got.Outcome != "skipped_person" {
		t.Fatalf("ItIsTime = %+v, %v", got, err)
	}
	if got := d.fires(t, v.ID); got["skipped_person"] != 1 || len(got) != 1 || d.runs.count() != 0 {
		t.Errorf("recorded %v, and %d runs began", got, d.runs.count())
	}
	if got, err := d.says(t, v.ID, nine); err != nil || got.Run != uuid.Nil || got.Outcome != "skipped_person" {
		t.Errorf("begun after all: %+v, %v", got, err)
	}
	if list, err := d.service.DeviceSchedules(t.Context(), d.device); err != nil || len(list) != 1 || !nextIs(list[0], nine.Add(24*time.Hour)) {
		t.Errorf("next it is to begin %+v, %v", list, err)
	}
}

// While its agent is at work in the chat the device is to say it again, and no time is lost by that.
func TestItIsSaidAgainOnceItsAgentIsFree(t *testing.T) {
	t.Parallel()

	d := newDesk(t)
	first, second := d.daily(t, "First"), d.daily(t, "Second")
	d.clock = nine
	got, err := d.says(t, first.ID, nine)
	if err != nil {
		t.Fatalf("ItIsTime: %v", err)
	}
	if _, err := d.says(t, second.ID, nine); KindOf(err) != Unavailable {
		t.Fatalf("while its agent works: %v", err)
	}
	if n := d.fires(t, second.ID); len(n) != 0 {
		t.Errorf("recorded %v", n)
	}
	d.finish(t, got.Run, "succeeded", "Done.")
	if got, err := d.says(t, second.ID, nine); err != nil || got.Run == uuid.Nil {
		t.Errorf("once it is free: %+v, %v", got, err)
	}
}

// One is made for a device of one's own, by an agent that has a voice there, and is given to nobody else.
func TestWhoMayMakeOneOnADevice(t *testing.T) {
	t.Parallel()

	d := newDesk(t)
	in := ScheduleInput{AgentID: quill, Name: "Report", Objective: "Export it.", When: When{Kind: when.Every, Every: time.Hour}}
	for name, c := range map[string]struct {
		target Target
		agent  uuid.UUID
		says   string
	}{
		"somebody else's":       {Target{Kind: TargetDevice, DeviceID: d.link(t, d.other, "Laptop")}, quill, "no device of yours"},
		"none named":            {Target{Kind: TargetDevice}, quill, "no device of yours"},
		"an agent not on there": {Target{Kind: TargetDevice, DeviceID: d.device}, d.mute, "bot"},
	} {
		in.Target, in.AgentID = c.target, c.agent
		if _, err := d.service.CreateSchedule(t.Context(), d.who(), Origin{}, in); KindOf(err) != Invalid || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	v := d.daily(t, "Mine")
	_, err := d.service.RunNow(t.Context(), d.who(), Ref{ID: v.ID})
	kindIs(t, err, Conflict, "Dana's laptop")
	if handsOn(scheduleOf(&v.Schedule), false) {
		t.Error("it can be given to somebody whose device it is not")
	}
}

// An agent makes one from the computer it works, and nowhere else.
func TestAnAgentSchedulesWorkAtTheComputerItWorks(t *testing.T) {
	t.Parallel()

	on := heldRun{ToolRun: ToolRun{Device: ptr(uuid.New())}}
	if got, err := on.scheduleTarget(TargetDevice); err != nil || got.Kind != TargetDevice || got.DeviceID != *on.Device {
		t.Errorf("at a computer: %+v, %v", got, err)
	}
	if _, err := (heldRun{}).scheduleTarget(TargetDevice); KindOf(err) != Invalid {
		t.Errorf("at none: %v", err)
	}
	if _, err := on.targetOf(TargetDevice); KindOf(err) != Invalid {
		t.Errorf("a watcher: %v", err)
	}
	const offered = `"device"`
	if !strings.Contains(scheduleSchema(true, true), offered) || strings.Contains(scheduleSchema(true, false), offered) || strings.Contains(watchSchema(true, false), offered) {
		t.Error("it is offered where it is not to be had, or not where it is")
	}
}

// Its person switches one off on the device, where it stays in the list with no time, and on again. No other
// device switches it.
func TestOneIsSwitchedOffOnItsDevice(t *testing.T) {
	t.Parallel()

	d := newDesk(t)
	v := d.daily(t, "Report")
	flips := func(device uuid.UUID, on bool) error {
		return d.service.SwitchOnDevice(t.Context(), d.team, d.maker, device, v.ID, on)
	}
	if err := flips(d.link(t, d.maker, "Phone"), false); KindOf(err) != NotFound {
		t.Errorf("from another device: %v", err)
	}
	if err := d.service.SwitchOnDevice(t.Context(), d.team, d.other, d.device, v.ID, false); KindOf(err) != NotFound {
		t.Errorf("as somebody else: %v", err)
	}
	for range 2 { // the second time it is so already
		if err := flips(d.device, false); err != nil {
			t.Fatalf("off: %v", err)
		}
	}
	list, err := d.service.DeviceSchedules(t.Context(), d.device)
	if err != nil || len(list) != 1 || list[0].Status != Paused || list[0].NextFireAt != nil {
		t.Errorf("switched off the list has %+v, %v", list, err)
	}
	d.clock = nine.Add(time.Hour)
	if _, err := d.says(t, v.ID, nine); KindOf(err) != Conflict {
		t.Errorf("it begins though it is off: %v", err)
	}
	for range 2 {
		if err := flips(d.device, true); err != nil {
			t.Fatalf("on: %v", err)
		}
	}
	if list, err := d.service.DeviceSchedules(t.Context(), d.device); err != nil || len(list) != 1 || !nextIs(list[0], nine.Add(24*time.Hour)) {
		t.Errorf("switched on the list has %+v, %v", list, err)
	}
}
