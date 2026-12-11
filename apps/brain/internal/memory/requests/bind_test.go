package requests

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// A channel user's own request, finished while a sender's bind holds them:
// the finish waits for the person before it takes their membership, as the
// bind takes the person before the rows that name them, so neither is
// broken off as a deadlock. The bind either carries the request to the user
// the sender went to, and the finish follows it there, or deletes the
// person with it, and the finish finds nothing to finish.
func TestAFinishDuringABindOfItsPersonWaitsRatherThanDeadlocks(t *testing.T) {
	for _, carried := range []bool{true, false} {
		name := "deleted"
		if carried {
			name = "carried"
		}
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			var from uuid.UUID
			w.scan(t, &from, `INSERT INTO users (issuer, subject, name) VALUES ('openarity:channel', 'wa:1', 'Ravi') RETURNING id`)
			w.exec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member')`, w.team, from)
			var id uuid.UUID
			w.scan(t, &id, `INSERT INTO memory_requests (team_id, run_id, session_id, agent_id, user_id, scope, text)
				VALUES ($1, $2, $3, $4, $5, 'user', 'I work in IST.') RETURNING id`, w.team, w.run, w.session, w.agent, from)
			w.answers(t, keep(relationNew, "Works in IST.", ""))
			o, err := w.sorter.Sort(t.Context(), id)
			if err != nil {
				t.Fatalf("sort: %v", err)
			}

			conn, err := pgx.Connect(t.Context(), w.dsn)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = conn.Close(context.WithoutCancel(t.Context())) })
			bind, err := conn.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = bind.Rollback(context.WithoutCancel(t.Context())) })
			var pid int32
			if err := bind.QueryRow(t.Context(), `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
				t.Fatal(err)
			}
			bq := db.New(bind)
			if _, err := bq.LockUsers(t.Context(), []uuid.UUID{from, w.user}); err != nil {
				t.Fatal(err)
			}

			done := make(chan error, 1)
			go func() { done <- w.sorter.Finish(context.WithoutCancel(t.Context()), id, o) }()
			eventually(t, "the finish waits on the bind", func() bool {
				return w.count(t, `SELECT count(*) FROM pg_stat_activity WHERE $1::int = ANY(pg_blocking_pids(pid))`, pid) > 0
			})

			// The bind, as BindSender settles a lost channel user: their rows
			// carried, or not, then their membership and the user deleted.
			if carried {
				if err := bq.CarryUser(t.Context(), db.CarryUserParams{FromUser: from, ToUser: w.user}); err != nil {
					t.Fatalf("carrying: %v", err)
				}
			}
			if _, err := bind.Exec(t.Context(), `DELETE FROM team_members WHERE user_id = $1`, from); err != nil {
				t.Fatalf("the bind deleting the membership: %v", err)
			}
			if _, err := bind.Exec(t.Context(), `DELETE FROM users WHERE id = $1`, from); err != nil {
				t.Fatalf("the bind deleting the user: %v", err)
			}
			if err := bind.Commit(t.Context()); err != nil {
				t.Fatal(err)
			}

			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("finish: %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the finish never ended")
			}
			if !carried {
				if n := w.count(t, `SELECT count(*) FROM memory_requests WHERE id = $1`, id); n != 0 {
					t.Errorf("%d requests left for a deleted person", n)
				}
				return
			}
			if f := w.finished(t, id); f.Status == "queued" || f.Memory == nil {
				t.Fatalf("the carried request finished as %+v (reason %v), want a memory kept", f, deref(f.Reason))
			}
			if n := w.count(t, `SELECT count(*) FROM memories WHERE user_id = $1`, w.user); n != 1 {
				t.Errorf("%d memories for the user the request was carried to, want 1", n)
			}
		})
	}
}

// A bind that lands between a finish reading its request and holding the
// request's person moves the request to another: the person read is gone,
// and the claim finds the request naming someone else. The finish rolls
// back and holds the new person, so their row is taken before the request,
// as a bind takes it, and the memory is kept for them.
func TestAFinishHoldsAgainARequestMovedBeforeItsClaim(t *testing.T) {
	w := newWorld(t)
	var from uuid.UUID
	w.scan(t, &from, `INSERT INTO users (issuer, subject, name) VALUES ('openarity:channel', 'wa:2', 'Ravi') RETURNING id`)
	w.exec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member')`, w.team, from)
	var id uuid.UUID
	w.scan(t, &id, `INSERT INTO memory_requests (team_id, run_id, session_id, agent_id, user_id, scope, text)
		VALUES ($1, $2, $3, $4, $5, 'user', 'I work in IST.') RETURNING id`, w.team, w.run, w.session, w.agent, from)
	w.answers(t, keep(relationNew, "Works in IST.", ""))
	o, err := w.sorter.Sort(t.Context(), id)
	if err != nil {
		t.Fatalf("sort: %v", err)
	}

	reads := 0
	afterAskerRead = func() {
		reads++
		if reads > 1 {
			return
		}
		// The bind, on a connection of its own, committed before the
		// finish holds anyone.
		conn, err := pgx.Connect(t.Context(), w.dsn)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = conn.Close(context.WithoutCancel(t.Context())) }()
		bind, err := conn.Begin(t.Context())
		if err != nil {
			t.Error(err)
			return
		}
		bq := db.New(bind)
		if _, err := bq.LockUsers(t.Context(), []uuid.UUID{from, w.user}); err != nil {
			t.Error(err)
		}
		if err := bq.CarryUser(t.Context(), db.CarryUserParams{FromUser: from, ToUser: w.user}); err != nil {
			t.Error(err)
		}
		if _, err := bind.Exec(t.Context(), `DELETE FROM team_members WHERE user_id = $1`, from); err != nil {
			t.Error(err)
		}
		if _, err := bind.Exec(t.Context(), `DELETE FROM users WHERE id = $1`, from); err != nil {
			t.Error(err)
		}
		if err := bind.Commit(t.Context()); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { afterAskerRead = nil })

	if err := w.sorter.Finish(t.Context(), id, o); err != nil {
		t.Fatalf("finish: %v", err)
	}
	if reads != 2 {
		t.Errorf("the request was read %d times; want twice, held again for whom it was moved to", reads)
	}
	if n := w.count(t, `SELECT count(*) FROM memories WHERE user_id = $1`, w.user); n != 1 {
		t.Errorf("%d memories for the person the request was moved to, want 1", n)
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
