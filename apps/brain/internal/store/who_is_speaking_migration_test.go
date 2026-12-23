package store

import (
	"testing"

	"github.com/google/uuid"
)

// 20261231094900_who_is_speaking.sql, and the version before it.
const (
	whoIsSpeaking       = 20261231094900
	beforeWhoIsSpeaking = 20261231094800
)

// A message kept with no name reads as its writer's account in the
// conversation, and as nobody going back.
func TestAMessageWithNoNameIsItsAccounts(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), whoIsSpeaking); err != nil {
		t.Fatalf("UpTo(%d): %v", whoIsSpeaking, err)
	}
	team := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('speaking') RETURNING id`)
	agent := scalar[uuid.UUID](t, s, `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps) VALUES ($1, 'scout', 'test/model', 1024, 'react', 5) RETURNING id`, team)
	channel := scalar[uuid.UUID](t, s, `INSERT INTO channels (team_id, name, provider, default_agent_id) VALUES ($1, 'c', 'custom', $2) RETURNING id`, team, agent)
	session := scalar[uuid.UUID](t, s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind) VALUES ($1, $2, 'g-1', 'group') RETURNING id`, team, channel)
	user := scalar[uuid.UUID](t, s, `INSERT INTO users (issuer, subject, name) VALUES ('test', $1, 'Raj Kumar') RETURNING id`, uuid.NewString())
	for id, sent := range map[string]string{"none": "", "named": "Raj", "number": "+91 98765 43210"} {
		scalar[uuid.UUID](t, s, `INSERT INTO messages (channel_id, session_id, user_id, external_id, text, sender_name) VALUES ($1, $2, $3, $4, $4, $5) RETURNING id`,
			channel, session, user, id, sent)
	}
	check := func(step string, want map[string]string) {
		t.Helper()
		for id, who := range want {
			if got := scalar[string](t, s, `SELECT who FROM conversation WHERE session_id = $1 AND text = $2`, session, id); got != who {
				t.Errorf("%s: %s is from %q, want %q", step, id, got, who)
			}
		}
	}
	after := map[string]string{"none": "Raj Kumar", "named": "Raj", "number": "Raj Kumar"}
	check("up", after)
	if _, err := p.DownTo(t.Context(), beforeWhoIsSpeaking); err != nil {
		t.Fatalf("down: %v", err)
	}
	check("down", map[string]string{"none": "", "named": "Raj", "number": "+91 98765 43210"})
	if _, err := p.UpTo(t.Context(), whoIsSpeaking); err != nil {
		t.Fatalf("up again: %v", err)
	}
	check("up again", after)
}
