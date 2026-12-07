package store

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

type teamWithChannel struct {
	team    db.Team
	channel db.Channel
}

func newTeamWithChannel(t *testing.T, s *Store) teamWithChannel {
	t.Helper()
	team := mustCreate(t, s, "members-"+uuid.NewString()[:8])
	return teamWithChannel{team: team, channel: mustCreateChannel(t, s, team.ID, "whatsapp", "mine")}
}

func mustJoin(t *testing.T, s *Store, teamID, userID uuid.UUID, role string) {
	t.Helper()
	if _, err := s.AddTeamMember(t.Context(), db.AddTeamMemberParams{TeamID: teamID, UserID: userID, Role: role}); err != nil {
		t.Fatalf("AddTeamMember(%s): %v", role, err)
	}
}

func approveNew(t *testing.T, s *Store, ch db.Channel, ref string, holder *uuid.UUID) db.ApproveSenderAsNewRow {
	t.Helper()
	row, err := s.BindSenderAsNew(t.Context(), db.ApproveSenderAsNewParams{
		ChannelID: ch.ID, SenderRef: ref, Name: "Ravi", Role: "guest", ExpectedHolder: holder,
	})
	if err != nil {
		t.Fatalf("BindSenderAsNew(%q): %v", ref, err)
	}
	return row
}

func boundTo(t *testing.T, s *Store, ch db.Channel, ref string) uuid.UUID {
	t.Helper()
	id, err := s.FindChannelSender(t.Context(), db.FindChannelSenderParams{ChannelID: ch.ID, SenderRef: ref})
	if err != nil {
		t.Fatalf("FindChannelSender(%q): %v", ref, err)
	}
	return id
}

func userExists(t *testing.T, s *Store, id uuid.UUID) bool {
	t.Helper()
	return count(t, s, `SELECT count(*) FROM users WHERE id = $1`, id) == 1
}

// One approval makes the whole person: a user of their own that no login
// reaches, a guest of the team, and the binding, with the sender out of the
// queue.
func TestApprovingSomeoneNewMakesAUserAMemberAndABinding(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	record(t, s, f.channel.ID, "919800000001", "Ravi K")

	row := approveNew(t, s, f.channel, "919800000001", nil)

	if row.Linked != 1 || boundTo(t, s, f.channel, "919800000001") != row.UserID {
		t.Fatalf("linked %d, bound to %s; want the new user %s", row.Linked, boundTo(t, s, f.channel, "919800000001"), row.UserID)
	}
	if n := count(t, s, `SELECT count(*) FROM users WHERE id = $1 AND issuer = 'openarity:channel'
		AND subject = $2 AND name = 'Ravi' AND email IS NULL`, row.UserID, f.channel.ID.String()+":919800000001"); n != 1 {
		t.Error("the user is not a channel user keyed on the channel and the ref, named Ravi")
	}
	if role, err := s.FindTeamMember(t.Context(), db.FindTeamMemberParams{TeamID: f.team.ID, UserID: row.UserID}); err != nil || role != "guest" {
		t.Errorf("role %q, %v; want guest", role, err)
	}
	if len(pending(t, s, f.channel.ID)) != 0 {
		t.Error("the sender is still waiting")
	}
}

func TestApprovingTheSameSenderAgainChangesNothing(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	first := approveNew(t, s, f.channel, "919800000001", nil)
	users := count(t, s, `SELECT count(*) FROM users`)

	again := approveNew(t, s, f.channel, "919800000001", nil)

	if again.Linked != 1 || again.UserID != first.UserID {
		t.Errorf("again: linked %d, user %s; want the same user, still linked", again.Linked, again.UserID)
	}
	if n := count(t, s, `SELECT count(*) FROM users`); n != users {
		t.Errorf("%d users after approving again, want %d", n, users)
	}
}

// A sender already speaking as a member is not taken by "someone new"
// unless the caller was checked against that member.
func TestSomeoneNewDoesNotTakeABindingNobodyChecked(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	member := mustCreateUser(t, s, "ann")
	mustJoin(t, s, f.team.ID, member, "member")
	if _, err := s.BindSender(t.Context(), db.ApproveSenderParams{ChannelID: f.channel.ID, SenderRef: "919800000001", UserID: member}); err != nil {
		t.Fatal(err)
	}

	if row := approveNew(t, s, f.channel, "919800000001", nil); row.Linked != 0 {
		t.Fatalf("linked %d, want 0: the binding was taken unchecked", row.Linked)
	}
	if boundTo(t, s, f.channel, "919800000001") != member {
		t.Error("the refused approval moved the binding")
	}

	if row := approveNew(t, s, f.channel, "919800000001", &member); row.Linked != 1 || boundTo(t, s, f.channel, "919800000001") != row.UserID {
		t.Fatal("checked against its holder, the binding did not move")
	}
	if !userExists(t, s, member) {
		t.Error("a user who logs in was deleted for losing a binding")
	}
}

