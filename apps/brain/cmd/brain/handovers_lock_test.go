package main

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/storetest"
)

// A bind moving a chat's sender locks their user, then rewrites the rows
// that name them: their runs and their conversation, in an order its one
// statement does not promise. A hand-over decided, delivered or stopped
// meanwhile must wait for that user before it takes the conversation:
// taking the conversation first and then meeting the user (a chain written
// on the root run, a handed run naming the tagger's person, a stop naming
// its stopper) would wait on the bind as the bind waits on it, and Postgres
// would abort one. Each case was seen to deadlock without its hold.
func TestAHandoverWaitsForABindOfItsPersonRatherThanDeadlocks(t *testing.T) {
	type bound struct {
		// person is the user the bind moves, and carry what it rewrites
		// first, before the path starts ("" for nothing).
		person uuid.UUID
		carry  string
		carryA []any
	}
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, w *handWorld) bound
		act   func(t *testing.T, w *handWorld) error
		// state is what the hand-over the post made must be once the path
		// is through, "" when the path is no delivery.
		state string
	}{
		{"deciding", func(t *testing.T, w *handWorld) bound {
			return bound{w.user, `UPDATE runs SET user_id = $1::uuid WHERE id = $2::uuid`, []any{w.user, w.run}}
		}, func(t *testing.T, w *handWorld) error {
			_, err := w.handing.DecideHandovers(t.Context(), w.run, 2, "@ledger one", []string{"ledger"})
			return err
		}, ""},
		{"delivering", func(t *testing.T, w *handWorld) bound {
			w.post(t, w.run, 2, "@ledger one", "ledger")
			return bound{person: w.user}
		}, func(t *testing.T, w *handWorld) error {
			_, err := gateway.NewHandovers(handoverStore{w.store.Store}, &started{}, discardLogger()).Drain(t.Context())
			return err
		}, "started"},
		// The handed agent's run at work names another person in a group
		// chat: the bind of that person carries the run first, and a wake
		// writing the run must wait for the person, not hold the
		// conversation the bind wants next.
		{"waking a run of another person", func(t *testing.T, w *handWorld) bound {
			var other uuid.UUID
			if err := w.raw.QueryRow(t.Context(),
				`INSERT INTO users (issuer, subject) VALUES ('openarity:channel', $1) RETURNING id`, uuid.NewString()).Scan(&other); err != nil {
				t.Fatal(err)
			}
			ledger := uuid.New()
			w.exec(t, `
				INSERT INTO runs (id, team_id, session_id, root_run_id, agent_id, agent_name, input, hub, reply_to_channel,
				                  user_id, status, waiting_since, waiting_for, transcript, bot_id)
				VALUES ($1, $2, $3, $1, $4, 'ledger', 'reconcile', false, true, $5, 'waiting', now(), 'delegates',
				        agent_transcript($3, $4, false, false), $6)`,
				ledger, w.team, w.session, w.agent, other, w.bot)
			w.post(t, w.run, 2, "@ledger one", "ledger")
			return bound{other, `UPDATE runs SET user_id = $1::uuid WHERE id = $2::uuid`, []any{other, ledger}}
		}, func(t *testing.T, w *handWorld) error {
			_, err := gateway.NewHandovers(handoverStore{w.store.Store}, &started{}, discardLogger()).Drain(t.Context())
			return err
		}, "woken"},
		{"stopping", func(t *testing.T, w *handWorld) bound {
			w.post(t, w.run, 2, "@ledger one", "ledger")
			return bound{person: w.user}
		}, func(t *testing.T, w *handWorld) error {
			_, _, err := w.store.StopRunChain(t.Context(), w.run, &w.user, "Priya")
			return err
		}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newHandWorld(t, "group", true)
			b := c.setup(t, w)
			var to uuid.UUID
			if err := w.raw.QueryRow(t.Context(),
				`INSERT INTO users (issuer, subject) VALUES ('openarity:channel', $1) RETURNING id`, uuid.NewString()).Scan(&to); err != nil {
				t.Fatal(err)
			}

			conn, err := pgx.Connect(t.Context(), w.raw.Config().ConnString())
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
			// The bind's users first, as lockUsers takes them.
			if _, err := bind.Exec(t.Context(), `SELECT id FROM users WHERE id = ANY($1) ORDER BY id FOR UPDATE`, []uuid.UUID{b.person, to}); err != nil {
				t.Fatal(err)
			}
			if b.carry != "" {
				if _, err := bind.Exec(t.Context(), b.carry, b.carryA...); err != nil {
					t.Fatalf("the bind carrying the run: %v", err)
				}
			}

			done := make(chan error, 1)
			go func() { done <- c.act(t, w) }()
			storetest.WaitBlockedOn(t, w.raw, int(pid), heldLocksWaited)

			// Then the conversation, as CarryUser rewrites it.
			if _, err := bind.Exec(t.Context(), `UPDATE sessions SET last_message_at = now() WHERE id = $1`, w.session); err != nil {
				t.Fatalf("the bind rewriting the conversation: %v", err)
			}
			if err := bind.Commit(t.Context()); err != nil {
				t.Fatalf("commit the bind: %v", err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("%s during the bind: %v", c.name, err)
				}
			case <-time.After(15 * time.Second):
				t.Fatalf("%s never ended", c.name)
			}
			// A drain swallows a delivery aborted for a deadlock as a try
			// that failed: the hand-over must be through at the first.
			if c.state != "" {
				var state string
				var attempts int
				if err := w.raw.QueryRow(t.Context(), `SELECT state, attempts FROM handovers WHERE from_run_id = $1 AND event_seq = 2`,
					w.run).Scan(&state, &attempts); err != nil {
					t.Fatal(err)
				}
				if state != c.state || attempts != 0 {
					t.Errorf("the hand-over is %s after %d failed tries, want %s at the first", state, attempts, c.state)
				}
			}
		})
	}
}
