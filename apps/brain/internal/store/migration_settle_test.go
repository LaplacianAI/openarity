package store

import (
	"testing"

	"github.com/google/uuid"
)

const (
	// addMessageMentions is 20261223090000_add_message_mentions.sql, the
	// one before settling senderless channel users.
	addMessageMentions = 20261223090000
	// settleSenderlessChannelUsers is 20261224100000_settle_senderless_channel_users.sql.
	settleSenderlessChannelUsers = 20261224100000
)

// Channel users a deleted channel left as members are settled: one who said
// nothing is deleted, one who said something leaves the team with what it
// remembers about them, and one still speaking is left alone.
func TestSenderlessChannelMembersAreSettled(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), addMessageMentions); err != nil {
		t.Fatalf("UpTo(%d): %v", addMessageMentions, err)
	}
	// Roles are seeded from rbac.json at start, not by a migration.
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO roles (name) VALUES ('admin'), ('guest') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	team := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('walkers') RETURNING id`)
	channel := scalar[uuid.UUID](t, s, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'whatsapp', 'mine') RETURNING id`, team)
	user := func(subject, role string) uuid.UUID {
		id := scalar[uuid.UUID](t, s, `INSERT INTO users (issuer, subject) VALUES ('openarity:channel', $1) RETURNING id`, subject)
		if _, err := s.pool.Exec(t.Context(), `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, $3)`, team, id, role); err != nil {
			t.Fatal(err)
		}
		return id
	}
	silent, spoke, speaking := user("gone:1", "admin"), user("gone:2", "admin"), user("here:3", "guest")
	talked, asked := user("gone:4", "member"), user("gone:5", "guest")
	login := scalar[uuid.UUID](t, s, `INSERT INTO users (issuer, subject) VALUES ('https://id.test', 'ann') RETURNING id`)
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'admin')`, team, login); err != nil {
		t.Fatal(err)
	}
	session := scalar[uuid.UUID](t, s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind) VALUES ($1, $2, 'g@g.us', 'group') RETURNING id`, team, channel)
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO messages (channel_id, session_id, user_id, external_id, text) VALUES ($1, $2, $3, 'M1', 'hi')`, channel, session, spoke); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO memories (team_id, scope, user_id, text, source, created_by, changed_by)
		VALUES ($1, 'user', $2, 'walks at six', 'person', $2, $2)`, team, spoke); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO channel_senders (channel_id, sender_ref, user_id) VALUES ($1, '919800000003', $2)`, channel, speaking); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO sessions (team_id, channel_id, provider_ref, kind, user_id) VALUES ($1, $2, 'd@s.whatsapp.net', 'direct', $3)`, team, channel, talked); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO memory_requests (team_id, user_id, scope, text) VALUES ($1, $2, 'user', 'walks at six')`, team, asked); err != nil {
		t.Fatal(err)
	}

	if _, err := p.UpTo(t.Context(), settleSenderlessChannelUsers); err != nil {
		t.Fatalf("UpTo(%d): %v", settleSenderlessChannelUsers, err)
	}
	if count(t, s, `SELECT count(*) FROM users WHERE id = $1`, silent) != 0 {
		t.Error("a channel user who said nothing is still there")
	}
	if count(t, s, `SELECT count(*) FROM users WHERE id = $1`, spoke) != 1 ||
		count(t, s, `SELECT count(*) FROM team_members WHERE user_id = $1`, spoke) != 0 ||
		count(t, s, `SELECT count(*) FROM memories WHERE user_id = $1`, spoke) != 0 {
		t.Error("a channel user who spoke was not kept out of the team, forgotten")
	}
	if count(t, s, `SELECT count(*) FROM team_members WHERE user_id = $1`, speaking) != 1 {
		t.Error("a channel user still speaking left the team")
	}
	for name, id := range map[string]uuid.UUID{"a conversation": talked, "a memory request": asked} {
		if count(t, s, `SELECT count(*) FROM users WHERE id = $1`, id) != 1 ||
			count(t, s, `SELECT count(*) FROM team_members WHERE user_id = $1`, id) != 0 {
			t.Errorf("a channel user with only %s was not kept out of the team", name)
		}
	}
	if count(t, s, `SELECT count(*) FROM team_members WHERE user_id = $1`, login) != 1 {
		t.Error("a user who logs in, with no sender, left the team")
	}
	if n := count(t, s, `SELECT count(*) FROM team_members WHERE team_id = $1 AND role = 'admin'`, team); n != 1 {
		t.Errorf("%d admins left; want the one who logs in alone", n)
	}

	before := count(t, s, `SELECT count(*) FROM users`)
	if _, err := p.DownTo(t.Context(), addMessageMentions); err != nil {
		t.Fatalf("DownTo(%d): %v", addMessageMentions, err)
	}
	if _, err := p.UpTo(t.Context(), settleSenderlessChannelUsers); err != nil {
		t.Fatalf("UpTo again: %v", err)
	}
	if after := count(t, s, `SELECT count(*) FROM users`); after != before {
		t.Errorf("a second run changed %d users; want none", before-after)
	}
}
