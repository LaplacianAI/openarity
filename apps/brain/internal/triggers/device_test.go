package triggers

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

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
	if _, err := d.says(t, long.ID, nine); KindOf(err) != Conflict {
		t.Errorf("for a time that is over: %v", err)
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

// "Not today" leaves out one time, and the next stays: an hourly one would lose a day if its device only said
// nothing.
func TestOneTimeIsLeftOut(t *testing.T) {
	t.Parallel()

	d := newDesk(t)
	v := d.daily(t, "Report")
	d.clock = nine
	call := DeviceCall{Team: d.team, Device: d.device, Schedule: v.ID, For: nine, Skip: true}
	if got, err := d.service.ItIsTime(t.Context(), call); err != nil || got.Run != uuid.Nil || got.Outcome != "missed" {
		t.Fatalf("ItIsTime = %+v, %v", got, err)
	}
	if got := d.fires(t, v.ID); got["missed"] != 1 || len(got) != 1 || d.runs.count() != 0 {
		t.Errorf("recorded %v, and %d runs began", got, d.runs.count())
	}
	if _, err := d.says(t, v.ID, nine); KindOf(err) != Conflict {
		t.Errorf("begun after all: %v", err)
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
