package main

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// fires makes a run one that a schedule or a watcher began.
func (w *handWorld) fires(t *testing.T, run uuid.UUID, by string) {
	t.Helper()
	switch by {
	case "schedule":
		w.exec(t, `
			WITH s AS (
				INSERT INTO schedules (id, team_id, created_by, name, objective, kind, rule, anchor, timezone, status, next_fire_at)
				VALUES (gen_random_uuid(), $1, $2, 'daily', 'o', 'every', '3600', now(), 'UTC', 'active', now() + interval '1 hour') RETURNING id)
			INSERT INTO schedule_fires (schedule_id, team_id, scheduled_for, outcome, run_id) SELECT id, $1, now(), 'started', $3 FROM s`,
			w.team, w.user, run)
	case "watcher":
		w.exec(t, `
			WITH s AS (
				INSERT INTO watchers (id, team_id, created_by, name, objective, source, hook_id, status)
				VALUES (gen_random_uuid(), $1, $2, 'deploys', 'o', 'webhook', 'hook-0123456789abcdef', 'active') RETURNING id)
			INSERT INTO watcher_checks (watcher_id, team_id, outcome, run_id) SELECT id, $1, 'changed', $3 FROM s`,
			w.team, w.user, run)
	}
}

// partOf is a run that does a part for another.
func (w *handWorld) partOf(t *testing.T, run uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	w.exec(t, `
		INSERT INTO runs (id, team_id, session_id, root_run_id, parent_run_id, parent_tool_call, depth, agent_id, agent_name, input)
		VALUES ($1, $2, $3, $4, $4, 'call-1', 1, $5, 'helper', 'x')`, id, w.team, w.session, run, w.agent)
	return id
}

// What is not known is no "they asked for it".
func TestARunThatIsNotIsAskedForByNobodyKnowsWhom(t *testing.T) {
	w := newHandWorld(t, "group", true)
	if is, err := w.store.RunUnasked(t.Context(), uuid.New()); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("of a run that is not it is said %v, %v; want no row", is, err)
	}
}

