package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// readsAll and readsNone answer whether the caller may read every
// conversation; grantsAll lets them grant any role.
func readsAll(context.Context) (bool, error)          { return true, nil }
func readsNone(context.Context) (bool, error)         { return false, nil }
func grantsAll(context.Context, string) (bool, error) { return true, nil }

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
	}, grantsAll)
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
	if _, err := s.BindSender(t.Context(), db.ApproveSenderParams{ChannelID: f.channel.ID, SenderRef: "919800000001", UserID: member}, readsAll); err != nil {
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
			}, readsAll); err != nil || row.Linked != 1 {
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
	if _, err := s.BindSender(t.Context(), db.ApproveSenderParams{ChannelID: other.ID, SenderRef: "919800000001", UserID: guest}, readsAll); err != nil {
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
	if _, err := s.BindSender(t.Context(), db.ApproveSenderParams{ChannelID: f.channel.ID, SenderRef: "919800000002", UserID: member}, readsNone); err != nil {
		t.Fatal(err)
	}

	if err := s.RemoveMember(t.Context(), f.team.ID, member); err != nil {
		t.Fatal(err)
	}
	if !userExists(t, s, member) {
		t.Error("removing a user who logs in from a team deleted them")
	}
	if boundTo(t, s, f.channel, "919800000002") != member {
		t.Error("removing a user who logs in took their sender, as it never did")
	}
}

// A message a channel user sends while they are being removed waits for the
// removal, and is then seen: they are kept with it, not deleted with it.
func TestAMessageSentDuringARemovalIsKept(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	guest := approveNew(t, s, f.channel, "919800000001", nil).UserID
	group := mustEnsureSession(t, s, f.team.ID, f.channel.ID, "120363025246125486@g.us", "group")

	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), `INSERT INTO messages (channel_id, session_id, user_id, external_id, text)
		VALUES ($1, $2, $3, 'M1', 'still here')`, f.channel.ID, group.ID, guest); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.RemoveMember(t.Context(), f.team.ID, guest) }()
	select {
	case err := <-done:
		t.Fatalf("the removal did not wait for the message: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !userExists(t, s, guest) || count(t, s, `SELECT count(*) FROM messages WHERE user_id = $1`, guest) != 1 {
		t.Error("the message sent during the removal went with the user")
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
	if _, err := s.pool.Exec(t.Context(), `UPDATE users SET name = 'Ann' WHERE id = $1`, c.member); err != nil {
		t.Fatal(err)
	}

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
	return c.move(t, s, f, to, true)
}

func (c carried) move(t *testing.T, s *Store, f teamWithChannel, to uuid.UUID, readAll bool) error {
	t.Helper()
	ask := readsNone
	if readAll {
		ask = readsAll
	}
	_, err := s.BindSender(t.Context(), db.ApproveSenderParams{
		ChannelID: f.channel.ID, SenderRef: "919800000001", UserID: to, ExpectedHolder: &c.guest,
	}, ask)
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
	if userExists(t, s, c.guest) {
		t.Error("the rating the carry left kept the emptied user")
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
	if !errors.As(err, &clash) || len(clash.Names) != 1 || clash.Names[0] != `schedule "Daily tower walk check-in"` || clash.User != "Ann" {
		t.Fatalf("move = %v; want a clash naming Ann's schedule", err)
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
	if _, err := s.BindSender(t.Context(), db.ApproveSenderParams{ChannelID: other.ID, SenderRef: "919800000001", UserID: c.guest}, readsAll); err != nil {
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
			if n := count(t, s, `SELECT count(*) FROM team_members WHERE user_id = $1`, c.guest); n != 0 {
				t.Error("kept with no sender, they are still a member")
			}
			if n := count(t, s, `SELECT count(*) FROM memories WHERE user_id = $1`, c.guest); n != 0 {
				t.Errorf("the team still remembers %d things about someone out of it", n)
			}
		})
	}
}

// A kept channel user who was an admin, out of the team, counts as no
// admin: the last real admin stays the last.
func TestAKeptChannelAdminIsNoAdmin(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	c := newCarried(t, s, f)
	if _, err := s.pool.Exec(t.Context(), `UPDATE team_members SET role = 'admin' WHERE user_id = $1`, c.guest); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UnbindSender(t.Context(), db.RemoveSenderParams{
		ChannelID: f.channel.ID, SenderRef: "919800000001", ExpectedHolder: &c.guest,
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.CountTeamAdmins(t.Context(), f.team.ID); err != nil || n != 1 {
		t.Errorf("CountTeamAdmins = %d, %v; want the member alone", n, err)
	}
}

// A channel user who loses one sender and keeps another stays a member.
func TestAChannelUserWithAnotherSenderKeepsTheirMembership(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	c := newCarried(t, s, f)
	other := mustCreateChannel(t, s, f.team.ID, "whatsapp", "other")
	if _, err := s.BindSender(t.Context(), db.ApproveSenderParams{ChannelID: other.ID, SenderRef: "919800000001", UserID: c.guest}, readsAll); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UnbindSender(t.Context(), db.RemoveSenderParams{
		ChannelID: f.channel.ID, SenderRef: "919800000001", ExpectedHolder: &c.guest,
	}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT count(*) FROM team_members WHERE user_id = $1`, c.guest); n != 1 {
		t.Error("a channel user still speaking left the team")
	}
}

// A kept channel user's sender approved as someone new again finds them,
// with their history, the role given and the name given: not the role they
// had.
func TestReapprovingAKeptChannelUserTakesTheNewRoleAndName(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	c := newCarried(t, s, f)
	if _, err := s.pool.Exec(t.Context(), `UPDATE team_members SET role = 'admin' WHERE user_id = $1`, c.guest); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UnbindSender(t.Context(), db.RemoveSenderParams{
		ChannelID: f.channel.ID, SenderRef: "919800000001", ExpectedHolder: &c.guest,
	}); err != nil {
		t.Fatal(err)
	}
	row, err := s.BindSenderAsNew(t.Context(), db.ApproveSenderAsNewParams{
		ChannelID: f.channel.ID, SenderRef: "919800000001", Name: "Ravi K", Role: "guest",
	}, grantsAll)
	if err != nil || row.UserID != c.guest {
		t.Fatalf("BindSenderAsNew = %+v, %v; want the kept user found again", row, err)
	}
	role, err := s.FindTeamMember(t.Context(), db.FindTeamMemberParams{TeamID: f.team.ID, UserID: c.guest})
	if err != nil || role != "guest" {
		t.Errorf("role %q, %v; want the guest asked for", role, err)
	}
	if name := scalar[string](t, s, `SELECT name FROM users WHERE id = $1`, c.guest); name != "Ravi K" {
		t.Errorf("name %q; want the one given", name)
	}
	if n := count(t, s, `SELECT count(*) FROM messages WHERE user_id = $1`, c.guest); n != 1 {
		t.Error("their history did not come back with them")
	}
}

// Someone's own conversations, memories, or what they asked to be
// remembered move only for a caller who may read every conversation; a
// channel user with only what a group saw moves for anyone.
func TestAPrivateHistoryMovesOnlyForWhoMayReadIt(t *testing.T) {
	t.Run("own conversations", func(t *testing.T) {
		s := queryStore(t)
		f := newTeamWithChannel(t, s)
		c := newCarried(t, s, f)
		if err := c.move(t, s, f, c.member, false); !errors.Is(err, ErrPrivateHistory) {
			t.Fatalf("move = %v; want ErrPrivateHistory", err)
		}
		if boundTo(t, s, f.channel, "919800000001") != c.guest || count(t, s, `SELECT count(*) FROM messages WHERE user_id = $1`, c.guest) != 1 {
			t.Error("a refused move moved something")
		}
	})
	for name, add := range map[string]string{
		"nothing private":  ``,
		"a memory request": `INSERT INTO memory_requests (team_id, user_id, scope, text) VALUES ($1, $2, 'user', 'walks at six')`,
	} {
		t.Run(name, func(t *testing.T) {
			s := queryStore(t)
			f := newTeamWithChannel(t, s)
			guest := approveNew(t, s, f.channel, "919800000001", nil).UserID
			member := mustCreateUser(t, s, "ann")
			mustJoin(t, s, f.team.ID, member, "member")
			group := mustEnsureSession(t, s, f.team.ID, f.channel.ID, "120363025246125486@g.us", "group")
			if _, err := s.pool.Exec(t.Context(), `INSERT INTO messages (channel_id, session_id, user_id, external_id, text)
				VALUES ($1, $2, $3, 'M1', 'hi')`, f.channel.ID, group.ID, guest); err != nil {
				t.Fatal(err)
			}
			if add != "" {
				if _, err := s.pool.Exec(t.Context(), add, f.team.ID, guest); err != nil {
					t.Fatal(err)
				}
			}
			c := carried{guest: guest}
			err := c.move(t, s, f, member, false)
			if private := add != ""; private != errors.Is(err, ErrPrivateHistory) || !private && err != nil {
				t.Errorf("move = %v; want refused only for what is theirs alone", err)
			}
		})
	}
}

// A watcher named as one the member already has refuses the move as a
// schedule does.
func TestAMoveThatWouldClashAWatcherNamesIt(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	c := newCarried(t, s, f)
	for _, who := range []uuid.UUID{c.guest, c.member} {
		scalar[uuid.UUID](t, s, `INSERT INTO watchers (id, team_id, created_by, hub, name, objective, source, hook_id, status)
			VALUES (gen_random_uuid(), $1, $2, true, 'Tower gate', 'o', 'webhook', $3, 'waiting_secret') RETURNING id`,
			f.team.ID, who, "hook-"+uuid.NewString()[:16])
	}
	var clash *NameClash
	if err := c.moveTo(t, s, f, c.member); !errors.As(err, &clash) || !slices.Equal(clash.Names, []string{`watcher "Tower gate"`}) {
		t.Fatalf("move = %v; want a clash naming the watcher", err)
	}
}

// A schedule the member makes while the move is deciding waits for it, so
// a name it brings is a clash, a 409, never a unique key's 500.
func TestAScheduleMadeDuringAMoveWaitsForIt(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	c := newCarried(t, s, f)

	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), `INSERT INTO schedules (id, team_id, created_by, hub, name, objective, kind, rule, anchor, timezone, status, next_fire_at)
		VALUES (gen_random_uuid(), $1, $2, true, 'Daily tower walk check-in', 'o', 'every', '86400', now(), 'UTC', 'active', now() + interval '1 day')`,
		f.team.ID, c.member); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- c.moveTo(t, s, f, c.member) }()
	select {
	case err := <-done:
		t.Fatalf("the move did not wait for the schedule being made: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	var clash *NameClash
	if err := <-done; !errors.As(err, &clash) {
		t.Errorf("move = %v; want a clash", err)
	}
}

// Approving as new a sender already bound to their own user, as a second
// approval racing the first does, with a holder expected that is no user
// any more, moves nothing and refuses nothing.
func TestAnApprovalRacingOneBeforeItCarriesNothing(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	own := approveNew(t, s, f.channel, "919800000001", nil).UserID
	gone := uuid.New()
	row, err := s.BindSenderAsNew(t.Context(), db.ApproveSenderAsNewParams{
		ChannelID: f.channel.ID, SenderRef: "919800000001", Name: "Ravi", Role: "guest", ExpectedHolder: &gone,
	}, grantsAll)
	if err != nil || row.Linked != 1 || row.UserID != own {
		t.Errorf("BindSenderAsNew = %+v, %v; want linked to their own user, no error", row, err)
	}
}

// Approving a sender as someone new carries the history of the channel user
// who spoke through it last to the sender's own user, conversations of
// their own included, whoever approves it: the same sender speaks as them.
func TestApprovingAsNewCarriesTheLastHoldersOwnConversations(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	holder := approveNew(t, s, f.channel, "919800000009", nil).UserID
	if _, err := s.BindSender(t.Context(), db.ApproveSenderParams{ChannelID: f.channel.ID, SenderRef: "919800000001", UserID: holder}, readsNone); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UnbindSender(t.Context(), db.RemoveSenderParams{ChannelID: f.channel.ID, SenderRef: "919800000009", ExpectedHolder: &holder}); err != nil {
		t.Fatal(err)
	}
	scalar[uuid.UUID](t, s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind, user_id) VALUES ($1, $2, '919800000001@s.whatsapp.net', 'direct', $3) RETURNING id`,
		f.team.ID, f.channel.ID, holder)

	row, err := s.BindSenderAsNew(t.Context(), db.ApproveSenderAsNewParams{
		ChannelID: f.channel.ID, SenderRef: "919800000001", Name: "Ravi", Role: "guest", ExpectedHolder: &holder,
	}, grantsAll)
	if err != nil {
		t.Fatalf("BindSenderAsNew = %v; want the history carried", err)
	}
	if n := count(t, s, `SELECT count(*) FROM sessions WHERE user_id = $1 AND kind = 'direct'`, row.UserID); n != 1 {
		t.Errorf("the sender's own user has %d of the direct conversations, want 1", n)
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

// waitBlockedBy waits until another backend waits on a lock tx holds, so a
// test goes on once what it races is in place rather than after a guess.
func waitBlockedBy(t *testing.T, s *Store, tx pgx.Tx) {
	t.Helper()
	var pid int32
	if err := tx.QueryRow(t.Context(), `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if count(t, s, `SELECT count(*) FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid))`, pid) > 0 {
			return
		}
	}
	t.Fatal("nothing waited on the transaction's locks")
}

// deadlocked is an error Postgres broke a deadlock with.
func deadlocked(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "40P01"
}

// together runs each of fs at once, from one start, and is their errors.
func together(fs ...func() error) []error {
	start := make(chan struct{})
	errs := make([]error, len(fs))
	var wg sync.WaitGroup
	for i, f := range fs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = f()
		}()
	}
	close(start)
	wg.Wait()
	return errs
}

// Three moves into one member at once, and two moves each into the other's
// user, wait on each other in turn: users are locked, in one order, before
// a binding is written. A move whose new user went first is refused
// cleanly (ErrGone), never by a deadlock.
func TestConcurrentMovesDoNotDeadlock(t *testing.T) {
	t.Run("into one member", func(t *testing.T) {
		s := queryStore(t)
		f := newTeamWithChannel(t, s)
		member := mustCreateUser(t, s, "ann")
		mustJoin(t, s, f.team.ID, member, "member")
		for round := range 30 {
			var moves []func() error
			for i := range 3 {
				ref := fmt.Sprintf("9198%04d%04d", round, i)
				holder := approveNew(t, s, f.channel, ref, nil).UserID
				moves = append(moves, func() error {
					_, err := s.BindSender(t.Context(), db.ApproveSenderParams{
						ChannelID: f.channel.ID, SenderRef: ref, UserID: member, ExpectedHolder: &holder,
					}, readsAll)
					return err
				})
			}
			for _, err := range together(moves...) {
				if err != nil {
					t.Fatalf("round %d: a move into one member: %v", round, err)
				}
			}
		}
	})
	t.Run("into each other", func(t *testing.T) {
		s := queryStore(t)
		f := newTeamWithChannel(t, s)
		for round := range 30 {
			refs := []string{fmt.Sprintf("9197%04d0001", round), fmt.Sprintf("9197%04d0002", round)}
			users := []uuid.UUID{approveNew(t, s, f.channel, refs[0], nil).UserID, approveNew(t, s, f.channel, refs[1], nil).UserID}
			move := func(i int) func() error {
				return func() error {
					_, err := s.BindSender(t.Context(), db.ApproveSenderParams{
						ChannelID: f.channel.ID, SenderRef: refs[i], UserID: users[1-i], ExpectedHolder: &users[i],
					}, readsAll)
					return err
				}
			}
			for _, err := range together(move(0), move(1)) {
				if err != nil && !errors.Is(err, ErrGone) {
					t.Fatalf("round %d: opposed moves: %v; want each to land or find its user gone", round, err)
				}
			}
		}
	})
}

// Removing a channel user from the team at once with a move, a removal of
// their sender, or a delete of their channel, and a move or removal of a
// sender at once with its channel's delete, wait in turn: every path locks
// the channel, then users, then memberships and senders.
func TestRemovalsAndMovesDoNotDeadlock(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	member := mustCreateUser(t, s, "ann")
	mustJoin(t, s, f.team.ID, member, "member")
	for round := range 40 {
		ref := fmt.Sprintf("9196%04d0001", round)
		ch := mustCreateChannel(t, s, f.team.ID, "whatsapp", fmt.Sprintf("round-%d", round))
		guest := approveNew(t, s, ch, ref, nil).UserID
		mustEnsureSession(t, s, f.team.ID, ch.ID, fmt.Sprintf("%s@s.whatsapp.net", ref), "direct")
		bind := func() error {
			_, err := s.BindSender(t.Context(), db.ApproveSenderParams{ChannelID: ch.ID, SenderRef: ref, UserID: member, ExpectedHolder: &guest}, readsAll)
			return err
		}
		unbind := func() error {
			_, err := s.UnbindSender(t.Context(), db.RemoveSenderParams{ChannelID: ch.ID, SenderRef: ref, ExpectedHolder: &guest})
			return err
		}
		remove := func() error { return s.RemoveMember(t.Context(), f.team.ID, guest) }
		del := func() error { return s.DeleteChannel(t.Context(), ch.ID) }
		pair := [][2]func() error{{remove, bind}, {remove, unbind}, {remove, del}, {bind, del}, {unbind, del}}[round%5]
		for _, err := range together(pair[0], pair[1]) {
			if deadlocked(err) {
				t.Fatalf("round %d: deadlocked: %v", round, err)
			}
			if err != nil && !errors.Is(err, ErrGone) {
				t.Fatalf("round %d: %v", round, err)
			}
		}
	}
}

// A sender bound while its channel is being deleted waits for the delete
// to read the channel's users, or the delete for it: the user it binds is
// settled either way, never left a member speaking as nobody.
func TestABindWhileItsChannelIsDeletedIsSettled(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	var guest uuid.UUID
	if err := tx.QueryRow(t.Context(), `INSERT INTO users (issuer, subject) VALUES ('openarity:channel', $1) RETURNING id`,
		f.channel.ID.String()+":919800000001").Scan(&guest); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'guest')`, f.team.ID, guest); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), `INSERT INTO channel_senders (channel_id, sender_ref, user_id) VALUES ($1, '919800000001', $2)`, f.channel.ID, guest); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.DeleteChannel(t.Context(), f.channel.ID) }()
	waitBlockedBy(t, s, tx)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if userExists(t, s, guest) {
		t.Error("the user the bind made is left, speaking as nobody")
	}
}

