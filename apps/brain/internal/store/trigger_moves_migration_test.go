package store

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/pressly/goose/v3"
)

// 20261231094500_run_fired.sql, then the move of earlier trigger runs.
const (
	runFired           = 20261231094500
	earlierTriggerRuns = 20261231094600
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
	w.schedule = scalar[uuid.UUID](t, s, `INSERT INTO schedules (id, team_id, name, objective, kind, rule, anchor, timezone,
		status, next_fire_at, hub, created_by, target)
		VALUES (gen_random_uuid(), $1, 'plan', 'Plan.', 'every', '1h', now(), 'UTC', 'active', now() + interval '1 hour',
		        true, $2, 'chat') RETURNING id`, w.team, w.user)
	w.own = w.ownOf(t, "schedule_id", w.schedule)
	w.ownRun = w.run(t, w.own, "Plan.", "succeeded")
	file := scalar[uuid.UUID](t, s, `INSERT INTO attachments (object_key, media_type, size_bytes, filename, session_id, team_id, run_id, tool, call_id)
		VALUES ('k', 'text/plain', 1, 'plan.txt', $1, $2, $3, 'Write', 'c1') RETURNING id`, w.own, w.team, w.ownRun)
	w.exec(t, `INSERT INTO replies (team_id, run_id, session_id, channel_id, kind, text, attachment_id, call_id)
		VALUES ($1, $2, $3, $4, 'file', 'plan.txt', $5, 'c1')`, w.team, w.ownRun, w.own, w.slack, file)
	w.exec(t, `INSERT INTO replies (team_id, run_id, session_id, channel_id, kind, text, status, sent_at)
		VALUES ($1, $2, $3, $4, 'answer', 'Done.', 'sent', now())`, w.team, w.ownRun, w.own, w.slack)
	return w
}