// Nobody logs in as a channel user, so one whose last sender moved away, or
// was removed, is gone, not left as a member who can do nothing.
func TestAChannelUserLeftWithNoSenderIsDeleted(t *testing.T) {
	cases := map[string]func(t *testing.T, s *Store, f teamWithChannel, guest uuid.UUID){
		"moved to a member": func(t *testing.T, s *Store, f teamWithChannel, guest uuid.UUID) {
			member := mustCreateUser(t, s, "ann")
			mustJoin(t, s, f.team.ID, member, "member")
			if row, err := s.BindSender(t.Context(), db.ApproveSenderParams{
				ChannelID: f.channel.ID, SenderRef: "919800000001", UserID: member, ExpectedHolder: &guest,
			}); err != nil || row.Linked != 1 {
				t.Fatalf("BindSender: %v, %+v", err, row)
			}
		},
		"removed": func(t *testing.T, s *Store, f teamWithChannel, guest uuid.UUID) {
			if removed, err := s.UnbindSender(t.Context(), db.RemoveSenderParams{
				ChannelID: f.channel.ID, SenderRef: "919800000001", ExpectedHolder: &guest,
			}); err != nil || !removed {
				t.Fatalf("UnbindSender: %v, %v", err, removed)
			}
		},
		"removed from the team": func(t *testing.T, s *Store, f teamWithChannel, guest uuid.UUID) {
			if err := s.RemoveMember(t.Context(), f.team.ID, guest); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			s := queryStore(t)
			f := newTeamWithChannel(t, s)
			guest := approveNew(t, s, f.channel, "919800000001", nil).UserID

			change(t, s, f, guest)

			if userExists(t, s, guest) {
				t.Error("the channel user is still there with no sender")
			}
		})
	}
}

// "This is Ravi" on a second channel binds a second sender to one channel
// user. Losing one of them leaves Ravi.
func TestAChannelUserWithAnotherSenderIsKept(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	guest := approveNew(t, s, f.channel, "919800000001", nil).UserID
	other := mustCreateChannel(t, s, f.team.ID, "whatsapp", "other")
	if _, err := s.BindSender(t.Context(), db.ApproveSenderParams{ChannelID: other.ID, SenderRef: "919800000001", UserID: guest}); err != nil {
		t.Fatal(err)
	}

	if _, err := s.UnbindSender(t.Context(), db.RemoveSenderParams{ChannelID: f.channel.ID, SenderRef: "919800000001", ExpectedHolder: &guest}); err != nil {
		t.Fatal(err)
	}

	if !userExists(t, s, guest) {
		t.Error("a channel user still speaking on another channel was deleted")
	}
}

func TestARemovedLoginUserIsKept(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	member := mustCreateUser(t, s, "ann")
	mustJoin(t, s, f.team.ID, member, "member")

	if err := s.RemoveMember(t.Context(), f.team.ID, member); err != nil {
		t.Fatal(err)
	}
	if !userExists(t, s, member) {
		t.Error("removing a user who logs in from a team deleted them")
	}
}

const beforeChannelUsers = 20261116120000

func TestChannelUsersRollBack(t *testing.T) {
	s := migrationStore(t)
	if _, err := s.Migrate(t.Context()); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	mustCreateUser(t, s, "kept")

	downTo(t, s, beforeChannelUsers)
	if n := count(t, s, `SELECT count(*) FROM information_schema.columns WHERE table_name = 'users' AND column_name = 'name'`); n != 0 {
		t.Error("rolled back, users still has name")
	}
	if n := count(t, s, `SELECT count(*) FROM users WHERE subject = 'kept'`); n != 1 {
		t.Errorf("rolling back lost the user: %d left", n)
	}
	if _, err := s.Migrate(t.Context()); err != nil {
		t.Fatalf("Migrate after Rollback: %v", err)
	}
}

// carried is a channel user with something of every kind a move carries: a
// message in a group with the hub's "you wait" notice answering it, a direct
// conversation, a run, a schedule, a memory about them, a rating. As on
// 7 Dec, the notice is what a delete of their messages broke.
type carried struct {
	guest, member, run, schedule, message uuid.UUID
	notice                                int64
}

