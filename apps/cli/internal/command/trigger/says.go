package trigger

import (
	"context"
	"regexp"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/cli/internal/cli"
	"github.com/LaplacianAI/openarity/apps/cli/internal/client"
	"github.com/LaplacianAI/openarity/apps/cli/internal/output/printer"
)

// ShownTime is how a time reads in a table.
const ShownTime = "Mon 2 Jan 15:04"

// In is t in zone as a person reads it; UTC when this machine does not know
// the zone.
func In(t time.Time, zone string) string {
	if loc, err := time.LoadLocation(zone); err == nil {
		t = t.In(loc)
	} else {
		t = t.UTC()
	}
	return t.Format(ShownTime)
}

// LengthSays is a length in seconds as a person says it: 90m, 2h, 1d.
func LengthSays(sec int64) string {
	d := time.Duration(sec) * time.Second
	switch {
	case d%(24*time.Hour) == 0:
		return strconv.FormatInt(int64(d/(24*time.Hour)), 10) + "d"
	case d%time.Hour == 0:
		return strconv.FormatInt(int64(d/time.Hour), 10) + "h"
	case d%time.Minute == 0:
		return strconv.FormatInt(int64(d/time.Minute), 10) + "m"
	}
	return d.String()
}

// found is why the brain paused a watcher that looks for one thing.
const found = "found"

// Failed is why the brain paused a schedule that kept failing.
const Failed = "5 failed runs in a row"

// PausedSays is why one is paused, as a person says it. failing is what its
// failing means.
func PausedSays(reason, failing string) string {
	if reason == found {
		return "it found what it was looking for"
	}
	switch client.SchedulePausedReason(reason) {
	case client.ByPerson:
		return "by a person"
	case client.Failing:
		return "after " + failing
	case client.MakerCannotRun:
		return "its maker may no longer run it, or post where it answers"
	case client.MakerGone:
		return "its maker left the team"
	case client.NoAgent:
		return "it has no agent to run it"
	case client.DeviceGone:
		return "the device it runs on was signed out"
	}
	return cli.Safe(reason)
}

// StatusSays is a status for a list, saying when what still would run has no
// agent to run it.
func StatusSays(opts *cli.Options, status string, agent *uuid.UUID) string {
	says := cli.Safe(status)
	if agent == nil && !ended(status) {
		says += opts.Styles.Muted.Render(" · needs an agent")
	}
	return says
}

// ended is a status nothing starts again from.
func ended(status string) bool {
	return status == string(client.ScheduleStatusDone) || status == string(client.ScheduleStatusDeleted)
}

// Command is the command that does verb to one, for a person to copy, such as
// `oa schedules update acme digest`. noun is "schedules" or "watchers", and
// team is as the person gave it.
func Command(noun, team, name string, id uuid.UUID) func(verb string) string {
	return func(verb string) string { return "oa " + noun + " " + verb + " " + team + " " + Typed(name, id) }
}

// MakerLost is what a maker who cannot start one again did, or lost.
const MakerLost = "left, or may no longer run it or post where it answers"

// MakerRow says that one's maker cannot start it again, and what is left to
// do then, when the brain says so (stuck): an admin takes it over, if it can
// be handed on (can). If not, it is its maker's alone, for as long as there is
// one (maker) who may be let run it again.
func MakerRow(table *printer.Table, opts *cli.Options, maker *uuid.UUID, stuck, can *bool, command func(verb string) string) {
	if !is(stuck) {
		return
	}
	var then string
	switch {
	case is(can):
		then = "an admin takes it over: " + command("take-over")
	case maker == nil:
		then = "it answered them alone, so nobody can take it over: " + command("delete")
	default:
		then = "it answers them alone, so only they can resume it, once they may again; or " + command("delete")
	}
	table.Row("maker", MakerLost, opts.Styles.Muted.Render(then))
}

func is(b *bool) bool { return b != nil && *b }

// AgentRow is the agent one runs, or how its maker, who alone may, gives it
// one: whoever takes it over, when its maker cannot start it again (stuck),
// and nobody when it cannot be handed on either (can) and they are gone (maker).
func AgentRow(table *printer.Table, opts *cli.Options, id *uuid.UUID, name *string, status string, maker *uuid.UUID, stuck, can *bool, command func(verb string) string) {
	if id == nil {
		if ended(status) || (is(stuck) && !is(can) && maker == nil) {
			table.Row("agent", "none", "")
			return
		}
		who := "its maker chooses one: "
		if is(stuck) && is(can) {
			who = "whoever takes it over chooses one: "
		}
		how := who + command("update") + " --agent NAME"
		if status == string(client.ScheduleStatusPaused) {
			how += ", then resume it"
		}
		table.Row("agent", "none yet", opts.Styles.Muted.Render(how))
		return
	}
	if name == nil {
		table.Row("agent", id.String(), "")
		return
	}
	table.Row("agent", cli.Safe(*name), opts.Styles.Muted.Render(id.String()))
}

// Typed is how one is named in a command a person may copy: by its name when
// that is one plain word, else by its id.
func Typed(name string, id uuid.UUID) string {
	if plainWord.MatchString(name) {
		return name
	}
	return id.String()
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// InChat is whether its runs are in a chat's conversation rather than its
// own. The conversation itself says so: a channel's top level is a chat on
// some platforms, and a chat that was closed is one no longer. Where that
// cannot be read, it is whether it answers in a chat.
func InChat(ctx context.Context, api *client.ClientWithResponses, team client.TeamID, t client.ScheduleTarget, session uuid.UUID) bool {
	if t.Kind == client.ScheduleTargetKindOwn {
		return false
	}
	s, err := cli.Result(api.GetSessionWithResponse(ctx, team, session))
	if err != nil {
		return t.Kind != client.ScheduleTargetKindChannel
	}
	return s.ScheduleID == nil && s.WatcherID == nil
}

// AnswersRows are where one answers, with the conversation its runs are in,
// and its own while runs from before it ran in its chat are still there.
func AnswersRows(table *printer.Table, opts *cli.Options, t client.ScheduleTarget, session uuid.UUID, earlier *uuid.UUID) {
	table.Row("answers", WhereSays(t), opts.Styles.Muted.Render("session "+session.String()))
	if earlier != nil {
		table.Row("earlier runs", "some are still in its own conversation", opts.Styles.Muted.Render("session "+earlier.String()))
	}
}

// WhereSays is where one answers.
func WhereSays(t client.ScheduleTarget) string {
	if t.Kind == client.ScheduleTargetKindOwn {
		return "its own conversation"
	}
	if t.Label != nil && *t.Label != "" {
		return cli.Safe(*t.Label)
	}
	return cli.Safe(string(t.Kind))
}