// ownOf is the own conversation of a schedule or watcher (column) in the DM.
func (w moveWorld) ownOf(t *testing.T, column string, id uuid.UUID) uuid.UUID {
	t.Helper()
	return scalar[uuid.UUID](t, w.s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind, user_id, `+column+`)
		VALUES ($1, $2, 'D0DM', 'direct', $3, $4) RETURNING id`, w.team, w.slack, w.user, id)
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

// in is how many of table's rows are in session.
func (w moveWorld) in(t *testing.T, table string, session uuid.UUID) int {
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

// kept is whether the own conversation still holds everything it held.
func (w moveWorld) kept(t *testing.T, own uuid.UUID, runs int) {
	t.Helper()
	if n := w.in(t, "runs", own); n != runs || w.in(t, "run_events", own) != 2*runs || w.in(t, "posts", own) != runs {
		t.Errorf("own conversation holds %d runs, %d events, %d posts; want %d runs kept whole",
			n, w.in(t, "run_events", own), w.in(t, "posts", own), runs)
	}
}

// The earlier run moves into the DM with all of it, numbered after the
// DM's newest row; the DM's own rows and the transcript are untouched; the
// stream numbers on after it. Each case starts from a fresh world.
func TestEarlierTriggerRunsMoveIntoTheChat(t *testing.T) {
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
		m := setup(t)
		for _, table := range []string{"runs", "run_events", "posts", "replies", "attachments"} {
			if n := m.w.in(t, table, m.w.own); n != 0 {
				t.Errorf("%d %s left, want none", n, table)
			}
		}
	})
	t.Run("numbered after the chat's newest", func(t *testing.T) {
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
		m := setup(t)
		if got := m.w.seqs(t, m.w.dmRun); !slices.Equal(got, m.dmSeqs) {
			t.Errorf("%v → %v", m.dmSeqs, got)
		}
	})
	t.Run("the transcript is kept", func(t *testing.T) {
		m := setup(t)
		if got := scalar[string](t, m.w.s, `SELECT transcript FROM runs WHERE id = $1`, m.w.ownRun); got != "session:"+m.w.own.String() {
			t.Errorf("transcript %q", got)
		}
	})
	t.Run("the stream numbers on after it", func(t *testing.T) {
		m := setup(t)
		id := m.w.message(t, m.w.dm, "m2", "thanks")
		if got := scalar[int64](t, m.w.s, `SELECT session_seq FROM messages WHERE id = $1`, id); got != m.top+3 {
			t.Errorf("next message %d, want %d", got, m.top+3)
		}
	})
	t.Run("the schedule names no earlier conversation", func(t *testing.T) {
		m := setup(t)
		if n := scalar[int](t, m.w.s, `SELECT count(*)::int FROM runs WHERE session_id = $1`, m.w.own); n != 0 {
			t.Errorf("own conversation holds %d runs: earlier_session_id would still name it", n)
		}
	})
	t.Run("down puts it back after its own and leaves what the chat gained", func(t *testing.T) {
		m := setup(t)
		w := m.w
		gained := w.run(t, w.dm, "later", "succeeded")
		w.message(t, w.dm, "m2", "thanks")
		top := w.top(t, w.dm)
		w.down(t)
		w.kept(t, w.own, 1)
		if w.in(t, "replies", w.own) != 2 || w.in(t, "attachments", w.own) != 1 {
			t.Errorf("replies %d, files %d back; want 2 and 1", w.in(t, "replies", w.own), w.in(t, "attachments", w.own))
		}
		if got := w.seqs(t, w.ownRun); !slices.Equal(got, []int64{m.ownTop + 1, m.ownTop + 2}) {
			t.Errorf("events back as %v, want after the own conversation's %d", got, m.ownTop)
		}
		if n := w.in(t, "runs", w.dm); n != 2 || w.in(t, "messages", w.dm) != 2 || w.in(t, "posts", w.dm) != 2 {
			t.Errorf("DM %d runs, %d messages; want its own two runs and both messages", n, w.in(t, "messages", w.dm))
		}
		if got := w.seqs(t, gained); got[1] > top || w.top(t, w.dm) != top {
			t.Errorf("the chat's later run %v, counter %d; want both as they were (%d)", got, w.top(t, w.dm), top)
		}
		if n := scalar[int](t, w.s, `SELECT count(*)::int FROM pg_tables WHERE tablename = 'trigger_moves'`); n != 0 {
			t.Error("trigger_moves left after Down")
		}
	})
	t.Run("up again moves it again", func(t *testing.T) {
		m := setup(t)
		m.w.down(t)
		m.w.up(t)
		if n := m.w.in(t, "runs", m.w.own); n != 0 {
			t.Errorf("%d runs left", n)
		}
	})
}

// Several runs and messages with gaps in their numbers, and an event and a
// message from before the stream, move in their own order, the numbered ones
// numbered on from the chat's newest and the rest left unnumbered.
func TestEarlierTriggerRunsKeepTheirOrder(t *testing.T) {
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
// conversations into one chat land one after the other with unique numbers;
// Down sends each back to its own.
func TestEarlierTriggerRunsOfTwoTriggersShareTheChat(t *testing.T) {
	w := newMoveWorld(t)
	watcher := scalar[uuid.UUID](t, w.s, `INSERT INTO watchers (id, team_id, name, objective, source, status, hub, created_by, target,
		hook_id, cooldown_seconds)
		VALUES (gen_random_uuid(), $1, 'releases', 'Tell me.', 'webhook', 'active', true, $2, 'chat',
		        'hook0123456789abcdef', 0) RETURNING id`, w.team, w.user)
	wOwn := w.ownOf(t, "watcher_id", watcher)
	wRun := w.run(t, wOwn, "v1", "succeeded")
	top := w.top(t, w.dm)
	w.up(t)
	all := append(w.seqs(t, w.ownRun), w.seqs(t, wRun)...)
	slices.Sort(all)
	if want := []int64{top + 1, top + 2, top + 3, top + 4}; !slices.Equal(all, want) {
		t.Errorf("moved numbers %v, want %v", all, want)
	}
	if w.in(t, "runs", wOwn) != 0 || w.in(t, "runs", w.own) != 0 {
		t.Error("a trigger's runs stayed behind")
	}
	w.down(t)
	w.kept(t, w.own, 1)
	w.kept(t, wOwn, 1)
}

// What belongs to a moved run moves with it: its question, room wait and
// memory request, and the own conversation's chain and conversation memory;
// and back again on Down.
func TestEarlierTriggerRunsTakeWhatIsTheirs(t *testing.T) {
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
		if w.in(t, table, w.own) != 0 || w.in(t, table, w.dm) != 1 {
			t.Errorf("%s: %d left, %d in the chat; want it moved", table, w.in(t, table, w.own), w.in(t, table, w.dm))
		}
	}
	w.down(t)
	for _, table := range tables {
		if w.in(t, table, w.own) != 1 || w.in(t, table, w.dm) != 0 {
			t.Errorf("%s after Down: %d back, %d in the chat", table, w.in(t, table, w.own), w.in(t, table, w.dm))
		}
	}
}

// A conversation that cannot move whole is left as it was.
func TestEarlierTriggerRunsStayWhereTheyCannotMove(t *testing.T) {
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
			w := newMoveWorld(t)
			tc.setup(t, w)
			runs := w.in(t, "runs", w.own)
			dmRuns, dmTop := w.in(t, "runs", w.dm), w.top(t, w.dm)
			w.up(t)
			if n := w.in(t, "runs", w.own); n != runs {
				t.Errorf("%d runs left of %d, want all kept", n, runs)
			}
			if w.in(t, "runs", w.dm) != dmRuns || w.top(t, w.dm) != dmTop {
				t.Errorf("the chat changed: %d runs, counter %d", w.in(t, "runs", w.dm), w.top(t, w.dm))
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
	w := newMoveWorld(t)
	other := scalar[uuid.UUID](t, w.s, `INSERT INTO schedules (id, team_id, name, objective, kind, rule, anchor, timezone,
		status, next_fire_at, hub, created_by, target)
		VALUES (gen_random_uuid(), $1, 'notes', 'Notes.', 'every', '1h', now(), 'UTC', 'active', now() + interval '1 hour',
		        true, $2, 'chat') RETURNING id`, w.team, w.user)
	oOwn := w.ownOf(t, "schedule_id", other)
	w.run(t, oOwn, "Notes.", "succeeded")
	w.up(t)
	w.exec(t, `DELETE FROM sessions WHERE id = $1`, w.own)
	w.down(t)
	if n := w.in(t, "runs", w.dm); n != 2 {
		t.Errorf("%d runs in the DM, want the gone one's moved run and the DM's own", n)
	}
	w.kept(t, oOwn, 1)
}

// A waiting memory proposal for the conversation moves with it, the
// conversation named in its sides too, so approving it writes into the
// chat; Down puts both back.
func TestEarlierTriggerRunsMoveAMemoryProposalsConversation(t *testing.T) {
	w := newMoveWorld(t)
	side := func(session uuid.UUID) string {
		return `{"memory":{"scope":"conversation","session_id":"` + session.String() + `","text":"Ships on Fridays.","always":false}}`
	}
	id := scalar[uuid.UUID](t, w.s, `INSERT INTO improvement_proposals (team_id, kind, why, hypothesis, before, after, session_id)
		VALUES ($1, 'memory_new', 'w', 'h', '{}', $2::jsonb, $3) RETURNING id`, w.team, side(w.own), w.own)
	named := func() (uuid.UUID, string) {
		var at uuid.UUID
		var in string
		if err := w.s.pool.QueryRow(t.Context(), `SELECT session_id, after #>> '{memory,session_id}' FROM improvement_proposals WHERE id = $1`, id).Scan(&at, &in); err != nil {
			t.Fatal(err)
		}
		return at, in
	}
	w.up(t)
	if at, in := named(); at != w.dm || in != w.dm.String() {
		t.Errorf("proposal in %s naming %s, want the chat %s in both", at, in, w.dm)
	}
	w.down(t)
	if at, in := named(); at != w.own || in != w.own.String() {
		t.Errorf("after Down in %s naming %s, want its own %s", at, in, w.own)
	}
}

