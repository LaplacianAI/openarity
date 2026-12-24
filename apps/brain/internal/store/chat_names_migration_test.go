package store

import (
	"testing"

	"github.com/google/uuid"
)

// 20261231095700_chat_names.sql, 20261231095800_said_of_self.sql,
// 20261231096000_validate_chat_names.sql, and before them.
const (
	chatNames       = 20261231095700
	saidOfSelf      = 20261231095800
	namesValidated  = 20261231096000
	beforeChatNames = 20261231095600
)

// A chat takes a name, and what someone said of themselves is marked as theirs
// where it was kept before there was a mark. Both go up, down and up again
// with the chats and the lines kept.
func TestChatNamesAndOwnWordsGoUpAndDown(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), beforeChatNames); err != nil {
		t.Fatalf("UpTo: %v", err)
	}
	team := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('names') RETURNING id`)
	raj := scalar[uuid.UUID](t, s, `INSERT INTO users (issuer, subject) VALUES ('dev', 'raj') RETURNING id`)
	tom := scalar[uuid.UUID](t, s, `INSERT INTO users (issuer, subject) VALUES ('dev', 'tom') RETURNING id`)
	channel := scalar[uuid.UUID](t, s, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'Acme') RETURNING id`, team)
	chat := scalar[uuid.UUID](t, s, `INSERT INTO chats (team_id, channel_id, provider_ref) VALUES ($1, $2, 'C1') RETURNING id`, team, channel)
	person := scalar[uuid.UUID](t, s, `INSERT INTO chat_people (chat_id, sender_ref, name) VALUES ($1, 'U1', 'Raj') RETURNING id`, chat)
	scalar[string](t, s, `INSERT INTO channel_senders (channel_id, sender_ref, user_id) VALUES ($1, 'U1', $2) RETURNING sender_ref`, channel, raj)
	for text, by := range map[string]uuid.UUID{"his own": raj, "of him": tom} {
		scalar[uuid.UUID](t, s, `INSERT INTO memories (team_id, scope, text, source, person_id, created_by) VALUES ($1, 'about', $2, 'run', $3, $4) RETURNING id`, team, text, person, by)
	}
	scalar[uuid.UUID](t, s, `INSERT INTO memories (team_id, scope, text, source, created_by) VALUES ($1, 'team', 'the team', 'person', $2) RETURNING id`, team, raj)

	for range 2 {
		if _, err := p.UpTo(t.Context(), chatNames); err != nil {
			t.Fatalf("up: %v", err)
		}
		if got := scalar[string](t, s, `SELECT name || missing_scopes::text FROM chats`); got != "{}" {
			t.Errorf("a chat kept before is named %q, want nothing known", got)
		}
		if _, err := s.pool.Exec(t.Context(), `UPDATE chats SET name = repeat('x', 129)`); err == nil {
			t.Error("a name of 129 characters was taken")
		}
		if _, err := p.UpTo(t.Context(), saidOfSelf); err != nil {
			t.Fatalf("up: %v", err)
		}
		if got := scalar[string](t, s, `SELECT string_agg(text, ',') FROM memories WHERE said_of_self`); got != "his own" {
			t.Errorf("marked as someone's own: %q", got)
		}
		if _, err := p.UpTo(t.Context(), namesValidated); err != nil {
			t.Fatalf("up: %v", err)
		}
		if got := scalar[int64](t, s, `SELECT count(*) FROM pg_constraint WHERE conname = 'chats_name_bounded' AND convalidated`); got != 1 {
			t.Error("the names' bound is not validated")
		}
		if got := scalar[int64](t, s, `SELECT count(*) FROM same_person WHERE person_id = $1`, person); got != 2 {
			t.Errorf("%d accounts of one person, want theirs, as itself and by who it is let in as", got)
		}
		if _, err := p.DownTo(t.Context(), beforeChatNames); err != nil {
			t.Fatalf("down: %v", err)
		}
		if got := scalar[int64](t, s, `SELECT (SELECT count(*) FROM memories) + (SELECT count(*) FROM chats)`); got != 4 {
			t.Errorf("%d rows after going down, want the 3 lines and the chat", got)
		}
	}
}
