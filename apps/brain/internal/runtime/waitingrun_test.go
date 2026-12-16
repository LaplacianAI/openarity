package runtime

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/approval"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// waitingRun is a channel run a worker holds, started by a person of the given
// role, with one request asked for them: what a run looks like just before
// it parks in a conversation.
type waitingRun struct {
	store *store.Store
	raw   *pgx.Conn
	run   db.Run
	user  uuid.UUID
	req   db.Approval
}

// waitingIn builds a waitingRun in a database of the test's own: a team, a
// Telegram channel and its conversation, the run held by worker for a
// member of the given role, and the request asked for them.
func waitingIn(t *testing.T, role string, requireOther bool) waitingRun {
	t.Helper()
	s, raw, _ := liveSchema(t)
	team, err := s.CreateTeam(t.Context(), "platform")
	if err != nil {
		t.Fatalf("CreateTeam: %v", err)
	}
	var channelID, sessionID uuid.UUID
	if err := raw.QueryRow(t.Context(),
		`INSERT INTO channels (team_id, provider, name) VALUES ($1, 'telegram', 'bot') RETURNING id`,
		team.ID).Scan(&channelID); err != nil {
		t.Fatalf("insert channel: %v", err)
	}
	if err := raw.QueryRow(t.Context(),
		`INSERT INTO sessions (team_id, channel_id, provider_ref, kind) VALUES ($1, $2, '42', 'direct') RETURNING id`,
		team.ID, channelID).Scan(&sessionID); err != nil {
		t.Fatalf("insert session: %v", err)
	}
	id := uuid.New()
	if _, err := raw.Exec(t.Context(), `
		INSERT INTO runs (id, team_id, session_id, root_run_id, agent_name, input, hub, reply_to_channel)
		VALUES ($1, $2, $3, $1, 'hub', 'open an issue about the disk', true, true)`, id, team.ID, sessionID); err != nil {
		t.Fatalf("insert run: %v", err)
	}
	row, err := s.GetRun(t.Context(), id)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}

	var user uuid.UUID
	if err := raw.QueryRow(t.Context(),
		`INSERT INTO users (issuer, subject) VALUES ('dev', $1) RETURNING id`, uuid.NewString()).Scan(&user); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	if _, err := raw.Exec(t.Context(),
		`INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, $3)`, row.TeamID, user, role); err != nil {
		t.Fatalf("add member: %v", err)
	}
	if _, err := raw.Exec(t.Context(), `
		UPDATE runs SET user_id = $2, status = 'running', worker = $3, heartbeat_at = now(), started_at = now()
		WHERE id = $1`, row.ID, user, worker); err != nil {
		t.Fatalf("hold the run: %v", err)
	}
	a, err := s.InsertApproval(t.Context(), db.InsertApprovalParams{
		TeamID: row.TeamID, RunID: row.ID, RootRunID: row.ID, CallID: "c1", Tool: "github__create_issue",
		Class: "write", Arguments: []byte(`{}`), Summary: "title: Disk full", Code: "7K2F",
		RequestedFor: &user, ExpiresAt: time.Now().Add(time.Hour), RequireOther: requireOther,
	})
	if err != nil {
		t.Fatalf("InsertApproval: %v", err)
	}
	return waitingRun{store: s, raw: raw, run: row, user: user, req: a}
}

// park parks the run with what it said, as the executor's park does without
// its kick and its enqueue, and fails the test unless the run is left
// waiting. It returns the waiting event its reply is named by, 0 when no
// reply was queued.
func (a waitingRun) park(t *testing.T, said string) int32 {
	t.Helper()
	after := mustPark(t, a.store, a.parking(said), false)
	if after.reply == nil {
		return 0
	}
	return after.reply.seq
}

// parking is the run's park for a person, with what it said, by the worker
// that holds it.
func (a waitingRun) parking(said string) parking {
	return a.parkingOf(a.run.ID, said)
}