// A function a stopped Up left behind is replaced, not refused.
func TestEarlierTriggerRunsUpReplacesWhatAStoppedOneLeft(t *testing.T) {
	w := newMoveWorld(t)
	w.exec(t, `CREATE TABLE trigger_moves (kind text NOT NULL, id uuid NOT NULL, from_session uuid NOT NULL, to_session uuid NOT NULL, PRIMARY KEY (kind, id))`)
	w.exec(t, `CREATE FUNCTION trigger_move(here uuid, there uuid, own uuid, chat uuid) RETURNS bigint LANGUAGE sql AS $$ SELECT 0::bigint $$`)
	w.up(t)
	if n := w.in(t, "runs", w.own); n != 0 {
		t.Errorf("%d runs left after Up over a stopped one's leftovers", n)
	}
}

// A conversation that cannot move does not stop the others moving.
func TestEarlierTriggerRunsMoveTheRestPastOneSkipped(t *testing.T) {
	w := newMoveWorld(t)
	w.exec(t, `INSERT INTO posts (session_id, session_seq, run_id, event_seq, agent_name, kind, text)
		VALUES ($1, 9999, $2, 9, 'orchestrator', 'said', 'lost')`, w.own, w.ownRun)
	other := scalar[uuid.UUID](t, w.s, `INSERT INTO schedules (id, team_id, name, objective, kind, rule, anchor, timezone,
		status, next_fire_at, hub, created_by, target)
		VALUES ('ffffffff-ffff-4fff-8fff-ffffffffffff', $1, 'notes', 'Notes.', 'every', '1h', now(), 'UTC', 'active',
		        now() + interval '1 hour', true, $2, 'chat') RETURNING id`, w.team, w.user)
	oOwn := scalar[uuid.UUID](t, w.s, `INSERT INTO sessions (id, team_id, channel_id, provider_ref, kind, user_id, schedule_id)
		VALUES ('ffffffff-ffff-4fff-8fff-ffffffffffff', $1, $2, 'D0DM', 'direct', $3, $4) RETURNING id`, w.team, w.slack, w.user, other)
	w.run(t, oOwn, "Notes.", "succeeded")
	w.up(t)
	if n := w.in(t, "runs", w.own); n != 1 {
		t.Errorf("the skipped conversation holds %d runs, want its one", n)
	}
	if n := w.in(t, "runs", oOwn); n != 0 {
		t.Errorf("the conversation after it holds %d runs, want them moved", n)
	}
}

