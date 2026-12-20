package store

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/holds"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/storetest"
)

// A run that finishes with a message left over starts a follow-up naming its
// user, and a cancelled one a schedule started still counts on the schedule
// its user made. A bind holding that user, which then carries the user's
// rows, is waited for before the session is taken: the finish holds nothing
// the bind wants, so neither is broken off as a deadlock, and a follow-up
// names the user the run was carried to.
//
// CarryUser rewrites the user's schedules and conversations in one
// statement, in no promised order; the cancelled row has the bind take the
// schedule first, the order that would deadlock a finish holding the session.
func TestAFinishWaitsForABindHoldingItsUser(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name      string
		dashboard bool // carryOn rather than answerChannel
		deleteOld bool // the bind deletes the user it carried from
		cancelled bool // a schedule's run, cancelled: counted, no follow-up
	}{
		{name: "channel"},
		{name: "channel-deleted", deleteOld: true},
		{name: "dashboard", dashboard: true},
		{name: "cancelled-scheduled", cancelled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := queryStore(t)
			c := newConversation(t, s, "finish-held-"+tc.name)
			to := insertUser(t, s, "dev", "finish-held-to-"+tc.name)
			var r db.Run
			var err error
			if tc.dashboard {
				r, err = s.CreateRun(t.Context(), db.CreateRunParams{
					ID: uuid.New(), TeamID: c.team, SessionID: c.session.ID, UserID: &c.user,
					AgentID: insertAgent(t, s, c.team, "triage"), Input: "audit the exports",
				})
			} else {
				r, err = c.startRun(t, s.Queries, nil, "hello")
			}
			if err != nil {
				t.Fatalf("starting the run: %v", err)
			}
			running(t, s, r.ID)
			if err := s.AddSteer(t.Context(), db.AddSteerParams{RunID: r.ID, Text: "one more thing"}); err != nil {
				t.Fatalf("AddSteer: %v", err)
			}
			var schedule uuid.UUID
			if tc.cancelled {
				schedule = firedSchedule(t, s, c, r.ID)
			}

			bind, bq := openBind(t, s, c.user, to)
			if tc.cancelled {
				if _, err := bind.Exec(t.Context(), `UPDATE schedules SET created_by = $1 WHERE id = $2`, to, schedule); err != nil {
					t.Fatalf("the bind carrying the schedule: %v", err)
				}
			}

			type result struct {
				followUp uuid.UUID
				err      error
			}
			finished := make(chan result, 1)
			go func() {
				out, status := "Done.", "succeeded"
				p := db.FinishRunParams{ID: r.ID, Worker: "w-1", Status: status, Output: &out}
				if tc.cancelled {
					status = "cancelled"
					p = db.FinishRunParams{ID: r.ID, Worker: "w-1", Status: status}
				}
				_, followUp, err := s.FinishRunWithEvent(t.Context(), p,
					db.AppendRunEventParams{RunID: r.ID, Kind: "finished", Payload: []byte(`{"status":"` + status + `"}`), Worker: "w-1"})
				finished <- result{followUp, err}
			}()
			waitBlockedBy(t, s, bind)

			if err := bq.CarryUser(t.Context(), db.CarryUserParams{FromUser: c.user, ToUser: to}); err != nil {
				t.Fatalf("the bind carrying the conversation: %v", err)
			}
			if tc.deleteOld {
				if _, err := bind.Exec(t.Context(), `DELETE FROM users WHERE id = $1`, c.user); err != nil {
					t.Fatalf("the bind deleting the user: %v", err)
				}
			}
			if err := bind.Commit(t.Context()); err != nil {
				t.Fatalf("the bind: %v", err)
			}

			var got result
			select {
			case got = <-finished:
			case <-time.After(10 * time.Second):
				t.Fatal("the finish never ended")
			}
			if got.err != nil {
				t.Fatalf("FinishRunWithEvent: %v", got.err)
			}
			if tc.cancelled {
				if got.followUp != uuid.Nil {
					t.Errorf("a cancelled run started %s", got.followUp)
				}
				if o := scalar[string](t, s, `SELECT outcome FROM schedule_fires WHERE run_id = $1`, r.ID); o != "cancelled" {
					t.Errorf("the fire's outcome is %s, want cancelled", o)
				}
				return
			}
			if got.followUp == uuid.Nil {
				t.Fatal("the leftover message started no follow-up")
			}
			next, err := s.GetRun(t.Context(), got.followUp)
			if err != nil {
				t.Fatalf("GetRun: %v", err)
			}
			if next.UserID == nil || *next.UserID != to {
				t.Errorf("the follow-up names user %v, want %s, whom the bind carried the run to", next.UserID, to)
			}
		})
	}
}

