package runtime

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// bindCarryingRuns is a sender's bind moving the run's user to another:
// both users held, as lockUsers holds them, and the runs naming the old one
// rewritten first, an order CarryUser's one statement may take, since it
// promises none among the tables it rewrites. It returns the bind, its
// backend and the user it moves to.
func bindCarryingRuns(t *testing.T, a waitingRun) (pgx.Tx, int32, uuid.UUID) {
	t.Helper()
	ctx := t.Context()
	var to uuid.UUID
	if err := a.raw.QueryRow(ctx, `INSERT INTO users (issuer, subject) VALUES ('dev', $1) RETURNING id`, uuid.NewString()).Scan(&to); err != nil {
		t.Fatal(err)
	}
	// A direct conversation is with its person, whom a bind carries.
	if _, err := a.raw.Exec(ctx, `UPDATE sessions SET user_id = $1 WHERE id = $2`, a.user, a.run.SessionID); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, a.raw.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.WithoutCancel(ctx)) })
	bind, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bind.Rollback(context.WithoutCancel(ctx)) })
	var pid int32
	if err := bind.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.New(bind).LockUsers(ctx, []uuid.UUID{a.user, to}); err != nil {
		t.Fatal(err)
	}
	if _, err := bind.Exec(ctx, `UPDATE runs SET user_id = $1 WHERE user_id = $2`, to, a.user); err != nil {
		t.Fatalf("the bind carrying the run: %v", err)
	}
	return bind, pid, to
}

// finishBind waits for something to wait on the bind, then carries the rest
// of the user's rows, the conversation among them, and commits.
func finishBind(t *testing.T, a waitingRun, bind pgx.Tx, pid int32, to uuid.UUID) {
	t.Helper()
	ctx := t.Context()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var n int
		if err := a.raw.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid))`, pid).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("nothing waited on the bind")
		}
	}
	if err := db.New(bind).CarryUser(ctx, db.CarryUserParams{FromUser: a.user, ToUser: to}); err != nil {
		t.Fatalf("the bind carrying the conversation: %v", err)
	}
	if err := bind.Commit(ctx); err != nil {
		t.Fatalf("the bind: %v", err)
	}
}

func within(t *testing.T, done <-chan error, what string) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatalf("%s never ended", what)
		return nil
	}
}

// A park writes its run, and queues it again when nothing of its tree is
// pending. A bind carrying the run's user may rewrite the run before the
// conversation, so the park waits for the user first.
func TestAParkWaitsForABindHoldingItsRunsUser(t *testing.T) {
	a := waitingIn(t, "member", false)
	a.answered(t)
	bind, pid, to := bindCarryingRuns(t, a)

	done := make(chan error, 1)
	go func() {
		_, err := parkAndReply(context.WithoutCancel(t.Context()), a.store, a.parking("Done."))
		done <- err
	}()
	finishBind(t, a, bind, pid, to)
	if err := within(t, done, "the park"); err != nil {
		t.Fatalf("park: %v", err)
	}
}

// A wait for a room ended queues its root again when nothing else of its
// tree waits, writing the root's run, so it too waits for the user first.
func TestAWaitEndedWaitsForABindHoldingItsRunsUser(t *testing.T) {
	a := waitingIn(t, "member", false)
	a.answered(t)
	if _, err := a.raw.Exec(t.Context(), `UPDATE runs SET status = 'waiting', worker = NULL, heartbeat_at = NULL, waiting_since = now() WHERE id = $1`, a.run.ID); err != nil {
		t.Fatal(err)
	}
	var wait uuid.UUID
	if err := a.raw.QueryRow(t.Context(), `INSERT INTO room_waits (team_id, run_id, root_run_id, session_id, reason, retry_at)
		VALUES ($1, $2, $2, $3, 'full', now()) RETURNING id`, a.run.TeamID, a.run.ID, a.run.SessionID).Scan(&wait); err != nil {
		t.Fatal(err)
	}
	bind, pid, to := bindCarryingRuns(t, a)

	done := make(chan error, 1)
	go func() {
		again, err := endRoomWait(context.WithoutCancel(t.Context()), a.store,
			db.ListDueRoomWaitsRow{ID: wait, TeamID: a.run.TeamID, SessionID: a.run.SessionID, RootRunID: a.run.ID}, roomEndedGaveUp)
		if err == nil && again == nil {
			t.Error("the run was not queued again: nothing wrote it")
		}
		done <- err
	}()
	finishBind(t, a, bind, pid, to)
	if err := within(t, done, "the wait's end"); err != nil {
		t.Fatalf("endRoomWait: %v", err)
	}
}

// An answer from someone other than the run's person queues the run again,
// writing it: the answer holds both people, in id order, before the
// conversation, so a bind carrying the run's person is waited for.
func TestAnAnswerByAnotherWaitsForABindHoldingTheRunsUser(t *testing.T) {
	a := waitingIn(t, "member", false)
	a.park(t, "OK to open it?")
	var kim uuid.UUID
	if err := a.raw.QueryRow(t.Context(), `INSERT INTO users (issuer, subject) VALUES ('dev', $1) RETURNING id`, uuid.NewString()).Scan(&kim); err != nil {
		t.Fatal(err)
	}
	bind, pid, to := bindCarryingRuns(t, a)

	done := make(chan error, 1)
	go func() {
		_, again, err := decideApproval(context.WithoutCancel(t.Context()), a.store, decision{
			ID: a.req.ID, TeamID: a.run.TeamID, By: kim, Status: "approved", Scope: "once", Via: "dashboard",
			Allowed: func(db.Approval) error { return nil },
		})
		if err == nil && again == nil {
			t.Error("the run was not queued again: nothing wrote it")
		}
		done <- err
	}()
	finishBind(t, a, bind, pid, to)
	if err := within(t, done, "the answer"); err != nil {
		t.Fatalf("decideApproval: %v", err)
	}
}
