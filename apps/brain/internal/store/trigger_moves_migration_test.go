package store

import (
	"testing"

	"github.com/google/uuid"
)

// 20261231094500_run_fired.sql, then the move of earlier trigger runs.
const (
	runFired           = 20261231094500
	earlierTriggerRuns = 20261231094600
)

// moveWorld is a team with a Slack DM, a schedule answering in it whose own
// conversation holds an earlier run with events, a post, a reply and a kept
// file, and the DM's own message and run before it.
type moveWorld struct {
	s                      *Store
	dm, own, ownRun, dmRun uuid.UUID
	dmMessage, file        uuid.UUID
}

func newMoveWorld(t *testing.T) moveWorld {
	t.Helper()
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), runFired); err != nil {
		t.Fatalf("UpTo(%d): %v", runFired, err)
	}
	w := moveWorld{s: s}
	team := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('moved') RETURNING id`)
	user := scalar[uuid.UUID](t, s, `INSERT INTO users (issuer, subject) VALUES ('https://id.test', 'maker') RETURNING id`)
	slack := scalar[uuid.UUID](t, s, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'Acme') RETURNING id`, team)
	w.dm = scalar[uuid.UUID](t, s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind, user_id)
		VALUES ($1, $2, 'D0DM', 'direct', $3) RETURNING id`, team, slack, user)
	w.dmMessage = scalar[uuid.UUID](t, s, `INSERT INTO messages (channel_id, user_id, external_id, text, session_id, received_at)
		VALUES ($1, $2, 'm1', 'hello', $3, now() - interval '1 hour') RETURNING id`, slack, user, w.dm)
	w.dmRun = w.run(t, team, w.dm, user, "hello")
	schedule := scalar[uuid.UUID](t, s, `INSERT INTO schedules (id, team_id, name, objective, kind, rule, anchor, timezone, status, next_fire_at, hub, created_by, target)
		VALUES (gen_random_uuid(), $1, 'plan', 'Plan.', 'every', '1h', now(), 'UTC', 'active', now() + interval '1 hour', true, $2, 'chat') RETURNING id`, team, user)
	w.own = scalar[uuid.UUID](t, s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind, user_id, schedule_id)
		VALUES ($1, $2, 'D0DM', 'direct', $3, $4) RETURNING id`, team, slack, user, schedule)
	w.ownRun = w.run(t, team, w.own, user, "Plan.")
	w.exec(t, `INSERT INTO posts (session_id, session_seq, run_id, event_seq, agent_name, kind, text)
		SELECT session_id, session_seq, run_id, seq, 'orchestrator', 'answer', 'Here is the plan.'
		FROM run_events WHERE run_id = $1 AND kind = 'finished'`, w.ownRun)
	w.file = scalar[uuid.UUID](t, s, `INSERT INTO attachments (object_key, media_type, size_bytes, filename, session_id, team_id, run_id, tool, call_id)
		VALUES ('k', 'text/plain', 1, 'plan.txt', $1, $2, $3, 'Write', 'c1') RETURNING id`, w.own, team, w.ownRun)
	w.exec(t, `INSERT INTO replies (team_id, run_id, session_id, channel_id, kind, text, attachment_id, call_id)
		VALUES ($1, $2, $3, $4, 'file', 'plan.txt', $5, 'c1')`, team, w.ownRun, w.own, slack, w.file)
	w.exec(t, `INSERT INTO replies (team_id, run_id, session_id, channel_id, kind, text, status, sent_at)
		VALUES ($1, $2, $3, $4, 'answer', 'Here is the plan.', 'sent', now())`, team, w.ownRun, w.own, slack)
	return w
}

