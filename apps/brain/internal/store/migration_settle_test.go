package store

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
)

const (
	// indexMemoryRequestsSettled is
	// 20261226090200_index_memory_requests_settled.sql, the one before
	// settling senderless channel users.
	indexMemoryRequestsSettled = 20261226090200
	// settleSenderlessChannelUsers is 20261227090000_settle_senderless_channel_users.sql.
	settleSenderlessChannelUsers = 20261227090000
)

// Channel users a deleted channel left as members are settled: one nothing
// names is deleted, one something names leaves the team with what it
// remembers about them, and one still speaking is left alone.
func TestSenderlessChannelMembersAreSettled(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), indexMemoryRequestsSettled); err != nil {
		t.Fatalf("UpTo(%d): %v", indexMemoryRequestsSettled, err)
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
	// One channel user for each row that keeps them, named by it alone.
	kept := map[string]uuid.UUID{}
	for i, k := range keeps {
		kept[k.col] = user(fmt.Sprintf("kept:%d", i), "member")
	}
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
	// What they asked the team to remember: about themselves, forgotten as
	// they leave; for the team, kept, as a removed member's is.
	for _, scope := range []string{"user", "team"} {
		if _, err := s.pool.Exec(t.Context(), `INSERT INTO memory_requests (team_id, user_id, scope, text) VALUES ($1, $2, $3, 'walks at six')`,
			team, spoke, scope); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO channel_senders (channel_id, sender_ref, user_id) VALUES ($1, '919800000003', $2)`, channel, speaking); err != nil {
		t.Fatal(err)
	}
	for _, k := range keeps {
		k.seed(t, s, team, channel, kept[k.col])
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
	if got := scalar[string](t, s, `SELECT coalesce(string_agg(scope, ',' ORDER BY scope), '') FROM memory_requests WHERE user_id = $1`, spoke); got != "team" {
		t.Errorf("their requests left: %q, want the team's alone", got)
	}
	if count(t, s, `SELECT count(*) FROM team_members WHERE user_id = $1`, speaking) != 1 {
		t.Error("a channel user still speaking left the team")
	}
	for col, id := range kept {
		if count(t, s, `SELECT count(*) FROM users WHERE id = $1`, id) != 1 ||
			count(t, s, `SELECT count(*) FROM team_members WHERE user_id = $1`, id) != 0 {
			t.Errorf("a channel user named only by %s was not kept out of the team", col)
		}
	}
	if count(t, s, `SELECT count(*) FROM team_members WHERE user_id = $1`, login) != 1 {
		t.Error("a user who logs in, with no sender, left the team")
	}
	if n := count(t, s, `SELECT count(*) FROM team_members WHERE team_id = $1 AND role = 'admin'`, team); n != 1 {
		t.Errorf("%d admins left; want the one who logs in alone", n)
	}

	before := count(t, s, `SELECT count(*) FROM users`)
	if _, err := p.DownTo(t.Context(), indexMemoryRequestsSettled); err != nil {
		t.Fatalf("DownTo(%d): %v", indexMemoryRequestsSettled, err)
	}
	if _, err := p.UpTo(t.Context(), settleSenderlessChannelUsers); err != nil {
		t.Fatalf("UpTo again: %v", err)
	}
	if after := count(t, s, `SELECT count(*) FROM users`); after != before {
		t.Errorf("a second run changed %d users; want none", before-after)
	}
}
