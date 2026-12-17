package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api/approvals"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/storetest"
)

type noResume struct{ got int }

func (r *noResume) Resume(context.Context, uuid.UUID, int32) error { r.got++; return nil }

type approvalWorld struct {
	s                       *store.Store
	raw                     *pgx.Conn
	team, session, sam, kim uuid.UUID
	req                     uuid.UUID
}

// newApprovalWorld is a request made for sam, waiting on a run in a group
// conversation, and kim, another person of the team.
func newApprovalWorld(t *testing.T) approvalWorld {
	t.Helper()
	dsn := schemaDSN(t)
	s, err := store.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if _, err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	raw, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close(context.WithoutCancel(t.Context())) })

	w := approvalWorld{s: s, raw: raw}
	var run uuid.UUID
	for _, q := range []struct {
		sql  string
		args []any
		into *uuid.UUID
	}{
		{`INSERT INTO teams (name) VALUES ('platform') RETURNING id`, nil, &w.team},
		{`INSERT INTO users (issuer, subject) VALUES ('dev', 'sam') RETURNING id`, nil, &w.sam},
		{`INSERT INTO users (issuer, subject) VALUES ('dev', 'kim') RETURNING id`, nil, &w.kim},
		{`INSERT INTO sessions (team_id, kind) VALUES ($1, 'group') RETURNING id`, []any{&w.team}, &w.session},
		{`WITH id AS (SELECT gen_random_uuid() AS v)
		  INSERT INTO runs (id, team_id, session_id, root_run_id, agent_name, input, status, waiting_since, user_id)
		  SELECT v, $1, $2, v, 'triage', 'x', 'waiting', now(), $3 FROM id RETURNING id`, []any{&w.team, &w.session, &w.sam}, &run},
	} {
		if err := raw.QueryRow(t.Context(), q.sql, q.args...).Scan(q.into); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}
	if err := raw.QueryRow(t.Context(), `
		INSERT INTO approvals (team_id, run_id, root_run_id, call_id, tool, class, summary, code, requested_for, expires_at)
		VALUES ($1, $2, $2, 'c1', 'mail__send', 'write', 'to: a', 'ABCD', $3, now() + interval '1 hour') RETURNING id`,
		w.team, run, w.sam).Scan(&w.req); err != nil {
		t.Fatal(err)
	}
	return w
}

// The handler knows the runtime only by the decider's words: each refusal
// arrives as the API's own error, and an answer that stands resumes the run.
func TestTheDeciderNamesTheRuntimesRefusals(t *testing.T) {
	w := newApprovalWorld(t)
	r := &noResume{}
	d := decider{store: w.s, resumer: r}
	answer := approvals.Answer{ApprovalID: w.req, TeamID: w.team, By: w.kim, Approve: true, Via: "dashboard"}
	if _, err := d.Decide(t.Context(), answer); !errors.Is(err, approvals.ErrNotAllowed) {
		t.Fatalf("someone who may not answer: %v, want ErrNotAllowed", err)
	}
	answer.By = uuid.New()
	if _, err := d.Decide(t.Context(), answer); !errors.Is(err, approvals.ErrAnswererGone) {
		t.Fatalf("someone no longer a user: %v, want ErrAnswererGone", err)
	}

	answer.By, answer.MaySelf = w.sam, true
	got, err := d.Decide(t.Context(), answer)
	if err != nil || got.Status != "approved" || r.got != 1 {
		t.Fatalf("sam's own yes: %s, %v, resumed %d; want approved and the run resumed", got.Status, err, r.got)
	}
	if got, err := d.Decide(t.Context(), answer); !errors.Is(err, approvals.ErrNotPending) || got.Status != "approved" {
		t.Errorf("a second answer: %v, %s; want ErrNotPending with the request as it stands", err, got.Status)
	}
}

// An answer names its person. A bind holding that person, then rewriting the
// conversation that asked, is waited for before the answer takes the
// conversation: taking it first would wait on the bind as the bind waits on
// it, and Postgres would abort one of them.
func TestAnAnswerDuringABindOfItsPersonWaitsRatherThanDeadlocks(t *testing.T) {
	w := newApprovalWorld(t)
	ctx := t.Context()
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
	if _, err := bind.Exec(ctx, `SELECT id FROM users WHERE id = $1 FOR UPDATE`, w.sam); err != nil {
		t.Fatalf("hold sam: %v", err)
	}

	d := decider{store: w.s, resumer: &noResume{}}
	done := make(chan error, 1)
	go func() {
		_, err := d.Decide(ctx, approvals.Answer{
			ApprovalID: w.req, TeamID: w.team, By: w.sam, Approve: true, Via: "dashboard", MaySelf: true,
		})
		done <- err
	}()
	storetest.WaitBlockedOn(t, w.raw, int(pid), "something waiting on the held locks")

	if _, err := bind.Exec(ctx, `UPDATE sessions SET user_id = user_id WHERE id = $1`, w.session); err != nil {
		t.Fatalf("the bind rewriting the conversation: %v", err)
	}
	if err := bind.Commit(ctx); err != nil {
		t.Fatalf("commit the bind: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the answer given during the bind: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the answer never landed")
	}
}