// tellsToGoOn is a word of their app that run reads.
func (w *handWorld) tellsToGoOn(t *testing.T, run uuid.UUID, unasked bool) {
	t.Helper()
	id, err := w.store.InsertMessage(t.Context(), db.InsertMessageParams{
		ChannelID: w.channel.ID, SessionID: w.session, UserID: w.user, ExternalID: uuid.NewString(), Text: "[From this computer] Go on.", Unasked: unasked,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.store.MarkMessageAsks(t.Context(), db.MarkMessageAsksParams{MessageID: id, RunID: run}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.store.ConsumeMessages(t.Context(), db.ConsumeMessagesParams{RunID: run, Only: &id}); err != nil {
		t.Fatal(err)
	}
}

// A person may be away while work goes on that they asked nobody for just then,
// so their computer is told which that is: what a schedule or a watcher began,
// and whatever it is handed on to, as it begins or while it is at work, and when
// the run that handed it on is over as well. What they asked for never is.
func TestAComputerIsToldWhatNobodyAskedFor(t *testing.T) {
	type runs map[string]uuid.UUID
	for name, c := range map[string]struct {
		does func(t *testing.T, w *handWorld) runs
		want map[string]bool
	}{
		"they asked, and it was handed on": {func(t *testing.T, w *handWorld) runs {
			t.Helper()
			w.post(t, w.run, 1, "Ledger, pay them.", "ledger")
			return runs{"first": w.run, "handed": w.deliver(t)[0]}
		}, map[string]bool{"first": false, "handed": false}},
		"a schedule began it": {func(t *testing.T, w *handWorld) runs {
			t.Helper()
			w.fires(t, w.run, "schedule")
			return runs{"first": w.run}
		}, map[string]bool{"first": true}},
		"a watcher began it": {func(t *testing.T, w *handWorld) runs {
			t.Helper()
			w.fires(t, w.run, "watcher")
			return runs{"first": w.run}
		}, map[string]bool{"first": true}},
		"it was handed on, and is over": {func(t *testing.T, w *handWorld) runs {
			t.Helper()
			w.fires(t, w.run, "schedule")
			w.post(t, w.run, 1, "Ledger, pay them.", "ledger")
			w.finish(t, w.run)
			handed := w.deliver(t)[0]
			w.post(t, handed, 1, "Scout, tell them.", "scout")
			w.finish(t, handed)
			return runs{"handed": handed, "handed again": w.deliver(t)[0]}
		}, map[string]bool{"handed": true, "handed again": true}},
		"one at work for them was handed it, and hands on": {func(t *testing.T, w *handWorld) runs {
			t.Helper()
			theirs := w.ledgerRun(t, "queued")
			w.fires(t, w.run, "schedule")
			w.post(t, w.run, 1, "Ledger, pay them.", "ledger")
			w.deliver(t)
			w.finish(t, w.run)
			w.exec(t, `DELETE FROM agent_steers`) // it read them
			w.post(t, theirs, 1, "Scout, tell them.", "scout")
			return runs{"theirs": theirs, "handed": w.deliver(t)[0]}
		}, map[string]bool{"theirs": true, "handed": true}},
		"one that waited for its person was handed it": {func(t *testing.T, w *handWorld) runs {
			t.Helper()
			theirs := w.ledgerRun(t, "waiting")
			w.fires(t, w.run, "schedule")
			w.post(t, w.run, 1, "Ledger, pay them.", "ledger")
			w.deliver(t)
			return runs{"theirs": theirs}
		}, map[string]bool{"theirs": true}},
		"one at work for them ended before it read it": {func(t *testing.T, w *handWorld) runs {
			t.Helper()
			theirs := w.ledgerRun(t, "queued")
			w.fires(t, w.run, "schedule")
			w.post(t, w.run, 1, "Ledger, pay them.", "ledger")
			w.deliver(t)
			return runs{"next": w.finish(t, theirs), "theirs": theirs}
		}, map[string]bool{"next": true, "theirs": false}},
		"who does a part of it": {func(t *testing.T, w *handWorld) runs {
			t.Helper()
			fired := w.ledgerRun(t, "waiting")
			w.fires(t, fired, "schedule")
			return runs{"a part of it": w.partOf(t, fired), "a part of theirs": w.partOf(t, w.run)}
		}, map[string]bool{"a part of it": true, "a part of theirs": false}},
		"they said yes to a step of it, and it is handed on": {func(t *testing.T, w *handWorld) runs {
			t.Helper()
			w.tellsToGoOn(t, w.run, true)
			w.post(t, w.run, 1, "Ledger, pay them.", "ledger")
			handed := w.deliver(t)[0]
			w.finish(t, w.run)
			return runs{"goes on": w.run, "handed": handed}
		}, map[string]bool{"goes on": true, "handed": true}},
		"their app tells what they asked for to go on": {func(t *testing.T, w *handWorld) runs {
			t.Helper()
			w.tellsToGoOn(t, w.run, false)
			return runs{"goes on": w.run, "beside": w.ledgerRun(t, "queued")}
		}, map[string]bool{"goes on": false, "beside": false}},
		"another goes on beside it": {func(t *testing.T, w *handWorld) runs {
			t.Helper()
			w.fires(t, w.run, "schedule")
			return runs{"theirs": w.ledgerRun(t, "queued")}
		}, map[string]bool{"theirs": false}},
		"what they asked for was handed to it": {func(t *testing.T, w *handWorld) runs {
			t.Helper()
			fired := w.ledgerRun(t, "queued")
			w.fires(t, fired, "schedule")
			w.post(t, w.run, 1, "Ledger, pay them.", "ledger")
			w.deliver(t)
			return runs{"fired": fired, "theirs": w.run}
		}, map[string]bool{"fired": true, "theirs": false}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newHandWorld(t, "group", true)
			got := c.does(t, w)
			for which, want := range c.want {
				if is, err := w.store.RunUnasked(t.Context(), got[which]); err != nil || is != want {
					t.Errorf("%s (%s) is said to be asked for by nobody: %v, %v; want %v", which, got[which], is, err, want)
				}
			}
		})
	}
}

// hears has their app tell Scout that work goes on which nobody asked for, as
// POST /device/say does, and is what became of it.
func (m lostMac) hears(t *testing.T) gateway.Delivered {
	t.Helper()
	got, err := gateway.NewInbox(inbox{m.w.store.Store}, &resumes{}, discardLogger()).DeliverOne(t.Context(),
		gateway.Channel{ID: m.w.channel.ID, TeamID: m.w.team, BotID: &m.w.scoutBot, AgentID: &m.w.scout},
		gateway.Delivery{
			UserID: m.w.user, Device: &m.ID, Notice: true, Unasked: true, Called: []string{"scout"},
			Inbound: gateway.Inbound{
				ExternalID: uuid.NewString(), Author: gateway.Author{Ref: "u-1"}, Session: gateway.Session{Ref: "g-1", Kind: gateway.SessionDirect},
				Text: "[From this computer] Go on.",
			},
		})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// It is the run that reads it which goes on with such work, whether it begins
// one, comes to one at work, is read by who does a part for that one, or is
// left for the next.
func TestWorkNobodyAskedForIsThatOfWhoeverReadsOfIt(t *testing.T) {
	reads := func(t *testing.T, w *handWorld, run uuid.UUID) {
		t.Helper()
		if _, err := w.store.ConsumeMessages(t.Context(), db.ConsumeMessagesParams{RunID: run}); err != nil {
			t.Fatal(err)
		}
	}
	is := func(t *testing.T, w *handWorld, run uuid.UUID, want bool, when string) {
		t.Helper()
		if got, err := w.store.RunUnasked(t.Context(), run); err != nil || got != want {
			t.Errorf("%s: said to be asked for by nobody: %v, %v; want %v", when, got, err, want)
		}
	}
	comes := func(t *testing.T) (*handWorld, lostMac) {
		t.Helper()
		w := newHandWorld(t, "group", true)
		mac := w.lostMac(t)
		if got := mac.hears(t); got.Steered != w.run {
			t.Fatalf("%+v, want it read by the run at work, %s", got, w.run)
		}
		is(t, w, w.run, false, "before it is read")
		return w, mac
	}
	t.Run("one at work reads it", func(t *testing.T) {
		w, _ := comes(t)
		reads(t, w, w.run)
		is(t, w, w.run, true, "once it is read")
	})
	t.Run("who does a part of it reads it", func(t *testing.T) {
		w, _ := comes(t)
		part := w.partOf(t, w.run)
		reads(t, w, part)
		is(t, w, part, true, "the part")
		is(t, w, w.run, true, "the whole")
	})
	t.Run("one at work ends before it reads it", func(t *testing.T) {
		w, _ := comes(t)
		next := w.finish(t, w.run)
		if next == uuid.Nil {
			t.Fatal("nobody goes on")
		}
		reads(t, w, next)
		is(t, w, next, true, "the next")
		is(t, w, w.run, false, "the one before it")
	})
	t.Run("none is at work", func(t *testing.T) {
		w := newHandWorld(t, "group", true)
		mac := w.lostMac(t)
		w.finish(t, w.run)
		got := mac.hears(t)
		if got.Run == uuid.Nil {
			t.Fatalf("%+v, want it to begin a run", got)
		}
		reads(t, w, got.Run)
		is(t, w, got.Run, true, "the one it begins")
		is(t, w, w.run, false, "the one before it")
	})
}
