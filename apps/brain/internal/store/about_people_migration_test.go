package store

import (
	"testing"

	"github.com/google/uuid"
)

// 20261231095400_about_people.sql, the one that validates it, and before both.
const (
	aboutPeople          = 20261231095400
	validatedAboutPeople = 20261231095600
	beforeAboutPeople    = 20261231095200
)

// What is known of someone in a chat goes up, down and up again: the memories
// and requests kept before stay, and those of people go with the column.
func TestAboutPeopleGoesUpAndDown(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), beforeAboutPeople); err != nil {
		t.Fatalf("UpTo: %v", err)
	}
	team := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('about') RETURNING id`)
	user := scalar[uuid.UUID](t, s, `INSERT INTO users (issuer, subject) VALUES ('dev', 'priya') RETURNING id`)
	scalar[uuid.UUID](t, s, `INSERT INTO memories (team_id, scope, text, source, always) VALUES ($1, 'team', 'kept', 'person', true) RETURNING id`, team)
	scalar[uuid.UUID](t, s, `INSERT INTO memory_requests (team_id, scope, text, user_id) VALUES ($1, 'user', 'kept', $2) RETURNING id`, team, user)
	channel := scalar[uuid.UUID](t, s, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'Acme') RETURNING id`, team)
	chat := scalar[uuid.UUID](t, s, `INSERT INTO chats (team_id, channel_id, provider_ref) VALUES ($1, $2, 'C1') RETURNING id`, team, channel)
	person := scalar[uuid.UUID](t, s, `INSERT INTO chat_people (chat_id, sender_ref, name) VALUES ($1, 'U1', 'Raj') RETURNING id`, chat)

	for range 2 {
		if _, err := p.UpTo(t.Context(), aboutPeople); err != nil {
			t.Fatalf("up: %v", err)
		}
		if _, err := p.UpTo(t.Context(), validatedAboutPeople); err != nil {
			t.Fatalf("validate: %v", err)
		}
		scalar[uuid.UUID](t, s, `INSERT INTO memories (team_id, scope, text, source, person_id) VALUES ($1, 'about', 'known', 'run', $2) RETURNING id`, team, person)
		scalar[uuid.UUID](t, s, `INSERT INTO memory_requests (team_id, scope, text, person_id) VALUES ($1, 'about', 'known', $2) RETURNING id`, team, person)
		for _, sql := range []string{
			`INSERT INTO memories (team_id, scope, text, source) VALUES ($1, 'about', 'of nobody', 'run')`,
			`INSERT INTO memories (team_id, scope, text, source, person_id, always) SELECT $1, 'about', 'always', 'run', id, true FROM chat_people`,
			`INSERT INTO memories (team_id, scope, text, source, person_id) SELECT $1, 'team', 'of someone', 'run', id FROM chat_people`,
			`INSERT INTO memory_requests (team_id, scope, text) VALUES ($1, 'about', 'of nobody')`,
		} {
			if _, err := s.pool.Exec(t.Context(), sql, team); err == nil {
				t.Errorf("%s was taken", sql)
			}
		}
		if _, err := p.DownTo(t.Context(), beforeAboutPeople); err != nil {
			t.Fatalf("down: %v", err)
		}
		for _, table := range []string{"memories", "memory_requests"} {
			if got := scalar[string](t, s, `SELECT string_agg(text, ',') FROM `+table); got != "kept" {
				t.Errorf("%s after going down = %q, want what was there before", table, got)
			}
		}
	}
}