func newCarried(t *testing.T, s *Store, f teamWithChannel) carried {
	t.Helper()
	c := carried{guest: approveNew(t, s, f.channel, "919800000001", nil).UserID, member: mustCreateUser(t, s, "ann")}
	mustJoin(t, s, f.team.ID, c.member, "admin")

	group := mustEnsureSession(t, s, f.team.ID, f.channel.ID, "120363025246125486@g.us", "group")
	c.message = scalar[uuid.UUID](t, s, `INSERT INTO messages (channel_id, session_id, user_id, external_id, text)
		VALUES ($1, $2, $3, 'M1', '@Fduv schedule the walk') RETURNING id`, f.channel.ID, group.ID, c.guest)
	c.run = scalar[uuid.UUID](t, s, `INSERT INTO runs (id, team_id, session_id, root_run_id, agent_name, input, hub, reply_to_channel, user_id)
		VALUES ($4, $1, $2, $4, 'hub', 'hi', true, true, $3) RETURNING id`, f.team.ID, group.ID, c.guest, uuid.New())
	c.notice = scalar[int64](t, s, `INSERT INTO replies (team_id, run_id, session_id, channel_id, kind, text, in_reply_to)
		VALUES ($1, $2, $3, $4, 'notice', 'you wait', $5) RETURNING id`, f.team.ID, c.run, group.ID, f.channel.ID, c.message)
	scalar[uuid.UUID](t, s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind, user_id) VALUES ($1, $2, '919800000001@s.whatsapp.net', 'direct', $3) RETURNING id`,
		f.team.ID, f.channel.ID, c.guest)
	c.schedule = scalar[uuid.UUID](t, s, `INSERT INTO schedules (id, team_id, created_by, hub, name, objective, kind, rule, anchor, timezone, status, next_fire_at)
		VALUES (gen_random_uuid(), $1, $2, true, 'Daily tower walk check-in', 'o', 'every', '86400', now(), 'UTC', 'active', now() + interval '1 day') RETURNING id`,
		f.team.ID, c.guest)
	scalar[uuid.UUID](t, s, `INSERT INTO memories (team_id, scope, user_id, text, source, created_by, changed_by)
		VALUES ($1, 'user', $2, 'walks at the tower', 'person', $2, $2) RETURNING id`, f.team.ID, c.guest)
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO run_feedback (run_id, team_id, user_id, value, via) VALUES ($1, $2, $3, 'up', 'dashboard')`,
		c.run, f.team.ID, c.guest); err != nil {
		t.Fatal(err)
	}
	return c
}

func (c carried) moveTo(t *testing.T, s *Store, f teamWithChannel, to uuid.UUID) error {
	t.Helper()
	_, err := s.BindSender(t.Context(), db.ApproveSenderParams{
		ChannelID: f.channel.ID, SenderRef: "919800000001", UserID: to, ExpectedHolder: &c.guest,
	})
	return err
}

// Moving a channel user's last sender to a member hands the member
// everything they had, the old user goes, and nothing they said is lost: the
// 7 Dec move, which a delete of their messages refused.
func TestAMoveCarriesEverythingTheChannelUserHad(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	c := newCarried(t, s, f)

	if err := c.moveTo(t, s, f, c.member); err != nil {
		t.Fatalf("move: %v", err)
	}

	if userExists(t, s, c.guest) {
		t.Error("the channel user is still there, emptied")
	}
	for what, sql := range map[string]string{
		"the message":     `SELECT count(*) FROM messages WHERE user_id = $1`,
		"the direct chat": `SELECT count(*) FROM sessions WHERE user_id = $1 AND kind = 'direct'`,
		"the run":         `SELECT count(*) FROM runs WHERE user_id = $1`,
		"the schedule":    `SELECT count(*) FROM schedules WHERE created_by = $1`,
		"the memory":      `SELECT count(*) FROM memories WHERE user_id = $1 AND created_by = $1 AND changed_by = $1`,
		"the rating":      `SELECT count(*) FROM run_feedback WHERE user_id = $1`,
	} {
		if n := count(t, s, sql, c.member); n != 1 {
			t.Errorf("%s: %d the member's, want 1", what, n)
		}
	}
	if n := count(t, s, `SELECT count(*) FROM replies WHERE id = $1 AND in_reply_to = $2`, c.notice, c.message); n != 1 {
		t.Error("the notice no longer answers its message")
	}
}

