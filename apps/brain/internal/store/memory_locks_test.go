package store

import (
	"bytes"
	"context"
	"fmt"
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

// waitBlockedOn waits for another backend to wait on one, and fails the
// test when none ever does.
func waitBlockedOn(t *testing.T, s *Store, pid int, what string) {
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
	waitBlockedOn(t, s, pid, "the removal waits on the membership")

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
	waitBlockedOn(t, s, pid, "the delete waits on the membership")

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

// whatTheyHave writes a memory of their own and a request for one for a
// person in a team.
func whatTheyHave(t *testing.T, s *Store, team, user uuid.UUID) {
	t.Helper()
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO memories (team_id, scope, user_id, text, source)
		VALUES ($1, 'user', $2, 'Works in IST.', 'person')`, team, user); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO memory_requests (team_id, user_id, scope, text)
		VALUES ($1, $2, 'user', 'I work in IST.')`, team, user); err != nil {
		t.Fatal(err)
	}
}

// A sender approved for a channel user while their last binding is removed:
// the removal waits for the approval, then finds them with a sender and
// leaves them whole: their membership, their memories and both bindings'
// user.
func TestASenderBoundWhileTheUserIsDeletedKeepsThem(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	guest := approveNew(t, s, f.channel, "919800000001", nil).UserID
	whatTheyHave(t, s, f.team.ID, guest)
	record(t, s, f.channel.ID, "919800000002", "Ravi again")

	// An approval of the second sender for the guest, held open, as
	// BindSender runs it.
	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) })
	approval := db.New(tx)
	if err := approval.LockChannelUser(t.Context(), guest); err != nil {
		t.Fatal(err)
	}
	if row, err := approval.ApproveSender(t.Context(), db.ApproveSenderParams{ChannelID: f.channel.ID, SenderRef: "919800000002", UserID: guest}); err != nil || row.Linked != 1 {
		t.Fatalf("ApproveSender: %v, %+v", err, row)
	}
	var pid int
	if err := tx.QueryRow(t.Context(), `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	unbound := make(chan error, 1)
	go func() {
		_, err := s.UnbindSender(context.WithoutCancel(t.Context()), db.RemoveSenderParams{
			ChannelID: f.channel.ID, SenderRef: "919800000001", ExpectedHolder: &guest,
		})
		unbound <- err
	}()
	waitBlockedOn(t, s, pid, "the removal waits on the approval")
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-unbound; err != nil {
		t.Fatalf("UnbindSender: %v", err)
	}
	if !userExists(t, s, guest) || boundTo(t, s, f.channel, "919800000002") != guest {
		t.Fatal("the guest, or their new binding, is gone")
	}
	if n := count(t, s, `SELECT count(*) FROM team_members WHERE user_id = $1`, guest); n != 1 {
		t.Errorf("%d memberships, want the guest's one", n)
	}
	if n := count(t, s, `SELECT count(*) FROM memories WHERE user_id = $1`, guest) + count(t, s, `SELECT count(*) FROM memory_requests WHERE user_id = $1`, guest); n != 2 {
		t.Errorf("%d memories and requests left, want both", n)
	}
}

// While a channel user's removal holds them, a sender bound to them waits
// for it.
func TestABindWaitsWhileItsUserIsHeld(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	guest := approveNew(t, s, f.channel, "919800000001", nil).UserID
	record(t, s, f.channel.ID, "919800000002", "Ravi again")

	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) })
	if err := db.New(tx).LockChannelUser(t.Context(), guest); err != nil {
		t.Fatal(err)
	}
	var pid int
	if err := tx.QueryRow(t.Context(), `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	bound := make(chan error, 1)
	go func() {
		_, err := s.BindSender(context.WithoutCancel(t.Context()), db.ApproveSenderParams{
			ChannelID: f.channel.ID, SenderRef: "919800000002", UserID: guest,
		}, readsAll)
		bound <- err
	}()
	waitBlockedOn(t, s, pid, "the bind waits on the held user")
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-bound; err != nil {
		t.Fatalf("BindSender: %v", err)
	}
}

