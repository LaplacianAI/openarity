package store

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// keeps is each row that keeps a channel user who lost their last sender,
// written alone: DeleteLostChannelUser deletes a user none of them names.
// Each seeds one row naming user in team, on channel.
var keeps = []struct {
	col  string
	seed func(t *testing.T, s *Store, team, channel, user uuid.UUID)
}{
	{"messages.user_id", func(t *testing.T, s *Store, team, channel, user uuid.UUID) {
		group := keepScalar(t, s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind) VALUES ($1, $2, 'k@g.us', 'group') RETURNING id`, team, channel)
		keepExec(t, s, `INSERT INTO messages (channel_id, session_id, user_id, external_id, text) VALUES ($1, $2, $3, 'K1', 'hi')`, channel, group, user)
	}},
	{"sessions.user_id", func(t *testing.T, s *Store, team, channel, user uuid.UUID) {
		keepExec(t, s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind, user_id) VALUES ($1, $2, 'k@s.whatsapp.net', 'direct', $3)`, team, channel, user)
	}},
	{"runs.user_id", func(t *testing.T, s *Store, team, channel, user uuid.UUID) {
		keepRun(t, s, team, channel, &user)
	}},
	{"schedules.created_by", func(t *testing.T, s *Store, team, _, user uuid.UUID) {
		keepExec(t, s, `INSERT INTO schedules (id, team_id, created_by, hub, name, objective, kind, rule, anchor, timezone, status, next_fire_at)
			VALUES (gen_random_uuid(), $1, $2, true, 'Walk', 'o', 'every', '86400', now(), 'UTC', 'active', now() + interval '1 day')`, team, user)
	}},
	{"watchers.created_by", func(t *testing.T, s *Store, team, _, user uuid.UUID) {
		keepExec(t, s, `INSERT INTO watchers (id, team_id, created_by, hub, name, objective, source, hook_id, status)
			VALUES (gen_random_uuid(), $1, $2, true, 'Gate', 'o', 'webhook', $3, 'waiting_secret')`, team, user, "hook-"+uuid.NewString()[:16])
	}},
	{"run_feedback.user_id", func(t *testing.T, s *Store, team, channel, user uuid.UUID) {
		run := keepRun(t, s, team, channel, nil)
		keepExec(t, s, `INSERT INTO run_feedback (run_id, team_id, user_id, value, via) VALUES ($1, $2, $3, 'up', 'dashboard')`, run, team, user)
	}},
	{"memory_requests.user_id", func(t *testing.T, s *Store, team, _, user uuid.UUID) {
		keepExec(t, s, `INSERT INTO memory_requests (team_id, user_id, scope, text) VALUES ($1, $2, 'user', 'walks at six')`, team, user)
	}},
}

