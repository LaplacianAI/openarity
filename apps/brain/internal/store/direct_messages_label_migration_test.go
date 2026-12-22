package store

import (
	"testing"

	"github.com/google/uuid"
)

const directMessagesLabel = 20261231094700

// Saved labels lose the "Your" and get it back, on schedules and watchers,
// picked as a chat or opened by the bot. A label that only holds the words
// elsewhere, or is a channel's, stays.
func TestASavedDirectMessagesLabelIsTrueForAnyReader(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), earlierTriggerRuns); err != nil {
		t.Fatalf("UpTo(%d): %v", earlierTriggerRuns, err)
	}
	team := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('labelled') RETURNING id`)
	insert := map[string]string{
		"schedules": `INSERT INTO schedules (id, team_id, name, objective, kind, rule, anchor, timezone, status, next_fire_at, hub, target, target_label)
			VALUES (gen_random_uuid(), $1, $2, 'Plan.', 'every', '1h', now(), 'UTC', 'active', now() + interval '1 hour', true, $3, $4) RETURNING id`,
		"watchers": `INSERT INTO watchers (id, team_id, name, objective, source, hook_id, status, hub, target, target_label)
			VALUES (gen_random_uuid(), $1, $2, 'Look.', 'webhook', replace(gen_random_uuid()::text, '-', ''), 'active', true, $3, $4) RETURNING id`,
	}
	type saved struct {
		table, before, after string
		id                   uuid.UUID
	}
	var rows []saved
	for table, sql := range insert {
		for _, c := range []struct{ name, target, before, after string }{
			{"picked", "chat", "Acme · Your direct messages", "Acme · Direct messages"},
			{"opened", "direct", "Acme · Your direct messages", "Acme · Direct messages"},
			{"named so", "chat", "Us · Your direct messages · A group", "Us · Your direct messages · A group"},
			{"named so twice", "chat", "Us · Your direct messages · Your direct messages", "Us · Your direct messages · Direct messages"},
			{"a channel", "channel", "Acme · Your direct messages", "Acme · Your direct messages"},
			{"its own", "own", "", ""},
		} {
			id := scalar[uuid.UUID](t, s, sql, team, c.name, c.target, c.before)
			rows = append(rows, saved{table: table, before: c.before, after: c.after, id: id})
		}
	}
	check := func(step string, want func(saved) string) {
		t.Helper()
		for _, r := range rows {
			if got := scalar[string](t, s, `SELECT target_label FROM `+r.table+` WHERE id = $1`, r.id); got != want(r) {
				t.Errorf("%s: %s label %q, want %q", step, r.table, got, want(r))
			}
		}
	}
	after := func(r saved) string { return r.after }
	for _, step := range []string{"up", "up again"} {
		if _, err := p.UpTo(t.Context(), directMessagesLabel); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		check(step, after)
		if _, err := p.DownTo(t.Context(), earlierTriggerRuns); err != nil {
			t.Fatalf("down after %s: %v", step, err)
		}
		check("down after "+step, func(r saved) string { return r.before })
	}
}