// Cancelling a schedule's queued run counts it on the schedule its user
// made, as a finish does, so a bind holding that user is waited for first.
func TestACancelWaitsForABindHoldingItsUser(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	c := newConversation(t, s, "cancel-held")
	to := insertUser(t, s, "dev", "cancel-held-to")
	r, err := c.startRun(t, s.Queries, nil, "hello")
	if err != nil {
		t.Fatalf("starting the run: %v", err)
	}
	schedule := firedSchedule(t, s, c, r.ID)

	bind, bq := openBind(t, s, c.user, to)
	if _, err := bind.Exec(t.Context(), `UPDATE schedules SET created_by = $1 WHERE id = $2`, to, schedule); err != nil {
		t.Fatalf("the bind carrying the schedule: %v", err)
	}

	cancelled := make(chan error, 1)
	go func() {
		_, err := s.RequestRunCancel(t.Context(), r.ID)
		cancelled <- err
	}()
	waitBlockedBy(t, s, bind)

	if err := bq.CarryUser(t.Context(), db.CarryUserParams{FromUser: c.user, ToUser: to}); err != nil {
		t.Fatalf("the bind carrying the conversation: %v", err)
	}
	if err := bind.Commit(t.Context()); err != nil {
		t.Fatalf("the bind: %v", err)
	}
	select {
	case err := <-cancelled:
		if err != nil {
			t.Fatalf("RequestRunCancel: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the cancel never ended")
	}
	if o := scalar[string](t, s, `SELECT outcome FROM schedule_fires WHERE run_id = $1`, r.ID); o != "cancelled" {
		t.Errorf("the fire's outcome is %s, want cancelled", o)
	}
}

// A run reading a steer takes the oldest message waiting in its conversation.
// A bind carrying the run's user rewrites that message, then the
// conversation, so the run waits for the user before it takes either.
func TestASteerTakenWaitsForABindHoldingItsUser(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	c := newConversation(t, s, "steer-held")
	to := insertUser(t, s, "dev", "steer-held-to")
	r, err := c.startRun(t, s.Queries, nil, "hello")
	if err != nil {
		t.Fatalf("starting the run: %v", err)
	}
	running(t, s, r.ID)
	m := c.says(t, s, "m-1", "one more thing")
	exec(t, s, `UPDATE messages SET asks = true WHERE id = $1`, m)
	// A direct conversation is with its person, whom a bind carries.
	exec(t, s, `UPDATE sessions SET user_id = $1 WHERE id = $2`, c.user, c.session.ID)

	bind, bq := openBind(t, s, c.user, to)
	// The order CarryUser may take: the messages, then the conversation.
	if _, err := bind.Exec(t.Context(), `UPDATE messages SET user_id = $1 WHERE user_id = $2`, to, c.user); err != nil {
		t.Fatalf("the bind carrying the messages: %v", err)
	}

	taken := make(chan error, 1)
	go func() { taken <- s.ConsumeSteer(t.Context(), r.ID) }()
	waitBlockedBy(t, s, bind)

	if err := bq.CarryUser(t.Context(), db.CarryUserParams{FromUser: c.user, ToUser: to}); err != nil {
		t.Fatalf("the bind carrying the conversation: %v", err)
	}
	if err := bind.Commit(t.Context()); err != nil {
		t.Fatalf("the bind: %v", err)
	}
	select {
	case err := <-taken:
		if err != nil {
			t.Fatalf("ConsumeSteer: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the steer was never taken")
	}
	if n := count(t, s, `SELECT count(*) FROM messages WHERE id = $1 AND consumed_by = $2`, m, r.ID); n != 1 {
		t.Error("the run did not take the message")
	}
}

// firedSchedule is a schedule the conversation's user made, and its fire
// that started run.
func firedSchedule(t *testing.T, s *Store, c conversation, run uuid.UUID) uuid.UUID {
	t.Helper()
	schedule := scalar[uuid.UUID](t, s, `INSERT INTO schedules (id, team_id, created_by, hub, name, objective, kind, rule, anchor, timezone, status, next_fire_at)
		VALUES (gen_random_uuid(), $1, $2, true, 'Walk', 'o', 'every', '86400', now(), 'UTC', 'active', now() + interval '1 day') RETURNING id`,
		c.team, c.user)
	exec(t, s, `INSERT INTO schedule_fires (schedule_id, team_id, scheduled_for, outcome, run_id) VALUES ($1, $2, now(), 'started', $3)`,
		schedule, c.team, run)
	return schedule
}

// openBind is a bind's transaction holding its users, as lockUsers holds
// them, rolled back at the test's end unless committed.
func openBind(t *testing.T, s *Store, users ...uuid.UUID) (pgx.Tx, *db.Queries) {
	t.Helper()
	bind, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	t.Cleanup(func() { _ = bind.Rollback(context.WithoutCancel(t.Context())) })
	bq := db.New(bind)
	if _, err := bq.LockUsers(t.Context(), users); err != nil {
		t.Fatalf("LockUsers: %v", err)
	}
	return bind, bq
}

// A question nobody answered expires under its root's conversation and
// queues the root again, rewriting the root's run row. A bind carrying the
// run's user may rewrite that row before the conversation, so the expiry
// waits for the user first.
func TestAnExpiryWaitsForABindHoldingItsRunsUser(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	c := newConversation(t, s, "expiry-held")
	to := insertUser(t, s, "dev", "expiry-held-to")
	r, err := c.startRun(t, s.Queries, nil, "hello")
	if err != nil {
		t.Fatalf("starting the run: %v", err)
	}
	running(t, s, r.ID)
	exec(t, s, `UPDATE sessions SET user_id = $1 WHERE id = $2`, c.user, c.session.ID)
	q := ask(t, s, r.ID, "c1", "Which tag?")
	storetest.Park(t, s.pool, r.ID)
	exec(t, s, `UPDATE questions SET expires_at = now() - interval '1 second' WHERE id = $1`, q.ID)

	bind, bq := openBind(t, s, c.user, to)
	// The order CarryUser may take: the runs, then the conversation.
	if _, err := bind.Exec(t.Context(), `UPDATE runs SET user_id = $1 WHERE user_id = $2`, to, c.user); err != nil {
		t.Fatalf("the bind carrying the run: %v", err)
	}

	type result struct {
		expired bool
		err     error
	}
	done := make(chan result, 1)
	go func() {
		ok, _, err := s.ExpireQuestionOf(t.Context(), q.ID, r.ID)
		done <- result{ok, err}
	}()
	waitBlockedBy(t, s, bind)

	if err := bq.CarryUser(t.Context(), db.CarryUserParams{FromUser: c.user, ToUser: to}); err != nil {
		t.Fatalf("the bind carrying the conversation: %v", err)
	}
	if err := bind.Commit(t.Context()); err != nil {
		t.Fatalf("the bind: %v", err)
	}
	select {
	case got := <-done:
		if got.err != nil || !got.expired {
			t.Fatalf("ExpireQuestionOf = %v, %v; want expired", got.expired, got.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the expiry never ended")
	}
}

// A child names its parent's user (StartChildRun copies it), so ending one,
// or reaping a parent's, writes rows a bind of that user rewrites: the user
// is waited for before the conversation.
func TestAChildsEndWaitsForABindHoldingItsUser(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		end  func(s *Store, parent, child db.Run) error
	}{
		{name: "finish", end: func(s *Store, _, child db.Run) error {
			out := "Reconciled."
			_, _, err := s.FinishRunWithEvent(t.Context(),
				db.FinishRunParams{ID: child.ID, Worker: "w1", Status: "succeeded", Output: &out},
				db.AppendRunEventParams{RunID: child.ID, Kind: "finished", Payload: []byte(`{"status":"succeeded"}`), Worker: "w1"})
			return err
		}},
		{name: "reap", end: func(s *Store, parent, child db.Run) error {
			reaped, err := s.ReapChildren(t.Context(), db.ReapChildrenParams{ParentID: parent.ID, Reason: "its parent was resumed"})
			if err == nil && !slices.Equal(reaped, []uuid.UUID{child.ID}) {
				return fmt.Errorf("reaped %v, want the child %s", reaped, child.ID)
			}
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			s := queryStore(t)
			c := newConversation(t, s, "child-held-"+tc.name)
			to := insertUser(t, s, "dev", "child-held-to-"+tc.name)
			parent, err := c.startRun(t, s.Queries, nil, "hello")
			if err != nil {
				t.Fatalf("starting the run: %v", err)
			}
			running(t, s, parent.ID)
			exec(t, s, `UPDATE sessions SET user_id = $1 WHERE id = $2`, c.user, c.session.ID)
			child := mustStartChild(t, s, parent, insertAgent(t, s, c.team, "reconciler"), "call_1")
			if child.UserID == nil || *child.UserID != c.user {
				t.Fatalf("the child names user %v, want its parent's %s", child.UserID, c.user)
			}

			bind, bq := openBind(t, s, c.user, to)
			if _, err := bind.Exec(t.Context(), `UPDATE runs SET user_id = $1 WHERE user_id = $2`, to, c.user); err != nil {
				t.Fatalf("the bind carrying the runs: %v", err)
			}
			done := make(chan error, 1)
			go func() { done <- tc.end(s, parent, child) }()
			waitBlockedBy(t, s, bind)

			if err := bq.CarryUser(t.Context(), db.CarryUserParams{FromUser: c.user, ToUser: to}); err != nil {
				t.Fatalf("the bind carrying the conversation: %v", err)
			}
			if err := bind.Commit(t.Context()); err != nil {
				t.Fatalf("the bind: %v", err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("the child's end: %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the child's end never came")
			}
			if st := scalar[string](t, s, `SELECT status FROM runs WHERE id = $1`, child.ID); st == "running" {
				t.Errorf("the child is still running")
			}
		})
	}
}

// A hold that finds the run moved while it waited lets go of the user it
// held for nothing before it holds the run's new one, so it never keeps one
// user while it waits for another out of their id order (holds' savepoint).
func TestAHoldLetsGoOfAUserItHeldForNothing(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	c := newConversation(t, s, "hold-let-go")
	to := insertUser(t, s, "dev", "hold-let-go-to")
	r, err := c.startRun(t, s.Queries, nil, "hello")
	if err != nil {
		t.Fatalf("starting the run: %v", err)
	}
	// The run as read before a bind moved it: still naming the old user.
	stale := r
	stale.UserID = &c.user
	exec(t, s, `UPDATE runs SET user_id = $1 WHERE id = $2`, to, r.ID)

	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	got, err := holds.RunUser(t.Context(), db.New(tx), stale)
	if err != nil {
		t.Fatalf("RunUser: %v", err)
	}
	if got.UserID == nil || *got.UserID != to {
		t.Fatalf("RunUser returned the run naming %v, want %s", got.UserID, to)
	}

	locked := func(user uuid.UUID) bool {
		probe, err := s.pool.Begin(t.Context())
		if err != nil {
			t.Fatalf("begin the probe: %v", err)
		}
		defer func() { _ = probe.Rollback(t.Context()) }()
		_, err = probe.Exec(t.Context(), `SELECT 1 FROM users WHERE id = $1 FOR UPDATE NOWAIT`, user)
		return err != nil
	}
	if locked(c.user) {
		t.Error("the user the run was moved away from is still held")
	}
	if !locked(to) {
		t.Error("the run's user is not held")
	}
}

// RunsUsers holds the person of every run it is given, once each, and
// leaves out a run that is gone.
func TestRunsUsersHoldsEachRunsPerson(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	c := newConversation(t, s, "runs-users")
	other := insertUser(t, s, "dev", "runs-users-other")
	a, err := c.startRun(t, s.Queries, nil, "one")
	if err != nil {
		t.Fatalf("starting a run: %v", err)
	}
	// One run writes a conversation at a time: the first is done.
	exec(t, s, `UPDATE runs SET status = 'succeeded', finished_at = now() WHERE id = $1`, a.ID)
	b, err := c.startRun(t, s.Queries, nil, "two")
	if err != nil {
		t.Fatalf("starting a run: %v", err)
	}
	exec(t, s, `UPDATE runs SET user_id = $1 WHERE id = $2`, other, b.ID)

	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if err := holds.RunsUsers(t.Context(), db.New(tx), b.ID, a.ID, uuid.New(), a.ID); err != nil {
		t.Fatalf("RunsUsers: %v", err)
	}
	for _, user := range []uuid.UUID{c.user, other} {
		probe, err := s.pool.Begin(t.Context())
		if err != nil {
			t.Fatalf("begin the probe: %v", err)
		}
		_, err = probe.Exec(t.Context(), `SELECT 1 FROM users WHERE id = $1 FOR UPDATE NOWAIT`, user)
		_ = probe.Rollback(t.Context())
		if err == nil {
			t.Errorf("user %s is not held", user)
		}
	}
}