// run is a finished top-level run in session, with a started and a finished
// event numbered by the stream.
func (w moveWorld) run(t *testing.T, team, session, user uuid.UUID, input string) uuid.UUID {
	t.Helper()
	id := scalar[uuid.UUID](t, w.s, `INSERT INTO runs (id, team_id, session_id, root_run_id, agent_name, user_id, input,
		token_budget, hub, status, finished_at, output, transcript)
		SELECT x.id, $1, $2::uuid, x.id, 'orchestrator', $3, $4, 1000, true, 'succeeded', now(), 'Done.', 'session:' || $2::uuid::text
		FROM (SELECT gen_random_uuid() AS id) x RETURNING id`, team, session, user, input)
	w.exec(t, `INSERT INTO run_events (run_id, seq, kind) VALUES ($1, 1, 'started'), ($1, 2, 'finished')`, id)
	return id
}

func (w moveWorld) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := w.s.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("exec %.60s…: %v", sql, err)
	}
}

// in is how many of table's rows are in session.
func (w moveWorld) in(t *testing.T, table string, session uuid.UUID) int {
	t.Helper()
	return scalar[int](t, w.s, `SELECT count(*)::int FROM `+table+` WHERE session_id = $1`, session)
}

// The schedule's earlier run moves into the DM with everything of it,
// numbered after the DM's newest row; its transcript stays; Down puts it
// back as it was, and Up again moves it again.
func TestEarlierTriggerRunsMoveIntoTheChatAndBack(t *testing.T) {
	w := newMoveWorld(t)
	p, err := w.s.provider()
	if err != nil {
		t.Fatal(err)
	}
	dmTop := scalar[int64](t, w.s, `SELECT event_seq FROM sessions WHERE id = $1`, w.dm)
	ownSeqs := scalar[[]int64](t, w.s, `SELECT array_agg(session_seq ORDER BY session_seq) FROM run_events WHERE session_id = $1`, w.own)
	dmBefore := scalar[[]int64](t, w.s, `SELECT array_agg(session_seq ORDER BY session_seq) FROM run_events WHERE session_id = $1`, w.dm)

	if _, err := p.UpTo(t.Context(), earlierTriggerRuns); err != nil {
		t.Fatalf("UpTo(%d): %v", earlierTriggerRuns, err)
	}
	for _, table := range []string{"runs", "run_events", "posts", "replies", "attachments"} {
		if n := w.in(t, table, w.own); n != 0 {
			t.Errorf("%d %s left in the own conversation, want none", n, table)
		}
	}
	if n := w.in(t, "runs", w.dm); n != 2 {
		t.Errorf("%d runs in the DM, want both", n)
	}
	moved := scalar[[]int64](t, w.s, `SELECT array_agg(session_seq ORDER BY session_seq) FROM run_events WHERE run_id = $1`, w.ownRun)
	if len(moved) != 2 || moved[0] != dmTop+1 || moved[1] != dmTop+2 {
		t.Errorf("moved events numbered %v, want %d and %d, after the DM's newest", moved, dmTop+1, dmTop+2)
	}
	if got := scalar[[]int64](t, w.s, `SELECT array_agg(session_seq ORDER BY session_seq) FROM run_events WHERE run_id = $1`, w.dmRun); !equal(got, dmBefore) {
		t.Errorf("the DM's own events renumbered %v → %v, want them kept", dmBefore, got)
	}
	if got := scalar[int64](t, w.s, `SELECT event_seq FROM sessions WHERE id = $1`, w.dm); got != dmTop+2 {
		t.Errorf("the DM's counter %d, want %d", got, dmTop+2)
	}
	if got := scalar[int64](t, w.s, `SELECT p.session_seq FROM posts p WHERE p.run_id = $1`, w.ownRun); got != dmTop+2 {
		t.Errorf("the post numbered %d, want its event's %d", got, dmTop+2)
	}
	if got := scalar[string](t, w.s, `SELECT transcript FROM runs WHERE id = $1`, w.ownRun); got != "session:"+w.own.String() {
		t.Errorf("transcript %q, want it kept", got)
	}
	if got := scalar[int](t, w.s, `SELECT count(*)::int FROM conversation WHERE session_id = $1 AND text = 'Here is the plan.'`, w.dm); got != 1 {
		t.Errorf("the DM's conversation reads the moved post %d times, want once", got)
	}
	// The stream keeps numbering after the moved rows.
	w.exec(t, `INSERT INTO messages (channel_id, user_id, external_id, text, session_id)
		SELECT channel_id, user_id, 'm2', 'thanks', session_id FROM messages WHERE id = $1`, w.dmMessage)
	if got := scalar[int64](t, w.s, `SELECT session_seq FROM messages WHERE external_id = 'm2'`); got != dmTop+3 {
		t.Errorf("the next message numbered %d, want %d", got, dmTop+3)
	}

	if _, err := p.DownTo(t.Context(), runFired); err != nil {
		t.Fatalf("DownTo(%d): %v", runFired, err)
	}
	if n := w.in(t, "runs", w.own); n != 1 || w.in(t, "run_events", w.own) != 2 || w.in(t, "posts", w.own) != 1 ||
		w.in(t, "replies", w.own) != 2 || w.in(t, "attachments", w.own) != 1 {
		t.Errorf("Down left the own conversation with %d runs and the rest, want all of it back", n)
	}
	if n := w.in(t, "runs", w.dm); n != 1 || w.in(t, "messages", w.dm) != 2 {
		t.Errorf("Down left the DM with %d runs, want its own run and both its messages", n)
	}
	back := scalar[[]int64](t, w.s, `SELECT array_agg(session_seq ORDER BY session_seq) FROM run_events WHERE run_id = $1`, w.ownRun)
	if len(back) != 2 || back[0] <= ownSeqs[len(ownSeqs)-1] {
		t.Errorf("events back numbered %v, want after the own conversation's %v", back, ownSeqs)
	}
	if got := scalar[int](t, w.s, `SELECT count(*)::int FROM pg_tables WHERE tablename = 'trigger_moves'`); got != 0 {
		t.Errorf("trigger_moves still there after Down")
	}

	if _, err := p.UpTo(t.Context(), earlierTriggerRuns); err != nil {
		t.Fatalf("UpTo again: %v", err)
	}
	if n := w.in(t, "runs", w.own); n != 0 {
		t.Errorf("Up again left %d runs in the own conversation", n)
	}
}