// A conversation another connection holds is skipped, not waited on, and
// the rest still move; the chat held skips every pair.
func TestEarlierTriggerRunsSkipAHeldConversation(t *testing.T) {
	w := newMoveWorld(t)
	other := scalar[uuid.UUID](t, w.s, `INSERT INTO schedules (id, team_id, name, objective, kind, rule, anchor, timezone,
		status, next_fire_at, hub, created_by, target)
		VALUES (gen_random_uuid(), $1, 'notes', 'Notes.', 'every', '1h', now(), 'UTC', 'active', now() + interval '1 hour',
		        true, $2, 'chat') RETURNING id`, w.team, w.user)
	oOwn := w.ownOf(t, "schedule_id", other)
	w.run(t, oOwn, "Notes.", "succeeded")

	ctx := context.WithoutCancel(t.Context())
	tx, err := w.s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM sessions WHERE id = $1 FOR UPDATE`, w.own); err != nil {
		t.Fatal(err)
	}
	w.up(t)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	w.kept(t, w.own, 1)
	if n := w.in(t, "runs", oOwn); n != 0 {
		t.Errorf("the other schedule's %d runs stayed, want them moved", n)
	}
}

func TestEarlierTriggerRunsSkipEveryPairWhileTheChatIsHeld(t *testing.T) {
	w := newMoveWorld(t)
	ctx := context.WithoutCancel(t.Context())
	tx, err := w.s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM sessions WHERE id = $1 FOR UPDATE`, w.dm); err != nil {
		t.Fatal(err)
	}
	w.up(t)
	w.kept(t, w.own, 1)
}
