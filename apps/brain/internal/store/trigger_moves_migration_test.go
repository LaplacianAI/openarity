package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/pressly/goose/v3"
)

// 20261231094500_run_fired.sql, then the move of earlier trigger runs.
const (
	runFired           = 20261231094500
	earlierTriggerRuns = 20261231094600
)

// The migration takes own conversations in id order: a world's first is taken
// before a second.
var (
	firstOwn  = uuid.MustParse("00000000-0000-4000-8000-000000000001")
	secondOwn = uuid.MustParse("ffffffff-ffff-4fff-8fff-ffffffffffff")
)

// moveWorld is a team with a Slack DM where its maker wrote and a run of
// theirs answered, and a schedule answering in the DM whose own conversation
// holds an earlier run with two events, a post, a sent answer and a kept
// file sent as a file reply.
type moveWorld struct {
	s                                 *Store
	p                                 *goose.Provider
	team, user, slack, schedule       uuid.UUID
	dm, own, ownRun, dmRun, dmMessage uuid.UUID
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
	w := moveWorld{s: s, p: p}
	w.team = scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('moved') RETURNING id`)
	w.user = scalar[uuid.UUID](t, s, `INSERT INTO users (issuer, subject) VALUES ('https://id.test', 'maker') RETURNING id`)
	w.slack = scalar[uuid.UUID](t, s, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'Acme') RETURNING id`, w.team)
	w.dm = scalar[uuid.UUID](t, s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind, user_id)
		VALUES ($1, $2, 'D0DM', 'direct', $3) RETURNING id`, w.team, w.slack, w.user)
	w.dmMessage = w.message(t, w.dm, "m1", "hello")
	w.dmRun = w.run(t, w.dm, "hello", "succeeded")
	w.schedule, w.own = w.scheduleInDM(t, "plan", firstOwn)
	w.ownRun = w.run(t, w.own, "Plan.", "succeeded")
	file := scalar[uuid.UUID](t, s, `INSERT INTO attachments (object_key, media_type, size_bytes, filename, session_id, team_id, run_id, tool, call_id)
		VALUES ('k', 'text/plain', 1, 'plan.txt', $1, $2, $3, 'Write', 'c1') RETURNING id`, w.own, w.team, w.ownRun)
	w.exec(t, `INSERT INTO replies (team_id, run_id, session_id, channel_id, kind, text, attachment_id, call_id)
		VALUES ($1, $2, $3, $4, 'file', 'plan.txt', $5, 'c1')`, w.team, w.ownRun, w.own, w.slack, file)
	w.exec(t, `INSERT INTO replies (team_id, run_id, session_id, channel_id, kind, text, status, sent_at)
		VALUES ($1, $2, $3, $4, 'answer', 'Done.', 'sent', now())`, w.team, w.ownRun, w.own, w.slack)
	return w
}

// scheduleInDM is a schedule answering in the DM and its own conversation,
// whose id is own.
func (w moveWorld) scheduleInDM(t *testing.T, name string, own uuid.UUID) (schedule, session uuid.UUID) {
	t.Helper()
	schedule = scalar[uuid.UUID](t, w.s, `INSERT INTO schedules (id, team_id, name, objective, kind, rule, anchor, timezone,
		status, next_fire_at, hub, created_by, target)
		VALUES (gen_random_uuid(), $1, $2, 'Plan.', 'every', '1h', now(), 'UTC', 'active', now() + interval '1 hour',
		        true, $3, 'chat') RETURNING id`, w.team, name, w.user)
	return schedule, w.ownOf(t, "schedule_id", schedule, own)
}

// ownOf is the own conversation, with id own, of a schedule or watcher
// (column) in the DM.
func (w moveWorld) ownOf(t *testing.T, column string, trigger, own uuid.UUID) uuid.UUID {
	t.Helper()
	return scalar[uuid.UUID](t, w.s, `INSERT INTO sessions (id, team_id, channel_id, provider_ref, kind, user_id, `+column+`)
		VALUES ($1, $2, $3, 'D0DM', 'direct', $4, $5) RETURNING id`, own, w.team, w.slack, w.user, trigger)
}

func (w moveWorld) message(t *testing.T, session uuid.UUID, ext, text string) uuid.UUID {
	t.Helper()
	return scalar[uuid.UUID](t, w.s, `INSERT INTO messages (channel_id, user_id, external_id, text, session_id)
		VALUES ($1, $2, $3, $4, $5) RETURNING id`, w.slack, w.user, ext, text, session)
}

// run is a top-level run in session with a started and a finished event,
// numbered by the stream, and the post of its answer.
func (w moveWorld) run(t *testing.T, session uuid.UUID, input, status string) uuid.UUID {
	t.Helper()
	id := scalar[uuid.UUID](t, w.s, `INSERT INTO runs (id, team_id, session_id, root_run_id, agent_name, user_id, input,
		token_budget, hub, status, finished_at, output, transcript)
		SELECT x.id, $1, $2::uuid, x.id, 'orchestrator', $3, $4, 1000, true, $5::text,
		       CASE WHEN $5::text IN ('succeeded', 'failed', 'cancelled') THEN now() END, 'Done.', 'session:' || $2::uuid::text
		FROM (SELECT gen_random_uuid() AS id) x RETURNING id`, w.team, session, w.user, input, status)
	w.exec(t, `INSERT INTO run_events (run_id, seq, kind) VALUES ($1, 1, 'started'), ($1, 2, 'finished')`, id)
	w.exec(t, `INSERT INTO posts (session_id, session_seq, run_id, event_seq, agent_name, kind, text)
		SELECT session_id, session_seq, run_id, seq, 'orchestrator', 'answer', 'Done.'
		FROM run_events WHERE run_id = $1 AND kind = 'finished'`, id)
	return id
}

func (w moveWorld) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := w.s.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("exec %.60s…: %v", sql, err)
	}
}

func (w moveWorld) up(t *testing.T) {
	t.Helper()
	if _, err := w.p.UpTo(t.Context(), earlierTriggerRuns); err != nil {
		t.Fatalf("UpTo(%d): %v", earlierTriggerRuns, err)
	}
}

func (w moveWorld) down(t *testing.T) {
	t.Helper()
	if _, err := w.p.DownTo(t.Context(), runFired); err != nil {
		t.Fatalf("DownTo(%d): %v", runFired, err)
	}
}

// countIn is how many of table's rows are in session.
func (w moveWorld) countIn(t *testing.T, table string, session uuid.UUID) int {
	t.Helper()
	return scalar[int](t, w.s, `SELECT count(*)::int FROM `+table+` WHERE session_id = $1`, session)
}

func (w moveWorld) seqs(t *testing.T, run uuid.UUID) []int64 {
	t.Helper()
	return scalar[[]int64](t, w.s, `SELECT coalesce(array_agg(session_seq ORDER BY seq), '{}') FROM run_events WHERE run_id = $1`, run)
}

func (w moveWorld) top(t *testing.T, session uuid.UUID) int64 {
	t.Helper()
	return scalar[int64](t, w.s, `SELECT event_seq FROM sessions WHERE id = $1`, session)
}

// holdsWhole checks that own holds this many runs made by run, each with its
// two events and its post.
func (w moveWorld) holdsWhole(t *testing.T, own uuid.UUID, runs int) {
	t.Helper()
	if n := w.countIn(t, "runs", own); n != runs || w.countIn(t, "run_events", own) != 2*runs || w.countIn(t, "posts", own) != runs {
		t.Errorf("own conversation holds %d runs, %d events, %d posts; want %d runs kept whole",
			n, w.countIn(t, "run_events", own), w.countIn(t, "posts", own), runs)
	}
}

// The earlier run moves into the DM with all of it, numbered after the
// DM's newest row; the DM's own rows and the transcript are untouched; the
// stream numbers on after it. Each case starts from a fresh world.
func TestEarlierTriggerRunsMoveIntoTheChat(t *testing.T) {
	t.Parallel()
	type moved struct {
		w           moveWorld
		top, ownTop int64
		dmSeqs      []int64
	}
	setup := func(t *testing.T) moved {
		w := newMoveWorld(t)
		m := moved{w: w, top: w.top(t, w.dm), ownTop: w.top(t, w.own), dmSeqs: w.seqs(t, w.dmRun)}
		w.up(t)
		return m
	}
	t.Run("nothing stays in the own conversation", func(t *testing.T) {
		t.Parallel()
		m := setup(t)
		for _, table := range []string{"runs", "run_events", "posts", "replies", "attachments"} {
			if n := m.w.countIn(t, table, m.w.own); n != 0 {
				t.Errorf("%d %s left, want none", n, table)
			}
		}
	})
	t.Run("numbered after the chat's newest", func(t *testing.T) {
		t.Parallel()
		m := setup(t)
		if got := m.w.seqs(t, m.w.ownRun); !slices.Equal(got, []int64{m.top + 1, m.top + 2}) {
			t.Errorf("moved events %v, want [%d %d]", got, m.top+1, m.top+2)
		}
		if got := scalar[int64](t, m.w.s, `SELECT session_seq FROM posts WHERE run_id = $1`, m.w.ownRun); got != m.top+2 {
			t.Errorf("post %d, want its event's %d", got, m.top+2)
		}
		if got := m.w.top(t, m.w.dm); got != m.top+2 {
			t.Errorf("counter %d, want %d", got, m.top+2)
		}
	})
	t.Run("the chat's own rows keep their numbers", func(t *testing.T) {
		t.Parallel()
		m := setup(t)
		if got := m.w.seqs(t, m.w.dmRun); !slices.Equal(got, m.dmSeqs) {
			t.Errorf("%v → %v", m.dmSeqs, got)
		}
	})
	t.Run("the transcript is kept", func(t *testing.T) {
		t.Parallel()
		m := setup(t)
		if got := scalar[string](t, m.w.s, `SELECT transcript FROM runs WHERE id = $1`, m.w.ownRun); got != "session:"+m.w.own.String() {
			t.Errorf("transcript %q", got)
		}
	})
	t.Run("the stream numbers on after it", func(t *testing.T) {
		t.Parallel()
		m := setup(t)
		id := m.w.message(t, m.w.dm, "m2", "thanks")
		if got := scalar[int64](t, m.w.s, `SELECT session_seq FROM messages WHERE id = $1`, id); got != m.top+3 {
			t.Errorf("next message %d, want %d", got, m.top+3)
		}
	})
	t.Run("the schedule names no earlier conversation", func(t *testing.T) {
		t.Parallel()
		m := setup(t)
		if n := scalar[int](t, m.w.s, `SELECT count(*)::int FROM runs WHERE session_id = $1`, m.w.own); n != 0 {
			t.Errorf("own conversation holds %d runs: earlier_session_id would still name it", n)
		}
	})
	t.Run("down puts it back after its own and leaves what the chat gained", func(t *testing.T) {
		t.Parallel()
		m := setup(t)
		w := m.w
		gained := w.run(t, w.dm, "later", "succeeded")
		w.message(t, w.dm, "m2", "thanks")
		top := w.top(t, w.dm)
		w.down(t)
		w.holdsWhole(t, w.own, 1)
		if w.countIn(t, "replies", w.own) != 2 || w.countIn(t, "attachments", w.own) != 1 {
			t.Errorf("replies %d, files %d back; want 2 and 1", w.countIn(t, "replies", w.own), w.countIn(t, "attachments", w.own))
		}
		if got := w.seqs(t, w.ownRun); !slices.Equal(got, []int64{m.ownTop + 1, m.ownTop + 2}) {
			t.Errorf("events back as %v, want after the own conversation's %d", got, m.ownTop)
		}
		if n := w.countIn(t, "runs", w.dm); n != 2 || w.countIn(t, "messages", w.dm) != 2 || w.countIn(t, "posts", w.dm) != 2 {
			t.Errorf("DM %d runs, %d messages; want its own two runs and both messages", n, w.countIn(t, "messages", w.dm))
		}
		if got := w.seqs(t, gained); got[1] > top || w.top(t, w.dm) != top {
			t.Errorf("the chat's later run %v, counter %d; want both as they were (%d)", got, w.top(t, w.dm), top)
		}
		if n := scalar[int](t, w.s, `SELECT count(*)::int FROM pg_tables WHERE tablename = 'trigger_moves'`); n != 0 {
			t.Error("trigger_moves left after Down")
		}
	})
	t.Run("up again moves it again", func(t *testing.T) {
		t.Parallel()
		m := setup(t)
		m.w.down(t)
		m.w.up(t)
		if n := m.w.countIn(t, "runs", m.w.own); n != 0 {
			t.Errorf("%d runs left", n)
		}
		// The numbers Up gave first stay used: a reader may hold them.
		if got := m.w.seqs(t, m.w.ownRun); !slices.Equal(got, []int64{m.top + 3, m.top + 4}) || m.w.top(t, m.w.dm) != m.top+4 {
			t.Errorf("moved again as %v, counter %d; want [%d %d]", got, m.w.top(t, m.w.dm), m.top+3, m.top+4)
		}
		if n := scalar[int](t, m.w.s, `SELECT count(*)::int FROM trigger_moves WHERE id = $1 AND from_session = $2 AND to_session = $3`,
			m.w.ownRun, m.w.own, m.w.dm); n != 1 {
			t.Errorf("the run's move recorded %d times, want once", n)
		}
	})
}

// Several runs and messages with gaps in their numbers, and an event and a
// message from before the stream, move in their own order, the numbered ones
// numbered on from the chat's newest and the rest left unnumbered.
func TestEarlierTriggerRunsKeepTheirOrder(t *testing.T) {
	t.Parallel()
	w := newMoveWorld(t)
	second := w.run(t, w.own, "again", "succeeded")
	note := w.message(t, w.own, "m5", "a note")
	third := w.run(t, w.own, "once more", "succeeded")
	w.exec(t, `UPDATE run_events SET session_seq = NULL WHERE run_id = $1 AND seq = 1`, third)
	w.exec(t, `INSERT INTO messages (channel_id, user_id, external_id, text, session_id) VALUES ($1, $2, 'm6', 'old', $3)`, w.slack, w.user, w.own)
	w.exec(t, `UPDATE messages SET session_seq = NULL WHERE external_id = 'm6'`)
	w.exec(t, `UPDATE run_events SET session_seq = session_seq + 10 WHERE run_id = $1`, second)
	w.exec(t, `UPDATE posts SET session_seq = session_seq + 10 WHERE run_id = $1`, second)
	before := scalar[[]string](t, w.s, `SELECT array_agg(k ORDER BY seq) FROM (
		SELECT run_id::text || ':' || e.seq AS k, session_seq AS seq FROM run_events e WHERE session_id = $1 AND session_seq IS NOT NULL
		UNION ALL SELECT id::text, session_seq FROM messages WHERE session_id = $1 AND session_seq IS NOT NULL) x`, w.own)
	top := w.top(t, w.dm)
	w.up(t)
	after := scalar[[]string](t, w.s, `SELECT array_agg(k ORDER BY seq) FROM (
		SELECT run_id::text || ':' || e.seq AS k, session_seq AS seq FROM run_events e WHERE run_id = ANY($1) AND session_seq IS NOT NULL
		UNION ALL SELECT id::text, session_seq FROM messages WHERE id = $2) x`, []uuid.UUID{w.ownRun, second, third}, note)
	if !slices.Equal(after, before) {
		t.Errorf("order %v, want %v", after, before)
	}
	n := int64(len(before))
	if got := scalar[[]int64](t, w.s, `SELECT array_agg(session_seq ORDER BY session_seq) FROM run_events WHERE run_id = ANY($1) AND session_seq IS NOT NULL`,
		[]uuid.UUID{w.ownRun, second, third}); got[0] != top+1 || w.top(t, w.dm) != top+n {
		t.Errorf("numbers from %d, counter %d; want from %d up to %d", got[0], w.top(t, w.dm), top+1, top+n)
	}
	if got := scalar[int](t, w.s, `SELECT count(*)::int FROM run_events WHERE run_id = $1 AND session_seq IS NULL AND session_id = $2`, third, w.dm); got != 1 {
		t.Errorf("%d unnumbered events moved, want the one", got)
	}
	if got := scalar[int](t, w.s, `SELECT count(*)::int FROM messages WHERE external_id = 'm6' AND session_seq IS NULL AND session_id = $1`, w.dm); got != 1 {
		t.Errorf("%d unnumbered messages moved, want the one", got)
	}
}

// A watcher's earlier runs move as a schedule's do, and two own
// conversations into one chat land one after the other, the lower id first;
// Down sends each back to its own.
func TestEarlierTriggerRunsOfTwoTriggersShareTheChat(t *testing.T) {
	t.Parallel()
	w := newMoveWorld(t)
	watcher := scalar[uuid.UUID](t, w.s, `INSERT INTO watchers (id, team_id, name, objective, source, status, hub, created_by, target,
		hook_id, cooldown_seconds)
		VALUES (gen_random_uuid(), $1, 'releases', 'Tell me.', 'webhook', 'active', true, $2, 'chat',
		        'hook0123456789abcdef', 0) RETURNING id`, w.team, w.user)
	wOwn := w.ownOf(t, "watcher_id", watcher, secondOwn)
	wRun := w.run(t, wOwn, "v1", "succeeded")
	top := w.top(t, w.dm)
	w.up(t)
	if a, b := w.seqs(t, w.ownRun), w.seqs(t, wRun); !slices.Equal(a, []int64{top + 1, top + 2}) || !slices.Equal(b, []int64{top + 3, top + 4}) {
		t.Errorf("moved numbers %v then %v, want %d to %d, the lower own id first", a, b, top+1, top+4)
	}
	if w.countIn(t, "runs", wOwn) != 0 || w.countIn(t, "runs", w.own) != 0 {
		t.Error("a trigger's runs stayed behind")
	}
	w.down(t)
	w.holdsWhole(t, w.own, 1)
	w.holdsWhole(t, wOwn, 1)
}

// What belongs to a moved run moves with it: its question, room wait and
// memory request, and the own conversation's chain and conversation memory;
// and back again on Down.
func TestEarlierTriggerRunsTakeWhatIsTheirs(t *testing.T) {
	t.Parallel()
	w := newMoveWorld(t)
	w.exec(t, `INSERT INTO questions (team_id, run_id, root_run_id, session_id, call_id, question, expires_at, status, answer, ended_at)
		VALUES ($1, $2, $2, $3, 'q1', 'Publish?', now(), 'answered', 'yes', now())`, w.team, w.ownRun, w.own)
	w.exec(t, `INSERT INTO room_waits (team_id, run_id, root_run_id, session_id, reason, retry_at, ended, ended_at)
		VALUES ($1, $2, $2, $3, 'full', now(), 'room', now())`, w.team, w.ownRun, w.own)
	w.exec(t, `INSERT INTO memory_requests (team_id, run_id, session_id, scope, text, status, finished_at)
		VALUES ($1, $2, $3, 'conversation', 'Ships on Fridays.', 'kept', now())`, w.team, w.ownRun, w.own)
	w.exec(t, `INSERT INTO memories (team_id, scope, session_id, text, source) VALUES ($1, 'conversation', $2, 'Ships on Fridays.', 'run')`, w.team, w.own)
	chain := scalar[uuid.UUID](t, w.s, `INSERT INTO chains (id, team_id, session_id, max_handovers, token_budget)
		VALUES (gen_random_uuid(), $1, $2, 5, 1000) RETURNING id`, w.team, w.own)
	agent := scalar[uuid.UUID](t, w.s, `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'ledger', 'm', 1024, 'react', 5) RETURNING id`, w.team)
	w.exec(t, `INSERT INTO handovers (id, chain_id, team_id, session_id, from_run_id, event_seq, from_agent, to_agent_id, hop, text, state, done_at, reason)
		VALUES (gen_random_uuid(), $1, $2, $3, $4, 1, 'orchestrator', $5, 1, 'over', 'refused', now(), 'no')`, chain, w.team, w.own, w.ownRun, agent)
	tables := []string{"questions", "room_waits", "memory_requests", "memories", "chains", "handovers"}
	w.up(t)
	for _, table := range tables {
		if w.countIn(t, table, w.own) != 0 || w.countIn(t, table, w.dm) != 1 {
			t.Errorf("%s: %d left, %d in the chat; want it moved", table, w.countIn(t, table, w.own), w.countIn(t, table, w.dm))
		}
	}
	w.down(t)
	for _, table := range tables {
		if w.countIn(t, table, w.own) != 1 || w.countIn(t, table, w.dm) != 0 {
			t.Errorf("%s after Down: %d back, %d in the chat", table, w.countIn(t, table, w.own), w.countIn(t, table, w.dm))
		}
	}
}

// A conversation that cannot move whole is left as it was.
func TestEarlierTriggerRunsStayWhereTheyCannotMove(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, w moveWorld)
	}{
		{"a run queued", func(t *testing.T, w moveWorld) { w.run(t, w.own, "next", "queued") }},
		{"a run running", func(t *testing.T, w moveWorld) {
			id := w.run(t, w.own, "next", "queued")
			w.exec(t, `UPDATE runs SET status = 'running', worker = 'w', heartbeat_at = now() WHERE id = $1`, id)
		}},
		{"a message asked of an agent and not yet taken", func(t *testing.T, w moveWorld) {
			m := w.message(t, w.own, "m8", "and the docs")
			w.exec(t, `UPDATE messages SET asks = true, consumed_by = $2 WHERE id = $1`, m, w.ownRun)
			w.exec(t, `INSERT INTO message_asks (message_id, transcript) VALUES ($1, 'session:x')`, m)
		}},
		{"a run waiting", func(t *testing.T, w moveWorld) {
			id := w.run(t, w.own, "next", "queued")
			w.exec(t, `UPDATE runs SET status = 'waiting', waiting_since = now() WHERE id = $1`, id)
		}},
		{"its chat closed", func(t *testing.T, w moveWorld) {
			w.exec(t, `UPDATE sessions SET status = 'closed' WHERE id = $1`, w.dm)
		}},
		{"its own target", func(t *testing.T, w moveWorld) {
			w.exec(t, `UPDATE schedules SET target = 'own' WHERE id = $1`, w.schedule)
		}},
		{"a message waiting for an agent", func(t *testing.T, w moveWorld) {
			m := w.message(t, w.own, "m9", "and the docs")
			w.exec(t, `UPDATE messages SET asks = true WHERE id = $1`, m)
		}},
		{"a post no event numbers", func(t *testing.T, w moveWorld) {
			w.exec(t, `INSERT INTO posts (session_id, session_seq, run_id, event_seq, agent_name, kind, text)
				VALUES ($1, 9999, $2, 9, 'orchestrator', 'said', 'lost')`, w.own, w.ownRun)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newMoveWorld(t)
			tc.setup(t, w)
			runs := w.countIn(t, "runs", w.own)
			dmRuns, dmTop := w.countIn(t, "runs", w.dm), w.top(t, w.dm)
			w.up(t)
			if n := w.countIn(t, "runs", w.own); n != runs {
				t.Errorf("%d runs left of %d, want all kept", n, runs)
			}
			if w.countIn(t, "runs", w.dm) != dmRuns || w.top(t, w.dm) != dmTop {
				t.Errorf("the chat changed: %d runs, counter %d", w.countIn(t, "runs", w.dm), w.top(t, w.dm))
			}
			if n := scalar[int](t, w.s, `SELECT count(*)::int FROM trigger_moves`); n != 0 {
				t.Errorf("%d moves recorded, want none", n)
			}
		})
	}
}

// Down forgets a pair whose own conversation has gone since, and moves the
// rest back.
func TestEarlierTriggerRunsDownForgetsAGoneConversation(t *testing.T) {
	t.Parallel()
	w := newMoveWorld(t)
	_, second := w.scheduleInDM(t, "notes", secondOwn)
	w.run(t, second, "Notes.", "succeeded")
	w.up(t)
	w.exec(t, `DELETE FROM sessions WHERE id = $1`, w.own)
	w.down(t)
	if n := w.countIn(t, "runs", w.dm); n != 2 {
		t.Errorf("%d runs in the DM, want the gone one's moved run and the DM's own", n)
	}
	w.holdsWhole(t, second, 1)
}

// Nor does a chat deleted since, its runs with it, stop Down.
func TestEarlierTriggerRunsDownForgetsAGoneChat(t *testing.T) {
	t.Parallel()
	w := newMoveWorld(t)
	w.up(t)
	w.exec(t, `DELETE FROM sessions WHERE id = $1`, w.dm)
	w.down(t)
	w.holdsWhole(t, w.own, 0)
}

// A waiting memory proposal for the conversation moves with it, the
// conversation named in its sides too, so approving it writes into the
// chat; Down puts both back. A side naming another conversation is kept.
func TestEarlierTriggerRunsMoveAMemoryProposalsConversation(t *testing.T) {
	t.Parallel()
	w := newMoveWorld(t)
	stranger := uuid.New()
	side := func(session uuid.UUID) string {
		return `{"memory":{"scope":"conversation","session_id":"` + session.String() + `","text":"Ships on Fridays.","always":false}}`
	}
	propose := func(kind, before, after string) uuid.UUID {
		return scalar[uuid.UUID](t, w.s, `INSERT INTO improvement_proposals (team_id, kind, why, hypothesis, before, after, session_id)
			VALUES ($1, $2, 'w', 'h', $3::jsonb, $4::jsonb, $5) RETURNING id`, w.team, kind, before, after, w.own)
	}
	made := propose("memory_new", `{}`, side(w.own))
	dropped := propose("memory_drop", side(w.own), `{}`)
	foreign := propose("memory_edit", side(stranger), side(stranger))
	check := func(when string, id, at uuid.UUID, before, after string) {
		t.Helper()
		if ok := scalar[bool](t, w.s, `SELECT session_id = $2 AND before = $3::jsonb AND after = $4::jsonb
			FROM improvement_proposals WHERE id = $1`, id, at, before, after); !ok {
			t.Errorf("%s: proposal %s is not in %s with sides %s and %s", when, id, at, before, after)
		}
	}
	w.up(t)
	check("up", made, w.dm, `{}`, side(w.dm))
	check("up", dropped, w.dm, side(w.dm), `{}`)
	check("up", foreign, w.dm, side(stranger), side(stranger))
	w.down(t)
	check("down", made, w.own, `{}`, side(w.own))
	check("down", dropped, w.own, side(w.own), `{}`)
	check("down", foreign, w.own, side(stranger), side(stranger))
}

// A function a stopped Up left behind is replaced, not refused.
func TestEarlierTriggerRunsUpReplacesWhatAStoppedOneLeft(t *testing.T) {
	t.Parallel()
	w := newMoveWorld(t)
	w.exec(t, `CREATE TABLE trigger_moves (kind text NOT NULL, id uuid NOT NULL, from_session uuid NOT NULL, to_session uuid NOT NULL, PRIMARY KEY (kind, id))`)
	w.exec(t, `CREATE FUNCTION trigger_move(own uuid, chat uuid, back boolean) RETURNS bigint LANGUAGE sql AS $$ SELECT 0::bigint $$`)
	w.exec(t, `CREATE FUNCTION trigger_move_in(own uuid, answers_in text, chat uuid) RETURNS text LANGUAGE sql AS $$ SELECT 'left behind' $$`)
	w.up(t)
	if n := w.countIn(t, "runs", w.own); n != 0 {
		t.Errorf("%d runs left after Up over a stopped one's leftovers", n)
	}
}

// A conversation that cannot move does not stop the others moving.
func TestEarlierTriggerRunsMoveTheRestPastOneSkipped(t *testing.T) {
	t.Parallel()
	w := newMoveWorld(t)
	w.exec(t, `INSERT INTO posts (session_id, session_seq, run_id, event_seq, agent_name, kind, text)
		VALUES ($1, 9999, $2, 9, 'orchestrator', 'said', 'lost')`, w.own, w.ownRun)
	_, second := w.scheduleInDM(t, "notes", secondOwn)
	w.run(t, second, "Notes.", "succeeded")
	w.up(t)
	if n := w.countIn(t, "runs", w.own); n != 1 {
		t.Errorf("the skipped conversation holds %d runs, want its one", n)
	}
	if n := w.countIn(t, "runs", second); n != 0 {
		t.Errorf("the conversation after it holds %d runs, want them moved", n)
	}
}

// Messages no agent owes an answer do not hold the conversation back: one
// that asked nobody, and ones whose agents have all taken them.
func TestEarlierTriggerRunsMovePastAnsweredMessages(t *testing.T) {
	t.Parallel()
	w := newMoveWorld(t)
	w.message(t, w.own, "chatter", "nice")
	taken := w.message(t, w.own, "taken", "and the docs")
	w.exec(t, `UPDATE messages SET asks = true, consumed_by = $2 WHERE id = $1`, taken, w.ownRun)
	asked := w.message(t, w.own, "asked", "and the tests")
	w.exec(t, `UPDATE messages SET asks = true WHERE id = $1`, asked)
	w.exec(t, `INSERT INTO message_asks (message_id, transcript, consumed_by) VALUES ($1, 'session:x', $2)`, asked, w.ownRun)
	w.up(t)
	if w.countIn(t, "runs", w.own) != 0 || w.countIn(t, "messages", w.own) != 0 || w.countIn(t, "messages", w.dm) != 4 {
		t.Errorf("%d runs and %d messages left, %d messages in the chat; want all moved",
			w.countIn(t, "runs", w.own), w.countIn(t, "messages", w.own), w.countIn(t, "messages", w.dm))
	}
}

// Up or Down that fails at the second conversation keeps the first's move,
// and run again does the second alone.
func TestEarlierTriggerRunsCarryOnAfterAStop(t *testing.T) {
	t.Parallel()
	w := newMoveWorld(t)
	_, second := w.scheduleInDM(t, "notes", secondOwn)
	secondRun := w.run(t, second, "Notes.", "succeeded")
	top := w.top(t, w.dm)
	w.exec(t, `CREATE FUNCTION refuse_run() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'stopped'; END $$`)
	stop := func() {
		w.exec(t, `CREATE TRIGGER refuse_run BEFORE UPDATE ON runs FOR EACH ROW WHEN (OLD.id = '`+secondRun.String()+`') EXECUTE FUNCTION refuse_run()`)
	}
	goOn := func() { w.exec(t, `DROP TRIGGER refuse_run ON runs`) }

	stop()
	if _, err := w.p.UpTo(t.Context(), earlierTriggerRuns); err == nil {
		t.Fatal("Up went on past a failure")
	}
	if w.countIn(t, "runs", w.own) != 0 {
		t.Error("the first conversation's move was lost")
	}
	w.holdsWhole(t, second, 1)
	goOn()
	w.up(t)
	if a, b := w.seqs(t, w.ownRun), w.seqs(t, secondRun); !slices.Equal(a, []int64{top + 1, top + 2}) || !slices.Equal(b, []int64{top + 3, top + 4}) {
		t.Errorf("numbered %v and %v, want each moved once from %d", a, b, top+1)
	}
	if got := w.top(t, w.dm); got != top+4 {
		t.Errorf("counter %d, want %d", got, top+4)
	}

	stop()
	if _, err := w.p.DownTo(t.Context(), runFired); err == nil {
		t.Fatal("Down went on past a failure")
	}
	w.holdsWhole(t, w.own, 1)
	first := w.seqs(t, w.ownRun)
	goOn()
	w.down(t)
	w.holdsWhole(t, second, 1)
	if got := w.seqs(t, w.ownRun); !slices.Equal(got, first) {
		t.Errorf("the first moved back twice: %v → %v", first, got)
	}
}

// heldWhile runs Up while another transaction holds the rows lock takes, and
// calls release on it once Up waits for them; release nil holds them until
// Up is done.
func (w moveWorld) heldWhile(t *testing.T, lock string, row uuid.UUID, release func(tx pgx.Tx) error) {
	t.Helper()
	ctx := context.WithoutCancel(t.Context())
	tx, err := w.s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, lock, row); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := w.p.UpTo(ctx, earlierTriggerRuns)
		done <- err
	}()
	if release != nil {
		w.waitForALock(t)
		if err := release(tx); err != nil {
			t.Error(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Error(err)
		}
	}
	if err := <-done; err != nil {
		t.Fatalf("UpTo(%d): %v", earlierTriggerRuns, err)
	}
}

// waitForALock returns once a connection to this database waits for a lock.
func (w moveWorld) waitForALock(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if scalar[int](t, w.s, `SELECT count(*)::int FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`) > 0 {
			return
		}
	}
	t.Error("Up never waited for the held rows")
}

const holdSession = `SELECT 1 FROM sessions WHERE id = $1 FOR UPDATE`

// Rows another transaction holds are waited for: let go in time, the runs
// move; let go with the chat closed meanwhile, they stay.
func TestEarlierTriggerRunsWaitForAHeldConversation(t *testing.T) {
	t.Parallel()
	t.Run("let go in time", func(t *testing.T) {
		t.Parallel()
		w := newMoveWorld(t)
		w.heldWhile(t, holdSession, w.own, func(pgx.Tx) error { return nil })
		if n := w.countIn(t, "runs", w.own); n != 0 {
			t.Errorf("%d runs left, want them moved once the rows were free", n)
		}
	})
	t.Run("the chat closed meanwhile", func(t *testing.T) {
		t.Parallel()
		w := newMoveWorld(t)
		w.heldWhile(t, holdSession, w.dm, func(tx pgx.Tx) error {
			_, err := tx.Exec(context.WithoutCancel(t.Context()), `UPDATE sessions SET status = 'closed' WHERE id = $1`, w.dm)
			return err
		})
		w.holdsWhole(t, w.own, 1)
	})
}

// Rows held past the wait leave their conversation whole, and Up goes on:
// one own conversation's, one of its runs', or the chat's, which every
// conversation answering there needs.
func TestEarlierTriggerRunsLeaveAConversationHeldTooLong(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, lock string
		row        func(w moveWorld) uuid.UUID
		secondLeft int
	}{
		{"the own conversation", holdSession, func(w moveWorld) uuid.UUID { return w.own }, 0},
		{"a run of it", `SELECT 1 FROM runs WHERE id = $1 FOR UPDATE`, func(w moveWorld) uuid.UUID { return w.ownRun }, 0},
		{"the chat", holdSession, func(w moveWorld) uuid.UUID { return w.dm }, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newMoveWorld(t)
			_, second := w.scheduleInDM(t, "notes", secondOwn)
			w.run(t, second, "Notes.", "succeeded")
			w.heldWhile(t, tc.lock, tc.row(w), nil)
			w.holdsWhole(t, w.own, 1)
			w.holdsWhole(t, second, tc.secondLeft)
			if n := scalar[int](t, w.s, `SELECT count(*)::int FROM trigger_moves WHERE from_session = $1`, w.own); n != 0 {
				t.Errorf("%d moves recorded for the one that stayed", n)
			}
		})
	}
}