// A removal waits on a bind or unbind holding the user, and goes after it:
// without the hold, a bind moving the user's last sender and the removal
// each wait on a row the other holds.
func TestARemovalWaitsWhileItsUserIsHeld(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	guest := approveNew(t, s, f.channel, "919800000001", nil).UserID

	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) })
	if err := db.New(tx).LockChannelUser(t.Context(), guest); err != nil {
		t.Fatal(err)
	}
	var pid int
	if err := tx.QueryRow(t.Context(), `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	removed := make(chan error, 1)
	go func() { removed <- s.RemoveMember(context.WithoutCancel(t.Context()), f.team.ID, guest) }()
	waitBlockedOn(t, s, pid, "the removal waits on the held user")
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-removed; err != nil {
		t.Fatalf("RemoveMember: %v", err)
	}
	if n := count(t, s, `SELECT count(*) FROM users WHERE id = $1`, guest); n != 0 {
		t.Error("the channel user outlived their removal")
	}
}

// A login user's sender moved to someone else leaves them as they were:
// their membership, memories and requests.
func TestALoginUsersSenderMovedLeavesThemWhole(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	ann := mustCreateUser(t, s, "ann")
	ben := mustCreateUser(t, s, "ben")
	mustJoin(t, s, f.team.ID, ann, "member")
	mustJoin(t, s, f.team.ID, ben, "member")
	whatTheyHave(t, s, f.team.ID, ann)
	record(t, s, f.channel.ID, "919800000001", "Ann")
	if _, err := s.BindSender(t.Context(), db.ApproveSenderParams{ChannelID: f.channel.ID, SenderRef: "919800000001", UserID: ann}, readsAll); err != nil {
		t.Fatal(err)
	}
	if row, err := s.BindSender(t.Context(), db.ApproveSenderParams{
		ChannelID: f.channel.ID, SenderRef: "919800000001", UserID: ben, ExpectedHolder: &ann,
	}, readsAll); err != nil || row.Linked != 1 {
		t.Fatalf("moving the sender: %v, %+v", err, row)
	}
	if !userExists(t, s, ann) || count(t, s, `SELECT count(*) FROM team_members WHERE user_id = $1`, ann) != 1 {
		t.Fatal("the login user, or their membership, is gone")
	}
	if n := count(t, s, `SELECT count(*) FROM memories WHERE user_id = $1`, ann) + count(t, s, `SELECT count(*) FROM memory_requests WHERE user_id = $1`, ann); n != 2 {
		t.Errorf("%d memories and requests left, want both", n)
	}
}

// The forgets are guarded in themselves: called for a user who logs in, or
// a channel user a sender still speaks as, each deletes nothing.
func TestTheForgetsLeaveAUserWhoIsNotLost(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	ann := mustCreateUser(t, s, "ann")
	mustJoin(t, s, f.team.ID, ann, "member")
	guest := approveNew(t, s, f.channel, "919800000001", nil).UserID
	for _, user := range []uuid.UUID{ann, guest} {
		whatTheyHave(t, s, f.team.ID, user)
		if err := s.ForgetChannelUserMemberships(t.Context(), user); err != nil {
			t.Fatal(err)
		}
		if err := s.ForgetChannelUserMemoryRequests(t.Context(), user); err != nil {
			t.Fatal(err)
		}
		if err := s.ForgetChannelUserMemories(t.Context(), user); err != nil {
			t.Fatal(err)
		}
		if n := count(t, s, `SELECT count(*) FROM team_members WHERE user_id = $1`, user); n != 1 {
			t.Errorf("%s: %d memberships left, want 1", user, n)
		}
		if n := count(t, s, `SELECT count(*) FROM memory_requests WHERE user_id = $1`, user); n != 1 {
			t.Errorf("%s: %d requests left, want 1", user, n)
		}
		if n := count(t, s, `SELECT count(*) FROM memories WHERE user_id = $1`, user); n != 1 {
			t.Errorf("%s: %d memories left, want 1", user, n)
		}
	}
}

// A channel user left with no sender goes with their memories and their
// requests for one.
func TestALostChannelUserGoesWithWhatTheyHad(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	guest := approveNew(t, s, f.channel, "919800000001", nil).UserID
	whatTheyHave(t, s, f.team.ID, guest)
	if removed, err := s.UnbindSender(t.Context(), db.RemoveSenderParams{
		ChannelID: f.channel.ID, SenderRef: "919800000001", ExpectedHolder: &guest,
	}); err != nil || !removed {
		t.Fatalf("UnbindSender: %v, %v", err, removed)
	}
	if userExists(t, s, guest) {
		t.Error("the channel user is still there with no sender")
	}
	if n := count(t, s, `SELECT count(*) FROM memories WHERE user_id = $1`, guest) + count(t, s, `SELECT count(*) FROM memory_requests WHERE user_id = $1`, guest); n != 0 {
		t.Errorf("%d memories and requests left for a deleted user", n)
	}
}

// Two channel users' locks are taken in the order of their ids. A bind
// moving a sender between them waits on the lower one holding nothing, so
// another writer holding the lower and taking the higher never deadlocks
// with it.
func TestABindHoldsItsUsersInIDOrder(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	guest := approveNew(t, s, f.channel, "919800000001", nil).UserID
	// The member's id above the guest's: the bind names the member first, so
	// only this way round does taking them as named, not sorted, deadlock.
	member := mustCreateUser(t, s, "ann")
	for i := 0; bytes.Compare(member[:], guest[:]) < 0; i++ {
		member = mustCreateUser(t, s, fmt.Sprintf("ann%d", i))
	}
	mustJoin(t, s, f.team.ID, member, "member")
	lower, higher := guest, member
	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) })
	other := db.New(tx)
	if err := other.LockChannelUser(t.Context(), lower); err != nil {
		t.Fatal(err)
	}
	var pid int
	if err := tx.QueryRow(t.Context(), `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	moved := make(chan error, 1)
	go func() {
		_, err := s.BindSender(context.WithoutCancel(t.Context()), db.ApproveSenderParams{
			ChannelID: f.channel.ID, SenderRef: "919800000001", UserID: member, ExpectedHolder: &guest,
		}, readsAll)
		moved <- err
	}()
	waitBlockedOn(t, s, pid, "the move waits on the lower user")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := other.LockChannelUser(ctx, higher); err != nil {
		t.Fatalf("taking the higher user beside the move: %v", err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-moved; err != nil {
		t.Fatalf("BindSender: %v", err)
	}
	if boundTo(t, s, f.channel, "919800000001") != member {
		t.Error("the sender did not move")
	}
}

// A sender approved as someone new waits while the user holding it is held.
func TestABindAsNewWaitsWhileItsHolderIsHeld(t *testing.T) {
	s := queryStore(t)
	f := newTeamWithChannel(t, s)
	guest := approveNew(t, s, f.channel, "919800000001", nil).UserID

	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) })
	if err := db.New(tx).LockChannelUser(t.Context(), guest); err != nil {
		t.Fatal(err)
	}
	var pid int
	if err := tx.QueryRow(t.Context(), `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	moved := make(chan db.ApproveSenderAsNewRow, 1)
	failed := make(chan error, 1)
	go func() {
		row, err := s.BindSenderAsNew(context.WithoutCancel(t.Context()), db.ApproveSenderAsNewParams{
			ChannelID: f.channel.ID, SenderRef: "919800000001", Name: "Ravi K", Role: "guest", ExpectedHolder: &guest,
		}, grantsAll)
		failed <- err
		moved <- row
	}()
	waitBlockedOn(t, s, pid, "the approval waits on the held user")
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-failed; err != nil {
		t.Fatalf("BindSenderAsNew: %v", err)
	}
	if row := <-moved; boundTo(t, s, f.channel, "919800000001") != row.UserID || !userExists(t, s, row.UserID) {
		t.Error("the sender is not bound to the user the approval made")
	}
}