// parkingOf is the park for a person of a run of the tree, a delegate's
// included, by the worker that holds them.
func (a waitingRun) parkingOf(id uuid.UUID, said string) parking {
	return parking{runID: id, worker: worker, why: waitsForPerson, said: said}
}

// promptRow is an approval prompt sent to the run's conversation: its text,
// the waiting event it is named by, and the requests it carries.
type promptRow struct {
	text   string
	seq    *int32
	detail approval.Prompt
}

// prompts is every approval prompt the run's conversation is sent, oldest
// first.
func (a waitingRun) prompts(t *testing.T) []promptRow {
	t.Helper()
	rows, err := a.raw.Query(t.Context(),
		`SELECT text, event_seq, detail FROM replies WHERE run_id = $1 AND kind = 'approval' ORDER BY id`, a.run.ID)
	if err != nil {
		t.Fatalf("read the prompts: %v", err)
	}
	defer rows.Close()
	var out []promptRow
	for rows.Next() {
		var p promptRow
		var detail []byte
		if err := rows.Scan(&p.text, &p.seq, &detail); err != nil {
			t.Fatalf("scan: %v", err)
		}
		if err := json.Unmarshal(detail, &p.detail); err != nil {
			t.Fatalf("the prompt's detail %s: %v", detail, err)
		}
		out = append(out, p)
	}
	return out
}

// delegate inserts a delegate of the run, held by the same worker, as a
// call of the run starts one.
func (a waitingRun) delegate(t *testing.T) uuid.UUID {
	t.Helper()
	child := uuid.New()
	a.exec(t, `
		INSERT INTO runs (id, team_id, session_id, root_run_id, parent_run_id, parent_tool_call, depth, agent_name, input,
		                  user_id, status, worker, heartbeat_at, started_at)
		VALUES ($1, $2, $3, $4, $4, 'call_1#a', 1, 'billing', 'refund', $5, 'running', $6, now(), now())`,
		child, a.run.TeamID, a.run.SessionID, a.run.ID, a.user, worker)
	return child
}

// runStatus is a run's status as it stands.
func (a waitingRun) runStatus(t *testing.T, id uuid.UUID) string {
	t.Helper()
	var status string
	if err := a.raw.QueryRow(t.Context(), `SELECT status FROM runs WHERE id = $1`, id).Scan(&status); err != nil {
		t.Fatalf("read run %s: %v", id, err)
	}
	return status
}

// output is what a run keeps as its output, nil when it said nothing.
func (a waitingRun) output(t *testing.T, id uuid.UUID) *string {
	t.Helper()
	var out *string
	if err := a.raw.QueryRow(t.Context(), `SELECT output FROM runs WHERE id = $1`, id).Scan(&out); err != nil {
		t.Fatalf("read run %s: %v", id, err)
	}
	return out
}

// waitingSaid is what the run's waiting event says it said.
func (a waitingRun) waitingSaid(t *testing.T) string {
	t.Helper()
	var said string
	if err := a.raw.QueryRow(t.Context(),
		`SELECT coalesce(payload->>'said', '') FROM run_events WHERE run_id = $1 AND kind = 'waiting'`, a.run.ID).Scan(&said); err != nil {
		t.Fatalf("read the waiting event: %v", err)
	}
	return said
}

// waitingEvents is how many waiting events a run has recorded.
func (a waitingRun) waitingEvents(t *testing.T, id uuid.UUID) int {
	t.Helper()
	var n int
	if err := a.raw.QueryRow(t.Context(),
		`SELECT count(*) FROM run_events WHERE run_id = $1 AND kind = 'waiting'`, id).Scan(&n); err != nil {
		t.Fatalf("count run %s's waiting events: %v", id, err)
	}
	return n
}