func keepRun(t *testing.T, s *Store, team, channel uuid.UUID, user *uuid.UUID) uuid.UUID {
	t.Helper()
	group := keepScalar(t, s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind) VALUES ($1, $2, $3, 'group') RETURNING id`,
		team, channel, uuid.NewString()+"@g.us")
	id := uuid.New()
	keepExec(t, s, `INSERT INTO runs (id, team_id, session_id, root_run_id, agent_name, input, hub, reply_to_channel, user_id)
		VALUES ($1, $2, $3, $1, 'hub', 'hi', true, true, $4)`, id, team, group, user)
	return id
}

func keepExec(t *testing.T, s *Store, sql string, args ...any) {
	t.Helper()
	if _, err := s.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func keepScalar(t *testing.T, s *Store, sql string, args ...any) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := s.pool.QueryRow(t.Context(), sql, args...).Scan(&id); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return id
}

// Each row that keeps a channel user keeps them alone: unbound from their
// last sender, they are kept out of the team rather than deleted. One with
// none of them is deleted.
func TestEachRowThatKeepsAChannelUserKeepsThem(t *testing.T) {
	for _, k := range keeps {
		t.Run(k.col, func(t *testing.T) {
			s := queryStore(t)
			f := newTeamWithChannel(t, s)
			guest := approveNew(t, s, f.channel, "919800000001", nil).UserID
			k.seed(t, s, f.team.ID, f.channel.ID, guest)
			if _, err := s.UnbindSender(t.Context(), db.RemoveSenderParams{ChannelID: f.channel.ID, SenderRef: "919800000001", ExpectedHolder: &guest}); err != nil {
				t.Fatal(err)
			}
			if !userExists(t, s, guest) {
				t.Fatalf("a channel user named by %s was deleted", k.col)
			}
			if count(t, s, `SELECT count(*) FROM team_members WHERE user_id = $1`, guest) != 0 {
				t.Error("kept with no sender, they are still a member")
			}
		})
	}
	t.Run("nothing", func(t *testing.T) {
		s := queryStore(t)
		f := newTeamWithChannel(t, s)
		guest := approveNew(t, s, f.channel, "919800000001", nil).UserID
		if _, err := s.UnbindSender(t.Context(), db.RemoveSenderParams{ChannelID: f.channel.ID, SenderRef: "919800000001", ExpectedHolder: &guest}); err != nil {
			t.Fatal(err)
		}
		if userExists(t, s, guest) {
			t.Error("a channel user nothing names is still there")
		}
	})
}

// Every foreign key to users whose delete takes the row with the user, and
// every one this file seeds, is in DeleteLostChannelUser's list, and the list
// names nothing else: a table added later that would lose a channel user's
// history with them fails this until the list keeps them, or settled says
// why not.
func TestTheKeepRuleNamesEveryHistoryADeleteWouldTake(t *testing.T) {
	s := queryStore(t)
	// Cascades that are not history: the user's senders (none are left when
	// this runs), their membership (dropped as they leave), a sign-in in
	// flight, and what the team remembers about them (forgotten as they
	// leave).
	settled := []string{"channel_senders.user_id", "team_members.user_id", "mcp_oauth_pending.started_by", "memories.user_id"}
	rows, err := s.pool.Query(t.Context(), `
		SELECT c.conrelid::regclass::text || '.' || a.attname
		FROM pg_constraint c
		JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = ANY (c.conkey)
		WHERE c.contype = 'f' AND c.confrelid = 'users'::regclass AND c.confdeltype <> 'n'
		ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var cascades []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			t.Fatal(err)
		}
		cascades = append(cascades, k)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	rule := keepRule(t)
	seeded := make([]string, 0, len(keeps))
	for _, k := range keeps {
		seeded = append(seeded, k.col)
	}
	for _, c := range cascades {
		if !slices.Contains(rule, c) && !slices.Contains(settled, c) {
			t.Errorf("deleting a channel user takes %s with them, and the keep rule does not name it", c)
		}
	}
	// channel_senders is in the rule as the sender check, not as history.
	named := slices.DeleteFunc(slices.Clone(rule), func(c string) bool { return c == "channel_senders.user_id" })
	if slices.Sort(named); !slices.Equal(named, slices.Sorted(slices.Values(seeded))) {
		t.Errorf("the keep rule names %v, and keeps seeds %v: each needs a case above", named, seeded)
	}
}

// keepRule is the table.column of each NOT EXISTS in DeleteLostChannelUser,
// read from its query.
func keepRule(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile("queries/senders.sql")
	if err != nil {
		t.Fatal(err)
	}
	q := string(b)
	start := strings.Index(q, "-- name: DeleteLostChannelUser ")
	if start < 0 {
		t.Fatal("no DeleteLostChannelUser in queries/senders.sql")
	}
	q = q[start:]
	if end := strings.Index(q, ";"); end > 0 {
		q = q[:end]
	}
	var cols []string
	for _, m := range regexp.MustCompile(`FROM (\w+) (\w+) WHERE (\w+)\.(\w+) = u\.id`).FindAllStringSubmatch(q, -1) {
		cols = append(cols, m[1]+"."+m[4])
	}
	if len(cols) == 0 {
		t.Fatal("read no NOT EXISTS from DeleteLostChannelUser")
	}
	return cols
}