// A conversation whose run is still at work, and one whose chat is closed or
// whose schedule posts in its own conversation, keep their runs.
func TestEarlierTriggerRunsStayWhereTheyCannotMove(t *testing.T) {
	w := newMoveWorld(t)
	p, err := w.s.provider()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		setup string
	}{
		{"a run at work", `UPDATE runs SET status = 'queued', finished_at = NULL WHERE id = $1`},
		{"its chat closed", `UPDATE sessions SET status = 'closed' WHERE id = (SELECT id FROM sessions WHERE provider_ref = 'D0DM' AND schedule_id IS NULL AND $1::uuid IS NOT NULL)`},
		{"its own target", `UPDATE schedules SET target = 'own' WHERE $1::uuid IS NOT NULL`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w.exec(t, tc.setup, w.ownRun)
			if _, err := p.UpTo(t.Context(), earlierTriggerRuns); err != nil {
				t.Fatalf("UpTo: %v", err)
			}
			if n := w.in(t, "runs", w.own); n != 1 || w.in(t, "run_events", w.own) != 2 {
				t.Errorf("%d runs left in the own conversation, want it kept", n)
			}
			if _, err := p.DownTo(t.Context(), runFired); err != nil {
				t.Fatalf("DownTo: %v", err)
			}
			w.exec(t, `UPDATE runs SET status = 'succeeded', finished_at = now() WHERE id = $1`, w.ownRun)
			w.exec(t, `UPDATE sessions SET status = 'open' WHERE $1::uuid IS NOT NULL`, w.ownRun)
			w.exec(t, `UPDATE schedules SET target = 'chat' WHERE $1::uuid IS NOT NULL`, w.ownRun)
		})
	}
}

func equal(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