// answered approves the run's request before it parks, as a person on the
// dashboard can while the run still works.
func (a waitingRun) answered(t *testing.T) {
	t.Helper()
	_, again, err := decideApproval(t.Context(), a.store, decision{
		ID: a.req.ID, TeamID: a.run.TeamID, By: a.user, Status: "approved", Scope: "once", Via: "dashboard",
		Allowed: func(db.Approval) error { return nil },
	})
	if err != nil || again != nil {
		t.Fatalf("approve = %v, queued %v; want approved and nothing queued while the run is held", err, again)
	}
}

// replyMode sets how the run's channel is sent its steps: final or events.
func (a waitingRun) replyMode(t *testing.T, mode string) {
	t.Helper()
	a.channel(t, `reply_mode = $2`, mode)
}

// stepReply is a reply sent as a step is: its text and the run event it is
// named by.
type stepReply struct {
	text string
	seq  int32
}

// stepReplies is what the run's conversation is sent as steps, oldest first.
func (a waitingRun) stepReplies(t *testing.T) []stepReply {
	t.Helper()
	rows, err := a.raw.Query(t.Context(),
		`SELECT text, event_seq FROM replies WHERE run_id = $1 AND kind = 'event' ORDER BY id`, a.run.ID)
	if err != nil {
		t.Fatalf("read the step replies: %v", err)
	}
	defer rows.Close()
	var out []stepReply
	for rows.Next() {
		var r stepReply
		if err := rows.Scan(&r.text, &r.seq); err != nil {
			t.Fatalf("scan: %v", err)
		}
		out = append(out, r)
	}
	return out
}

// scheduled makes the run's conversation a schedule's, as a run it fires
// has: it posts to the chat of the person who made it, waiting lines and
// what it said included.
func (a waitingRun) scheduled(t *testing.T) {
	t.Helper()
	a.exec(t, `
		WITH s AS (
			INSERT INTO schedules (id, team_id, created_by, hub, name, objective, kind, rule, anchor, timezone, status, next_fire_at)
			VALUES (gen_random_uuid(), $2, $3, true, 'daily', 'check the disk', 'every', '3600', now(), 'UTC', 'active', now() + interval '1 hour')
			RETURNING id)
		UPDATE sessions SET schedule_id = (SELECT id FROM s) WHERE id = $1`, a.run.SessionID, a.run.TeamID, a.user)
}

// watched makes the run's conversation a watcher's, as a run it starts has:
// like a schedule's, it posts to the chat of the person who made it.
func (a waitingRun) watched(t *testing.T) {
	t.Helper()
	a.exec(t, `
		WITH w AS (
			INSERT INTO watchers (id, team_id, created_by, hub, name, objective, source, hook_id, status)
			VALUES (gen_random_uuid(), $2, $3, true, 'deploys', 'tell me when a deploy fails', 'webhook', 'hook-0123456789abcdef', 'active')
			RETURNING id)
		UPDATE sessions SET watcher_id = (SELECT id FROM w) WHERE id = $1`, a.run.SessionID, a.run.TeamID, a.user)
}

// refuseReplies makes the replies table refuse any reply holding the given
// text, a prompt quoting it included. It is altered in this test's own
// database (liveSchema copies a template per test), so no other test sees
// it.
func (a waitingRun) refuseReplies(t *testing.T, text string) {
	t.Helper()
	a.exec(t, `ALTER TABLE replies ADD CONSTRAINT refuse_for_test CHECK (strpos(text, `+literal(text)+`) = 0)`)
}

// refuseOutput makes the runs table refuse the given text as a run's output,
// in this test's own database as refuseReplies does.
func (a waitingRun) refuseOutput(t *testing.T, text string) {
	t.Helper()
	a.exec(t, `ALTER TABLE runs ADD CONSTRAINT refuse_for_test CHECK (output IS DISTINCT FROM `+literal(text)+`)`)
}

// literal quotes text as an SQL string literal, for DDL, which takes no
// parameters.
func literal(text string) string {
	return `'` + strings.ReplaceAll(text, `'`, `''`) + `'`
}

