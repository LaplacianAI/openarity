package main

import (
	"testing"

	"github.com/google/uuid"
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