// A move to a user deleted while it waits for them is refused as gone, a
// 409, not a foreign key's 500.
func TestAMoveToAUserDeletedMeanwhileIsGone(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	guest := approveNew(t, s, f.channel, "919800000001", nil).UserID
	member := mustCreateUser(t, s, "ann")
	mustJoin(t, s, f.team.ID, member, "member")
	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), `DELETE FROM users WHERE id = $1`, member); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.BindSender(t.Context(), db.ApproveSenderParams{
			ChannelID: f.channel.ID, SenderRef: "919800000001", UserID: member, ExpectedHolder: &guest,
		}, readsAll)
		done <- err
	}()
	waitBlockedBy(t, s, tx)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, ErrGone) {
		t.Fatalf("move = %v; want ErrGone", err)
	}
	if boundTo(t, s, f.channel, "919800000001") != guest {
		t.Error("a refused move moved the sender")
	}
}

// A channel user with nothing said but other history, a conversation of
// their own, is kept when their sender goes, out of the team: deleting them
// would blank or delete it.
func TestAChannelUserWithOnlyAConversationIsKeptOutOfTheTeam(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	guest := approveNew(t, s, f.channel, "919800000001", nil).UserID
	mustEnsureSession(t, s, f.team.ID, f.channel.ID, "919800000001@s.whatsapp.net", "direct")
	if _, err := s.pool.Exec(t.Context(), `UPDATE sessions SET user_id = $1 WHERE channel_id = $2`, guest, f.channel.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UnbindSender(t.Context(), db.RemoveSenderParams{ChannelID: f.channel.ID, SenderRef: "919800000001", ExpectedHolder: &guest}); err != nil {
		t.Fatal(err)
	}
	if !userExists(t, s, guest) || count(t, s, `SELECT count(*) FROM sessions WHERE user_id = $1`, guest) != 1 {
		t.Error("a user with a conversation of their own was deleted with it")
	}
	if count(t, s, `SELECT count(*) FROM team_members WHERE user_id = $1`, guest) != 0 {
		t.Error("kept with no sender, they are still a member")
	}
}

// Deleting a channel takes its senders, and settles each channel user it
// leaves speaking as nobody: one who said nothing is deleted, one who said
// something is kept out of the team, and one still speaking elsewhere is
// left alone.
func TestDeletingAChannelSettlesItsChannelUsers(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	spoke := newCarried(t, s, f).guest
	silent := approveNew(t, s, f.channel, "919800000002", nil).UserID
	if _, err := s.pool.Exec(t.Context(), `UPDATE team_members SET role = 'admin' WHERE user_id = $1`, spoke); err != nil {
		t.Fatal(err)
	}
	elsewhere := approveNew(t, s, f.channel, "919800000003", nil).UserID
	other := mustCreateChannel(t, s, f.team.ID, "whatsapp", "other")
	if _, err := s.BindSender(t.Context(), db.ApproveSenderParams{ChannelID: other.ID, SenderRef: "919800000003", UserID: elsewhere}, readsNone); err != nil {
		t.Fatal(err)
	}
	group := mustEnsureSession(t, s, f.team.ID, other.ID, "120363025246125499@g.us", "group")
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO messages (channel_id, session_id, user_id, external_id, text)
		VALUES ($1, $2, $3, 'M9', 'from the other channel')`, other.ID, group.ID, spoke); err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteChannel(t.Context(), f.channel.ID); err != nil {
		t.Fatal(err)
	}
	if userExists(t, s, silent) {
		t.Error("a channel user who said nothing is still there")
	}
	if !userExists(t, s, spoke) || count(t, s, `SELECT count(*) FROM team_members WHERE user_id = $1`, spoke) != 0 {
		t.Error("a channel user who spoke elsewhere was not kept out of the team")
	}
	if n, err := s.CountTeamAdmins(t.Context(), f.team.ID); err != nil || n != 1 {
		t.Errorf("CountTeamAdmins = %d, %v; want the member alone", n, err)
	}
	if count(t, s, `SELECT count(*) FROM team_members WHERE user_id = $1`, elsewhere) != 1 {
		t.Error("a channel user still speaking on another channel left the team")
	}
}

// A sender approved as someone new whose own user keeps a role the caller
// may not grant is refused in the transaction, and nothing moves; the role
// asked about is the kept one.
func TestApprovingAsNewAKeptRoleTheCallerMayNotGrantMovesNothing(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	own := approveNew(t, s, f.channel, "919800000001", nil).UserID
	if _, err := s.pool.Exec(t.Context(), `UPDATE team_members SET role = 'admin' WHERE user_id = $1`, own); err != nil {
		t.Fatal(err)
	}
	var asked string
	_, err := s.BindSenderAsNew(t.Context(), db.ApproveSenderAsNewParams{
		ChannelID: f.channel.ID, SenderRef: "919800000001", Name: "Ravi", Role: "guest", ExpectedHolder: &own,
	}, func(_ context.Context, role string) (bool, error) { asked = role; return false, nil })
	if !errors.Is(err, ErrRoleNotCovered) || asked != "admin" {
		t.Fatalf("BindSenderAsNew = %v, asked %q; want refused, asked of admin", err, asked)
	}
	if role, _ := s.FindTeamMember(t.Context(), db.FindTeamMemberParams{TeamID: f.team.ID, UserID: own}); role != "admin" {
		t.Errorf("role %q after a refusal", role)
	}
}

// Whether the caller may read every conversation is asked only of a move
// that would carry someone's own.
func TestOnlyAPrivateMoveAsksWhoMayReadIt(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	guest := approveNew(t, s, f.channel, "919800000001", nil).UserID
	member := mustCreateUser(t, s, "ann")
	mustJoin(t, s, f.team.ID, member, "member")
	asked := false
	if _, err := s.BindSender(t.Context(), db.ApproveSenderParams{
		ChannelID: f.channel.ID, SenderRef: "919800000001", UserID: member, ExpectedHolder: &guest,
	}, func(context.Context) (bool, error) { asked = true; return false, nil }); err != nil {
		t.Fatal(err)
	}
	if asked {
		t.Error("asked of a move that carries nothing of anyone's own")
	}
}

// A carry a name's unique key refuses, as a rename of the new user's
// schedule between the check and the carry makes it, is a clash, a 409.
func TestAUniqueNameRefusalIsAClash(t *testing.T) {
	for constraint, want := range map[string]string{"schedules_name_key": "a schedule", "watchers_name_key": "a watcher"} {
		c, ok := clashOf(fmt.Errorf("carry: %w", &pgconn.PgError{Code: "23505", ConstraintName: constraint}))
		if !ok || !strings.HasPrefix(c.Names[0], want) || !strings.Contains(c.Error(), "rename one") {
			t.Errorf("clashOf(%s) = %+v, %v", constraint, c, ok)
		}
	}
	if _, ok := clashOf(&pgconn.PgError{Code: "23505", ConstraintName: "users_pkey"}); ok {
		t.Error("another unique key read as a name clash")
	}
}

// A message sent as a sender is removed waits for the removal, and keeps
// its user.
func TestAMessageSentAsASenderIsRemovedIsKept(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	guest := approveNew(t, s, f.channel, "919800000001", nil).UserID
	group := mustEnsureSession(t, s, f.team.ID, f.channel.ID, "120363025246125486@g.us", "group")
	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), `INSERT INTO messages (channel_id, session_id, user_id, external_id, text)
		VALUES ($1, $2, $3, 'M1', 'still here')`, f.channel.ID, group.ID, guest); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.UnbindSender(t.Context(), db.RemoveSenderParams{ChannelID: f.channel.ID, SenderRef: "919800000001", ExpectedHolder: &guest})
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("the removal did not wait for the message: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !userExists(t, s, guest) || count(t, s, `SELECT count(*) FROM messages WHERE user_id = $1`, guest) != 1 {
		t.Error("the message sent during the removal went with the user")
	}
}

// A watcher the member makes while a move is deciding waits for it, and
// its name is a clash.
func TestAWatcherMadeDuringAMoveWaitsForIt(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	c := newCarried(t, s, f)
	scalar[uuid.UUID](t, s, `INSERT INTO watchers (id, team_id, created_by, hub, name, objective, source, hook_id, status)
		VALUES (gen_random_uuid(), $1, $2, true, 'Tower gate', 'o', 'webhook', $3, 'waiting_secret') RETURNING id`,
		f.team.ID, c.guest, "hook-"+uuid.NewString()[:16])
	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), `INSERT INTO watchers (id, team_id, created_by, hub, name, objective, source, hook_id, status)
		VALUES (gen_random_uuid(), $1, $2, true, 'Tower gate', 'o', 'webhook', $3, 'waiting_secret')`,
		f.team.ID, c.member, "hook-"+uuid.NewString()[:16]); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- c.moveTo(t, s, f, c.member) }()
	select {
	case err := <-done:
		t.Fatalf("the move did not wait for the watcher being made: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	var clash *NameClash
	if err := <-done; !errors.As(err, &clash) {
		t.Errorf("move = %v; want a clash", err)
	}
}

// A schedule of the member's renamed to a name the move brings, while the
// move is deciding, is not held back by the users' lock: the name's unique
// key refuses the carry, and the move is a clash that moves nothing.
func TestARenameDuringAMoveIsAClash(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	c := newCarried(t, s, f)
	theirs := scalar[uuid.UUID](t, s, `INSERT INTO schedules (id, team_id, created_by, hub, name, objective, kind, rule, anchor, timezone, status, next_fire_at)
		VALUES (gen_random_uuid(), $1, $2, true, 'Evening check-in', 'o', 'every', '86400', now(), 'UTC', 'active', now() + interval '1 day') RETURNING id`,
		f.team.ID, c.member)
	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), `UPDATE schedules SET name = 'Daily tower walk check-in' WHERE id = $1`, theirs); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- c.moveTo(t, s, f, c.member) }()
	waitBlockedBy(t, s, tx)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	var clash *NameClash
	if err := <-done; !errors.As(err, &clash) {
		t.Fatalf("move = %v; want a clash", err)
	}
	if boundTo(t, s, f.channel, "919800000001") != c.guest {
		t.Error("a refused move moved the sender")
	}
}

// A bind takes its channel before its users, as a channel's delete does.
// A new binding's foreign key shares the channel, so a bind that locked its
// user first would wait on the delete for the channel while the delete
// waits on it for the user; taken first, the bind waits holding nothing.
func TestABindTakesItsChannelBeforeItsUsers(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	guest := approveNew(t, s, f.channel, "919800000001", nil).UserID

	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), `SELECT id FROM channels WHERE id = $1 FOR UPDATE`, f.channel.ID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		// "This is Ravi too": a second sender, bound to the same user.
		_, err := s.BindSender(t.Context(), db.ApproveSenderParams{
			ChannelID: f.channel.ID, SenderRef: "919800000002", UserID: guest,
		}, readsAll)
		done <- err
	}()
	waitBlockedBy(t, s, tx)
	if _, err := tx.Exec(t.Context(), `SET LOCAL lock_timeout = '2s'`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), `SELECT id FROM users WHERE id = $1 FOR UPDATE`, guest); err != nil {
		t.Fatalf("the bind held its user while it waited for the channel: %v", err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
