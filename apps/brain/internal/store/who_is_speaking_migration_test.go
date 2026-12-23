package store

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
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
	nameless := scalar[uuid.UUID](t, s, `INSERT INTO users (issuer, subject, email) VALUES ('test', $1, 'raj@acme.test') RETURNING id`, uuid.NewString())
	scalar[uuid.UUID](t, s, `INSERT INTO messages (channel_id, session_id, user_id, external_id, text) VALUES ($1, $2, $3, 'email', 'email') RETURNING id`, channel, session, nameless)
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
	after := map[string]string{"none": "Raj Kumar", "named": "Raj", "number": "Raj Kumar", "email": ""}
	check("up", after)
	// real_name is folded into the read, not called for every message of a
	// chat, which made a long one's history many times slower.
	if plan := explain(t, s, `SELECT who FROM conversation WHERE session_id = $1`, session); strings.Contains(plan, "real_name") {
		t.Errorf("real_name is called, not folded in:\n%s", plan)
	}
	for name, want := range map[string]bool{"Raj": true, "Raj 123456": true, "": false, "-": false, "12 34": false, "+91 ••• 10": false, "Raj 98765 43210": false} {
		if got := scalar[bool](t, s, `SELECT real_name($1) IS NOT NULL`, name); got != want {
			t.Errorf("%q is a name: %t, want %t", name, got, want)
		}
	}
	if _, err := p.DownTo(t.Context(), beforeWhoIsSpeaking); err != nil {
		t.Fatalf("down: %v", err)
	}
	check("down", map[string]string{"none": "", "named": "Raj", "number": "+91 98765 43210", "email": "raj@acme.test"})
	if _, err := p.UpTo(t.Context(), whoIsSpeaking); err != nil {
		t.Fatalf("up again: %v", err)
	}
	check("up again", after)
}

// What the improver's judge and digest read names people as the conversation
// does: by their account where the message has no name, or only a number.
func TestTheImproverReadsPeopleByTheConversationsNames(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newStreamFixture(t, s)
	for _, sent := range []string{"", "+91 98765 43210", "Raj"} {
		f.sayAs(t, s, sent, "", "yes")
	}
	if _, err := s.pool.Exec(t.Context(), `UPDATE users SET name = 'Raj Kumar', email = 'raj@acme.test' WHERE id IN (SELECT user_id FROM messages WHERE session_id = $1)`, f.session); err != nil {
		t.Fatal(err)
	}
	after, err := s.ListMessagesAfter(t.Context(), db.ListMessagesAfterParams{SessionID: f.session, After: 0, PageSize: 9})
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.ListMessagesBefore(t.Context(), db.ListMessagesBeforeParams{SessionID: f.session, Before: 1 << 62, PageSize: 9})
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 3 || len(before) != 3 {
		t.Fatalf("read %d after and %d before, want all 3", len(after), len(before))
	}
	for i, want := range []string{"Raj Kumar", "Raj Kumar", "Raj"} {
		if got := after[i].SenderName; got != want || before[2-i].SenderName != want {
			t.Errorf("message %d is from %q after and %q before, want %q", i+1, got, before[2-i].SenderName, want)
		}
	}
}
