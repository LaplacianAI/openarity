package main

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// A bind moving a sender holds their user, then rewrites the rows that name
// them, their direct conversation among them. A message from that sender
// arriving meanwhile must wait for the user before it takes the
// conversation's row: taking the row first and then the user would wait for
// the bind as the bind waits for it, and Postgres would abort one of them.
func TestADeliveryDuringABindOfItsSenderWaitsRatherThanDeadlocks(t *testing.T) {
	w := newRunWorld(t)
	ctx := t.Context()
	ch, err := w.store.CreateChannel(ctx, db.CreateChannelParams{TeamID: w.team, Provider: "custom", Name: "inbox", DefaultAgentID: &w.agent})
	if err != nil {
		t.Fatalf("CreateChannel: %v", err)
	}
	gch := gateway.Channel{ID: ch.ID, TeamID: w.team, AgentID: &w.agent}
	in := gateway.NewInbox(inbox{w.store.Store}, nil, discardLogger())
	say := func(id string) []gateway.Delivery {
		return []gateway.Delivery{{UserID: w.user, Inbound: gateway.Inbound{
			ExternalID: id, Author: gateway.Author{Ref: "u-1"},
			Session: gateway.Session{Ref: "c-1", Kind: gateway.SessionDirect}, Text: "hi",
		}}}
	}
	if err := in.Deliver(ctx, gch, say("m-1")); err != nil {
		t.Fatalf("the first message: %v", err)
	}
	var session uuid.UUID
	if err := w.raw.QueryRow(ctx, `SELECT session_id FROM messages WHERE channel_id = $1 AND external_id = 'm-1'`, ch.ID).Scan(&session); err != nil {
		t.Fatalf("read the conversation: %v", err)
	}

	// The bind, on a connection of its own: the user first, as LockUsers.
	conn, err := pgx.Connect(ctx, w.raw.Config().ConnString())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(context.WithoutCancel(ctx)) })
	bind, err := conn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	t.Cleanup(func() { _ = bind.Rollback(context.WithoutCancel(ctx)) })
	var pid int32
	if err := bind.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatalf("pid: %v", err)
	}
	if _, err := bind.Exec(ctx, `SELECT id FROM users WHERE id = $1 FOR UPDATE`, w.user); err != nil {
		t.Fatalf("hold the user: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- in.Deliver(ctx, gch, say("m-2")) }()
	waitBlockedBy(t, w.raw, pid)

	// Then the conversation, as CarryUser rewrites it.
	if _, err := bind.Exec(ctx, `UPDATE sessions SET user_id = $1 WHERE id = $2`, w.user, session); err != nil {
		t.Fatalf("the bind rewriting the conversation: %v", err)
	}
	if err := bind.Commit(ctx); err != nil {
		t.Fatalf("commit the bind: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the message sent during the bind: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the message never landed")
	}
}

// waitBlockedBy waits until a backend waits on a lock pid holds. raw is a
// connection outside pid's transaction: pg_stat_activity is read once per
// transaction.
func waitBlockedBy(t *testing.T, raw *pgx.Conn, pid int32) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		var n int
		if err := raw.QueryRow(t.Context(),
			`SELECT count(*) FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid))`, pid).Scan(&n); err != nil {
			t.Fatalf("read who waits: %v", err)
		}
		if n > 0 {
			return
		}
	}
	t.Fatal("nothing waited on the held locks")
}
