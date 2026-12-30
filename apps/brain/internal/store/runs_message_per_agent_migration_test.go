package store

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	messageAsks         = 20261231094000
	runsMessagePerAgent = 20261231094100
)

// indexState is whether an index exists, is valid, and is ready (checked on
// every write).
func indexState(t *testing.T, s *Store, name string) (exists, valid, ready bool) {
	t.Helper()
	if err := s.pool.QueryRow(t.Context(), `
		SELECT count(*) > 0, coalesce(bool_and(indisvalid), false), coalesce(bool_and(indisready), false)
		FROM pg_index WHERE indexrelid = to_regclass($1)`, name).Scan(&exists, &valid, &ready); err != nil {
		t.Fatal(err)
	}
	return exists, valid, ready
}

// aMessage is a message in the fixture's session, on a channel of its team,
// from a user.
func aMessage(t *testing.T, s *Store, f runFixture) uuid.UUID {
	t.Helper()
	channel := mustCreateChannel(t, s, f.team, "slack", "support")
	return scalar[uuid.UUID](t, s, `INSERT INTO messages (channel_id, session_id, user_id, external_id, text)
		VALUES ($1, $2, $3, 'm-1', 'hi') RETURNING id`, channel.ID, f.session, mustUser(t, s))
}

// messageRun is a run of the fixture's agent in transcript, started by
// message.
func messageRun(t *testing.T, s *Store, f runFixture, transcript string, message uuid.UUID) uuid.UUID {
	t.Helper()
	id := rawRun(t, s, f, transcript)
	exec(t, s, `UPDATE runs SET message_id = $1 WHERE id = $2`, message, id)
	return id
}

// An INVALID runs_message_transcript_key a failed build left is replaced
// rather than taken as done, and the key it builds is one run per message
// per agent.
func TestTheRunsMessageKeyReplacesAnInvalidOne(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), messageAsks); err != nil {
		t.Fatalf("UpTo(%d): %v", messageAsks, err)
	}
	f := newRunFixture(t, s, "platform")
	first, second := rawRun(t, s, f, "t-1"), rawRun(t, s, f, "t-2")
	// A unique build over the fixture's two runs of one session fails,
	// and leaves the name behind INVALID.
	if _, err := s.pool.Exec(t.Context(), `CREATE UNIQUE INDEX CONCURRENTLY runs_message_transcript_key ON runs (session_id)`); err == nil {
		t.Fatal("a unique build over duplicates succeeded")
	}
	if exists, valid, _ := indexState(t, s, "runs_message_transcript_key"); !exists || valid {
		t.Fatalf("exists=%v valid=%v after a failed build; want an INVALID one left", exists, valid)
	}

	if _, err := p.UpTo(t.Context(), runsMessagePerAgent); err != nil {
		t.Fatalf("UpTo(%d): %v", runsMessagePerAgent, err)
	}
	if exists, valid, ready := indexState(t, s, "runs_message_transcript_key"); !exists || !valid || !ready {
		t.Fatalf("exists=%v valid=%v ready=%v; want a valid key", exists, valid, ready)
	}
	if exists, _, _ := indexState(t, s, "runs_message_key"); exists {
		t.Error("runs_message_key is still there")
	}
	later := channelsOfToday(t, s)
	message := aMessage(t, s, f)
	later()
	exec(t, s, `UPDATE runs SET message_id = $1 WHERE id IN ($2, $3)`, message, first, second)
	settle(t, s, first)
	again := rawRun(t, s, f, "t-1")
	_, err = s.pool.Exec(t.Context(), `UPDATE runs SET message_id = $1 WHERE id = $2`, message, again)
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "23505" || pg.ConstraintName != "runs_message_transcript_key" {
		t.Errorf("a second run of one agent for one message = %v, want refused by runs_message_transcript_key", err)
	}
}

// Down while a message has started two agents' runs fails, and leaves
// runs_message_key INVALID; with the duplicates there before the build, not
// ready either, so runs are written as before;
// once the later run lets go of the message it goes down, replacing it.
func TestTheRunsMessageKeyGoesDownOnceOneRunPerMessage(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), runsMessagePerAgent); err != nil {
		t.Fatalf("UpTo(%d): %v", runsMessagePerAgent, err)
	}
	f := newRunFixture(t, s, "platform")
	later := channelsOfToday(t, s)
	message := aMessage(t, s, f)
	later()
	messageRun(t, s, f, "t-1", message)
	messageRun(t, s, f, "t-2", message)

	if _, err := p.DownTo(t.Context(), messageAsks); err == nil {
		t.Fatal("Down with two runs for one message succeeded")
	}
	if exists, valid, ready := indexState(t, s, "runs_message_key"); !exists || valid || ready {
		t.Fatalf("runs_message_key exists=%v valid=%v ready=%v; want an INVALID one, not ready", exists, valid, ready)
	}
	messageRun(t, s, f, "t-3", message) // not refused by the INVALID index

	exec(t, s, `UPDATE runs SET message_id = NULL WHERE message_id = $1 AND id <> (
		SELECT id FROM runs WHERE message_id = $1 ORDER BY created_at, id LIMIT 1)`, message)
	if _, err := p.DownTo(t.Context(), messageAsks); err != nil {
		t.Fatalf("Down once one run per message: %v", err)
	}
	if exists, valid, ready := indexState(t, s, "runs_message_key"); !exists || !valid || !ready {
		t.Errorf("runs_message_key exists=%v valid=%v ready=%v; want a valid key", exists, valid, ready)
	}
	if exists, _, _ := indexState(t, s, "runs_message_transcript_key"); exists {
		t.Error("runs_message_transcript_key is still there")
	}
}