// A rating the member already gave on the same run is theirs and stays.
func TestAMemberKeepsTheirOwnRatingOfARun(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	c := newCarried(t, s, f)
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO run_feedback (run_id, team_id, user_id, value, via) VALUES ($1, $2, $3, 'down', 'dashboard')`,
		c.run, f.team.ID, c.member); err != nil {
		t.Fatal(err)
	}

	if err := c.moveTo(t, s, f, c.member); err != nil {
		t.Fatalf("move: %v", err)
	}
	if v := scalar[string](t, s, `SELECT value FROM run_feedback WHERE run_id = $1 AND user_id = $2`, c.run, c.member); v != "down" {
		t.Errorf("the member's rating is %q, want their own down", v)
	}
}

// A schedule named as one the member already has refuses the move with the
// name, and nothing moves.
func TestAMoveThatWouldClashNamesItAndMovesNothing(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	c := newCarried(t, s, f)
	scalar[uuid.UUID](t, s, `INSERT INTO schedules (id, team_id, created_by, hub, name, objective, kind, rule, anchor, timezone, status, next_fire_at)
		VALUES (gen_random_uuid(), $1, $2, true, 'daily TOWER walk check-in', 'o', 'every', '86400', now(), 'UTC', 'active', now() + interval '1 day') RETURNING id`,
		f.team.ID, c.member)

	err := c.moveTo(t, s, f, c.member)
	var clash *NameClash
	if !errors.As(err, &clash) || len(clash.Names) != 1 || clash.Names[0] != `schedule "Daily tower walk check-in"` {
		t.Fatalf("move = %v; want a clash naming the schedule", err)
	}
	if boundTo(t, s, f.channel, "919800000001") != c.guest || count(t, s, `SELECT count(*) FROM messages WHERE user_id = $1`, c.guest) != 1 {
		t.Error("a refused move moved something")
	}
}

// A channel user still speaking through another sender keeps everything.
func TestAChannelUserStillSpeakingKeepsTheirHistory(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	c := newCarried(t, s, f)
	other := mustCreateChannel(t, s, f.team.ID, "whatsapp", "other")
	if _, err := s.BindSender(t.Context(), db.ApproveSenderParams{ChannelID: other.ID, SenderRef: "919800000001", UserID: c.guest}); err != nil {
		t.Fatal(err)
	}

	if err := c.moveTo(t, s, f, c.member); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT count(*) FROM messages WHERE user_id = $1`, c.guest); n != 1 {
		t.Errorf("%d messages left the user who still speaks", 1-n)
	}
}

// Removing a sender, or the member, keeps a channel user who said anything,
// with what they said; one who said nothing goes, as before.
func TestARemovedChannelUserWhoSpokeIsKept(t *testing.T) {
	for name, remove := range map[string]func(t *testing.T, s *Store, f teamWithChannel, guest uuid.UUID){
		"the sender": func(t *testing.T, s *Store, f teamWithChannel, guest uuid.UUID) {
			if _, err := s.UnbindSender(t.Context(), db.RemoveSenderParams{
				ChannelID: f.channel.ID, SenderRef: "919800000001", ExpectedHolder: &guest,
			}); err != nil {
				t.Fatal(err)
			}
		},
		"the member": func(t *testing.T, s *Store, f teamWithChannel, guest uuid.UUID) {
			if err := s.RemoveMember(t.Context(), f.team.ID, guest); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := queryStore(t)
			f := newTeamWithChannel(t, s)
			c := newCarried(t, s, f)

			remove(t, s, f, c.guest)

			if !userExists(t, s, c.guest) || count(t, s, `SELECT count(*) FROM messages WHERE user_id = $1`, c.guest) != 1 {
				t.Error("removing them took what they said")
			}
			if n := count(t, s, `SELECT count(*) FROM channel_senders WHERE user_id = $1`, c.guest); n != 0 {
				t.Errorf("they still speak through %d senders", n)
			}
		})
	}
}

// Every foreign key to users is carried, or named here as settled another
// way. A table added later that names a user fails this until CarryUser
// carries it or this list says why not.
func TestEveryForeignKeyToUsersIsCarried(t *testing.T) {
	s := queryStore(t)
	carriedCols := []string{
		"approvals.decided_by", "approvals.requested_for", "improvement_proposals.decided_by",
		"improvement_proposals.reverted_by", "improvement_watches.cleared_by", "mcp_oauth_connections.connected_by",
		"memories.changed_by", "memories.created_by", "memories.user_id", "memory_requests.user_id",
		"messages.user_id", "proposals.applied_by", "questions.answered_by", "run_feedback.user_id",
		"runs.user_id", "schedules.created_by", "sessions.user_id", "watchers.created_by",
	}
	settled := []string{
		// the approval moves the sender; the new user is a member already
		"channel_senders.user_id", "team_members.user_id",
		// a sign-in in flight, gone with the user
		"mcp_oauth_pending.started_by",
	}
	rows, err := s.pool.Query(t.Context(), `
		SELECT c.conrelid::regclass::text || '.' || a.attname
		FROM pg_constraint c
		JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = ANY (c.conkey)
		WHERE c.contype = 'f' AND c.confrelid = 'users'::regclass
		ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k)
	}
	want := slices.Sorted(slices.Values(append(carriedCols, settled...)))
	if !slices.Equal(keys, want) {
		t.Errorf("foreign keys to users:\n got %v\nwant %v", keys, want)
	}
}