// channel updates the run's channel with the given SET clause, whose
// parameters start at $2 ($1 is the run's conversation). The channel keeps
// an agent to answer it, which a custom channel needs.
func (a waitingRun) channel(t *testing.T, set string, args ...any) {
	t.Helper()
	a.exec(t, `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		SELECT $1, 'answerer', 'test/model', 1024, 'react', 5
		WHERE NOT EXISTS (SELECT 1 FROM agents WHERE team_id = $1 AND name = 'answerer')`, a.run.TeamID)
	a.exec(t, `UPDATE channels SET default_agent_id = coalesce(default_agent_id,
			(SELECT a.id FROM agents a JOIN sessions s ON s.team_id = a.team_id WHERE s.id = $1 AND a.name = 'answerer')), `+set+`
		WHERE id = (SELECT channel_id FROM sessions WHERE id = $1)`,
		append([]any{a.run.SessionID}, args...)...)
}

// exec runs a statement of the test's own setup.
func (a waitingRun) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := a.raw.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// approvalStatus is the run's request as it stands: pending, approved,
// denied, expired or cancelled.
func (a waitingRun) approvalStatus(t *testing.T) string {
	t.Helper()
	var status string
	if err := a.raw.QueryRow(t.Context(), `SELECT status FROM approvals WHERE id = $1`, a.req.ID).Scan(&status); err != nil {
		t.Fatalf("read the request: %v", err)
	}
	return status
}

// recordingExecutor is an executor over the run's store that records the
// replies it kicks and the runs it enqueues, as the workers would take them.
type recordingExecutor struct {
	*Executor
	kicks *stepKicks
	runs  *enqueues
}

// enqueues records the runs an executor enqueues, as stepKicks records its
// kicks.
type enqueues struct {
	mu  sync.Mutex
	ids []uuid.UUID
}

func (q *enqueues) enqueue(id uuid.UUID, _ int32) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.ids = append(q.ids, id)
	return nil
}

// executor is a recordingExecutor for the run's store, failing each kick with
// kickErr.
func (a waitingRun) executor(kickErr error) recordingExecutor {
	k := &stepKicks{err: kickErr}
	runs := &enqueues{}
	return recordingExecutor{
		Executor: &Executor{store: a.store, logger: quietLogger(), kickEvent: k.kick, enqueue: runs.enqueue},
		kicks:    k,
		runs:     runs,
	}
}

// kicked is the waiting events it kicked, in order.
func (r recordingExecutor) kicked() []int32 {
	r.kicks.mu.Lock()
	defer r.kicks.mu.Unlock()
	return append([]int32(nil), r.kicks.seqs...)
}

// enqueued is the runs it enqueued, in order.
func (r recordingExecutor) enqueued() []uuid.UUID {
	r.runs.mu.Lock()
	defer r.runs.mu.Unlock()
	return append([]uuid.UUID(nil), r.runs.ids...)
}

// replies is how many replies of any kind a run has queued.
func (a waitingRun) replies(t *testing.T, id uuid.UUID) int {
	t.Helper()
	var n int
	if err := a.raw.QueryRow(t.Context(), `SELECT count(*) FROM replies WHERE run_id = $1`, id).Scan(&n); err != nil {
		t.Fatalf("count run %s's replies: %v", id, err)
	}
	return n
}

// cancelHeld cancels a run as a person's cancel does, whatever holds it: its
// status and when it finished, and nothing else, so a worker that holds it
// still does.
const cancelHeld = `UPDATE runs SET status = 'cancelled', finished_at = now() WHERE id = $1`

// cancel cancels a run while its worker still holds it, as a person's cancel
// lands mid-turn.
func (a waitingRun) cancel(t *testing.T, id uuid.UUID) {
	t.Helper()
	a.exec(t, cancelHeld, id)
}
