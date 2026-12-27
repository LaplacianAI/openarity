package store

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

// 20261231094700_direct_messages_label.sql, and the version before it.
const (
	directMessagesLabel       = 20261231094700
	beforeDirectMessagesLabel = 20261231094600
)

// Saved labels lose the "Your" and get it back, on schedules and watchers,
// picked as a chat or opened by the bot. A label that only holds the words
// elsewhere, or is a channel's, stays. Going back, one with no room for the
// word keeps the label it has.
func TestASavedDirectMessagesLabelIsTrueForAnyReader(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), beforeDirectMessagesLabel); err != nil {
		t.Fatalf("UpTo(%d): %v", beforeDirectMessagesLabel, err)
	}
	team := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('labelled') RETURNING id`)
	insert := map[string]string{
		"schedules": `INSERT INTO schedules (id, team_id, name, objective, kind, rule, anchor, timezone, status, next_fire_at, hub, target, target_label)
			VALUES (gen_random_uuid(), $1, $2, 'Plan.', 'every', '1h', now(), 'UTC', 'active', now() + interval '1 hour', true, $3, $4) RETURNING id`,
		"watchers": `INSERT INTO watchers (id, team_id, name, objective, source, hook_id, status, hub, target, target_label)
			VALUES (gen_random_uuid(), $1, $2, 'Look.', 'webhook', replace(gen_random_uuid()::text, '-', ''), 'active', true, $3, $4) RETURNING id`,
	}
	type saved struct {
		table, after, back string
		id                 uuid.UUID
	}
	// The longest name whose label still fits 200 with "Your", and one more.
	fits := strings.Repeat("é", 200-len([]rune(" · Your direct messages")))
	over := fits + "é"
	var rows []saved
	for table, sql := range insert {
		for _, c := range []struct{ name, target, before, after, back string }{
			{"picked", "chat", "Acme · Your direct messages", "Acme · Direct messages", "Acme · Your direct messages"},
			{"opened", "direct", "Acme · Your direct messages", "Acme · Direct messages", "Acme · Your direct messages"},
			{"named so", "chat", "Us · Your direct messages · A group", "Us · Your direct messages · A group", "Us · Your direct messages · A group"},
			{"named so twice", "chat", "Us · Your direct messages · Your direct messages", "Us · Your direct messages · Direct messages", "Us · Your direct messages · Your direct messages"},
			{"a channel", "channel", "Acme · Your direct messages", "Acme · Your direct messages", "Acme · Your direct messages"},
			{"its own", "own", "", "", ""},
			{"just fits", "chat", fits + " · Your direct messages", fits + " · Direct messages", fits + " · Your direct messages"},
			{"no room", "chat", over + " · Direct messages", over + " · Direct messages", over + " · Direct messages"},
		} {
			id := scalar[uuid.UUID](t, s, sql, team, c.name, c.target, c.before)
			rows = append(rows, saved{table: table, after: c.after, back: c.back, id: id})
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
		if _, err := p.DownTo(t.Context(), beforeDirectMessagesLabel); err != nil {
			t.Fatalf("down after %s: %v", step, err)
		}
		check("down after "+step, func(r saved) string { return r.back })
	}
}
