package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// heldAsAFinish is a transaction holding a person's membership, as a memory
// request being finished holds it before anything else, and its backend.
func heldAsAFinish(t *testing.T, s *Store, team, user uuid.UUID) (pgx.Tx, int) {
	t.Helper()
	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) })
	if _, err := tx.Exec(t.Context(), `SELECT 1 FROM team_members WHERE team_id = $1 AND user_id = $2 FOR SHARE`, team, user); err != nil {
		t.Fatal(err)
	}
	var pid int
	if err := tx.QueryRow(t.Context(), `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	return tx, pid
}

// waitBlockedBy waits for another backend to wait on one, and fails the
// test when none ever does.
func waitBlockedBy(t *testing.T, s *Store, pid int, what string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for count(t, s, `SELECT count(*) FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid))`, pid) == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%s: never", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A removal from the team, run as RemoveMember runs it, while a person's
// request is finished: the removal waits on the membership holding nothing
// of the finish's, so the finish goes on to the request and both commit.
func TestARemovalWaitsOnTheMembershipFirst(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	guest := approveNew(t, s, f.channel, "919800000001", nil).UserID
	var request uuid.UUID
	if err := s.pool.QueryRow(t.Context(), `INSERT INTO memory_requests (team_id, user_id, scope, text)
		VALUES ($1, $2, 'user', 'Ravi works in IST.') RETURNING id`, f.team.ID, guest).Scan(&request); err != nil {
		t.Fatal(err)
	}
	finish, pid := heldAsAFinish(t, s, f.team.ID, guest)
	removed := make(chan error, 1)
	go func() { removed <- s.RemoveMember(context.WithoutCancel(t.Context()), f.team.ID, guest) }()
	waitBlockedBy(t, s, pid, "the removal waits on the membership")

	if _, err := finish.Exec(t.Context(), `SELECT 1 FROM memory_requests WHERE id = $1 FOR UPDATE`, request); err != nil {
		t.Fatalf("the finish, holding its request: %v", err)
	}
	if err := finish.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-removed; err != nil {
		t.Fatalf("RemoveMember: %v", err)
	}
	if n := count(t, s, `SELECT count(*) FROM memory_requests WHERE user_id = $1`, guest); n != 0 {
		t.Errorf("%d requests left for a person removed", n)
	}
}

// A channel user left with no sender, deleted while a memory of theirs is
// written: the delete waits on the membership before it locks the user, so
// the write's reference to the user goes through and both commit.
func TestALostChannelUserWaitsOnTheMembershipFirst(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	guest := approveNew(t, s, f.channel, "919800000001", nil).UserID
	finish, pid := heldAsAFinish(t, s, f.team.ID, guest)
	unbound := make(chan error, 1)
	go func() {
		_, err := s.UnbindSender(context.WithoutCancel(t.Context()), db.RemoveSenderParams{
			ChannelID: f.channel.ID, SenderRef: "919800000001", ExpectedHolder: &guest,
		})
		unbound <- err
	}()
	waitBlockedBy(t, s, pid, "the delete waits on the membership")

	// The lock a memory inserted for the person takes on their user.
	if _, err := finish.Exec(t.Context(), `SELECT 1 FROM users WHERE id = $1 FOR KEY SHARE`, guest); err != nil {
		t.Fatalf("the finish, writing the memory: %v", err)
	}
	if err := finish.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-unbound; err != nil {
		t.Fatalf("UnbindSender: %v", err)
	}
	if userExists(t, s, guest) {
		t.Error("the channel user is still there with no sender")
	}
}
