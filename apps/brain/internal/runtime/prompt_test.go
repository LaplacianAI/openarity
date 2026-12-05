package runtime

import (
	"encoding/json"
	"errors"
	"strings"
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

// park parks the run with what it said, as the executor does.
func (a waitingRun) park(t *testing.T, said string) int32 {
	t.Helper()
	parked, again, replied, err := parkAndReply(t.Context(), a.store, parking{run: a.run.ID, worker: worker, why: waitsForPerson, said: said})
	if err != nil || !parked || again != nil {
		t.Fatalf("park = parked %v, queued %v, %v; want parked and waiting", parked, again, err)
	}
	return replied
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

// A person who may approve their own is asked in the conversation, in the
// agent's words and the brain's footer, keyed by the waiting event.
func TestAWaitingRunAsksItsPersonInTheirConversation(t *testing.T) {
	a := waitingIn(t, "member", false)

	seq := a.park(t, "I'd like to open an issue about the full disk. OK?")
	if seq == 0 {
		t.Fatal("no prompt was queued")
	}

	got := a.prompts(t)
	if len(got) != 1 {
		t.Fatalf("%d prompts, want 1", len(got))
	}
	p := got[0]
	if p.seq == nil || *p.seq != seq {
		t.Errorf("the prompt is keyed %v, want the waiting event %d", p.seq, seq)
	}
	if !strings.HasPrefix(p.text, "I'd like to open an issue about the full disk. OK?\n\n") {
		t.Errorf("the prompt does not begin with the agent's words: %q", p.text)
	}
	if !strings.Contains(p.text, "create_issue on github · reply yes 7K2F or no 7K2F") {
		t.Errorf("the footer does not say how to answer: %q", p.text)
	}
	want := approval.PromptRequest{ID: a.req.ID.String(), Code: "7K2F", Tool: "github__create_issue", Summary: "title: Disk full", Ask: true}
	if r := p.detail.Requests; len(r) != 1 || r[0].ID != want.ID || r[0].Code != want.Code || !r[0].Ask || r[0].Summary != want.Summary {
		t.Errorf("the prompt's requests are %+v, want %+v", r, want)
	}
}

// Someone who may not approve their own, or a request a rule wants someone
// else to answer, is told an approver was asked: no code reaches the chat.
func TestARequestForAnApproverIsOnlySaidToHaveGoneToOne(t *testing.T) {
	for name, c := range map[string]struct {
		role         string
		requireOther bool
	}{
		"a guest":            {role: "guest"},
		"someone else's eye": {role: "admin", requireOther: true},
	} {
		t.Run(name, func(t *testing.T) {
			a := waitingIn(t, c.role, c.requireOther)
			a.park(t, "I need an approver's OK to open the issue.")

			p := a.prompts(t)[0]
			if strings.Contains(p.text, "7K2F") || !strings.Contains(p.text, "sent to an approver") {
				t.Errorf("the prompt says %q", p.text)
			}
			if r := p.detail.Requests[0]; r.Ask || r.Code != "" {
				t.Errorf("the request carries %+v, want no code and not asked here", r)
			}
		})
	}
}

// A run whose requests were all answered before it parked goes straight back
// to the queue: there is nothing to ask, so no prompt.
func TestARunAnsweredBeforeItParksAsksNothing(t *testing.T) {
	a := waitingIn(t, "member", false)
	a.exec(t, `UPDATE approvals SET status = 'approved', decided_at = now(), decided_via = 'dashboard', decided_by = $2, decision_scope = 'once' WHERE id = $1`,
		a.req.ID, a.user)
	said := "I'd like to open an issue."
	parked, again, _, err := parkAndReply(t.Context(), a.store, parking{run: a.run.ID, worker: worker, why: waitsForPerson, said: said})
	if err != nil || !parked || again == nil {
		t.Fatalf("park = parked %v, queued %v, %v; want queued again", parked, again, err)
	}
	if got := a.prompts(t); len(got) != 0 {
		t.Errorf("%d prompts for a run with nothing to ask", len(got))
	}
}

// A delegate's words are its report to the agent that asked it, never a
// message in the conversation: a delegate parks and stays parked for its
// parent, and only the top of the tree asks.
func TestADelegateThatParksAsksNothing(t *testing.T) {
	a := waitingIn(t, "member", false)
	child := a.delegate(t)
	if _, err := a.store.InsertApproval(t.Context(), db.InsertApprovalParams{
		TeamID: a.run.TeamID, RunID: child, RootRunID: a.run.ID, CallID: "c2", Tool: "mail__send", Class: "write",
		Arguments: []byte(`{}`), Code: "9ABC", RequestedFor: &a.user, ExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("InsertApproval: %v", err)
	}

	said := "the refund needs an OK"
	if err := parkChild(t.Context(), a.store, parking{run: child, worker: worker, why: waitsForPerson, said: said}); err != nil {
		t.Fatalf("a delegate's park: %v", err)
	}
	if got := a.runStatus(t, child); got != "waiting" {
		t.Errorf("the delegate is %s; want waiting for its parent", got)
	}
	if got := a.output(t, child); got == nil || *got != said {
		t.Errorf("the delegate's output %v; want what it said, %q", got, said)
	}
	if got := a.waitingEvents(t, child); got != 1 {
		t.Errorf("%d waiting events; want one", got)
	}
	if got := a.prompts(t); len(got) != 0 {
		t.Errorf("%d prompts from a delegate", len(got))
	}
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

// A run that answers no channel (the dashboard's, the API's) parks as before
// and writes no prompt.
func TestARunThatAnswersNoChannelAsksNothingInOne(t *testing.T) {
	a := waitingIn(t, "member", false)
	a.exec(t, `UPDATE runs SET reply_to_channel = false WHERE id = $1`, a.run.ID)
	if seq := a.park(t, "OK to open it?"); seq != 0 {
		t.Errorf("a run that answers no channel queued prompt %d", seq)
	}
	if got := a.prompts(t); len(got) != 0 {
		t.Errorf("%d prompts", len(got))
	}
}

// A custom channel with no reply URL has nowhere to post a prompt: the run
// parks and nothing is queued to be given up.
func TestARunOnAChannelWithNowhereToReplyAsksNothingInIt(t *testing.T) {
	a := waitingIn(t, "member", false)
	a.exec(t, `
		UPDATE channels SET provider = 'custom', reply_url = NULL
		WHERE id = (SELECT channel_id FROM sessions WHERE id = $1)`, a.run.SessionID)
	if seq := a.park(t, "OK to open it?"); seq != 0 {
		t.Errorf("a channel with nowhere to post queued prompt %d", seq)
	}
	if got := a.prompts(t); len(got) != 0 {
		t.Errorf("%d prompts", len(got))
	}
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
	a.exec(t, `
		UPDATE channels SET reply_mode = $2
		WHERE id = (SELECT channel_id FROM sessions WHERE id = $1)`, a.run.SessionID, mode)
}

// eventRow is a reply sent as a step is: its text and the run event it is
// named by.
type eventRow struct {
	text string
	seq  int32
}

// events is what the run's conversation is sent as steps, oldest first.
func (a waitingRun) events(t *testing.T) []eventRow {
	t.Helper()
	rows, err := a.raw.Query(t.Context(),
		`SELECT text, event_seq FROM replies WHERE run_id = $1 AND kind = 'event' ORDER BY id`, a.run.ID)
	if err != nil {
		t.Fatalf("read the events: %v", err)
	}
	defer rows.Close()
	var out []eventRow
	for rows.Next() {
		var e eventRow
		if err := rows.Scan(&e.text, &e.seq); err != nil {
			t.Fatalf("scan: %v", err)
		}
		out = append(out, e)
	}
	return out
}

// A run whose every request was answered before it parked is queued again
// at once, asking nothing; what it said still reaches its conversation,
// whatever the channel's reply mode, keyed by the waiting event and returned
// so it is kicked. The turn it resumes with takes those words as read: in
// the incident they were the summary the person was waiting for.
func TestARunQueuedAgainAtItsParkStillSaysWhatItSaid(t *testing.T) {
	for name, setup := range map[string]func(*testing.T, waitingRun){
		"final":  func(t *testing.T, a waitingRun) { a.replyMode(t, "final") },
		"events": func(t *testing.T, a waitingRun) { a.replyMode(t, "events") },
		"custom with a reply url": func(t *testing.T, a waitingRun) {
			a.channel(t, `provider = 'custom', reply_url = 'https://example.com/hook'`)
		},
		"a schedule's conversation": func(t *testing.T, a waitingRun) { a.scheduled(t) },
		"a watcher's conversation":  func(t *testing.T, a waitingRun) { a.watched(t) },
	} {
		t.Run(name, func(t *testing.T) {
			a := waitingIn(t, "member", false)
			setup(t, a)
			a.answered(t)

			said := "Here is the summary, and a draft reply for you to check."
			parked, again, replied, err := parkAndReply(t.Context(), a.store, parking{run: a.run.ID, worker: worker, why: waitsForPerson, said: said})
			if err != nil || !parked || again == nil {
				t.Fatalf("park = parked %v, queued %v, %v; want parked and queued again", parked, again, err)
			}
			if replied == 0 {
				t.Error("replied 0; want the waiting event's seq, so the reply is kicked")
			}
			got := a.events(t)
			if len(got) != 1 {
				t.Fatalf("events %+v; want one", got)
			}
			if got[0].text != said {
				t.Errorf("sent %q; want what it said, %q", got[0].text, said)
			}
			if got[0].seq != replied {
				t.Errorf("the reply is named by event %d; want the seq returned, %d", got[0].seq, replied)
			}
			if p := a.prompts(t); len(p) != 0 {
				t.Errorf("%d prompts for a run that waits for nobody", len(p))
			}
		})
	}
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

// refuseReplies makes the replies table refuse the given text, in this
// test's own database (liveSchema copies a template per test), so a reply
// can be made to fail to be written.
func (a waitingRun) refuseReplies(t *testing.T, text string) {
	t.Helper()
	a.exec(t, `ALTER TABLE replies ADD CONSTRAINT refuse_for_test CHECK (text <> '`+text+`')`)
}

// channel updates the run's channel with the given SET clause.
func (a waitingRun) channel(t *testing.T, set string) {
	t.Helper()
	a.exec(t, `UPDATE channels SET `+set+` WHERE id = (SELECT channel_id FROM sessions WHERE id = $1)`, a.run.SessionID)
}

// exec runs a statement of the test's own setup.
func (a waitingRun) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := a.raw.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// What it said that cannot be written fails the park whole: the run is not
// queued without its words, and stays as the worker held it, for the sweep
// to take over.
func TestARunWhoseWordsCannotBeWrittenIsNotQueuedWithoutThem(t *testing.T) {
	const refused = "refused"
	a := waitingIn(t, "member", false)
	a.refuseReplies(t, refused)
	a.answered(t)

	parked, again, replied, err := parkAndReply(t.Context(), a.store, parking{run: a.run.ID, worker: worker, why: waitsForPerson, said: refused})
	if err == nil {
		t.Fatal("the park succeeded though what it said could not be written")
	}
	if parked || again != nil || replied != 0 {
		t.Errorf("parked %v, queued %v, replied %d with the error; want nothing claimed of a park rolled back", parked, again, replied)
	}
	if got := a.runStatus(t, a.run.ID); got != "running" {
		t.Errorf("the run is %s; want it still running", got)
	}
	if got := a.waitingEvents(t, a.run.ID); got != 0 {
		t.Errorf("%d waiting events kept; want none", got)
	}
	var replies int
	if err := a.raw.QueryRow(t.Context(), `SELECT count(*) FROM replies WHERE run_id = $1`, a.run.ID).Scan(&replies); err != nil {
		t.Fatalf("count the replies: %v", err)
	}
	if replies != 0 {
		t.Errorf("%d replies kept; want none", replies)
	}
	if got := a.approvalStatus(t); got != "approved" {
		t.Errorf("the request is %s; want it still approved", got)
	}
}

// The executor's park names the run once in what it fails with, top-level
// or delegate, so a log line reads "parking run <id>: …" and not the id
// twice.
func TestAParkThatFailsNamesItsRunOnce(t *testing.T) {
	const refused = "refused"
	for name, child := range map[string]bool{"top-level": false, "delegate": true} {
		t.Run(name, func(t *testing.T) {
			a := waitingIn(t, "member", false)
			row := a.run
			if child {
				id := a.delegate(t)
				a.exec(t, `ALTER TABLE runs ADD CONSTRAINT refuse_for_test CHECK (output IS DISTINCT FROM '`+refused+`')`)
				var err error
				if row, err = a.store.GetRun(t.Context(), id); err != nil {
					t.Fatalf("GetRun: %v", err)
				}
			} else {
				a.refuseReplies(t, refused)
				a.answered(t)
			}
			e := &Executor{store: a.store, logger: quietLogger()}

			err := e.park(t.Context(), row, Lineage{Worker: worker}, refused, waitsForPerson)
			if err == nil {
				t.Fatal("the park succeeded though what it said could not be written")
			}
			if !strings.HasPrefix(err.Error(), "parking run "+row.ID.String()+": ") {
				t.Errorf("err %q; want it to start with the run it parks", err)
			}
			if n := strings.Count(err.Error(), row.ID.String()); n != 1 {
				t.Errorf("err %q names the run %d times; want once", err, n)
			}
		})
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

// Queued again with nothing to say, or with no conversation to say it in,
// it sends nothing: no line saying it waits, since it doesn't.
func TestARunQueuedAgainAtItsParkWithNothingToSaySendsNothing(t *testing.T) {
	const summary = "Here is the summary."
	for name, c := range map[string]struct {
		said  string
		setup func(*testing.T, waitingRun)
	}{
		"said nothing":    {"", nil},
		"said only space": {" \n ", nil},
		"answers no channel": {summary, func(t *testing.T, a waitingRun) {
			a.exec(t, `UPDATE runs SET reply_to_channel = false WHERE id = $1`, a.run.ID)
		}},
		"custom with no reply url": {summary, func(t *testing.T, a waitingRun) {
			a.channel(t, `provider = 'custom'`)
		}},
		"a conversation of no channel": {summary, func(t *testing.T, a waitingRun) {
			a.exec(t, `UPDATE sessions SET channel_id = NULL, provider_ref = NULL WHERE id = $1`, a.run.SessionID)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			a := waitingIn(t, "member", false)
			if c.setup != nil {
				c.setup(t, a)
			}
			a.answered(t)

			parked, again, replied, err := parkAndReply(t.Context(), a.store, parking{run: a.run.ID, worker: worker, why: waitsForPerson, said: c.said})
			if err != nil || !parked || again == nil {
				t.Fatalf("park = parked %v, queued %v, %v; want parked and queued again", parked, again, err)
			}
			if got := a.events(t); len(got) != 0 {
				t.Errorf("events %+v; want none", got)
			}
			if replied != 0 {
				t.Errorf("replied %d; want 0, nothing to kick", replied)
			}
		})
	}
}

// A delegate parks with what it said as its report and is never queued: its
// parent reads those words, so the executor's park sends nothing, kicks
// nothing and enqueues nothing, even with every request of the tree
// answered. One that said nothing keeps no output.
func TestADelegateParkedWithEverythingAnsweredSendsNothing(t *testing.T) {
	for name, said := range map[string]string{"said": "The disk is full of logs.", "said nothing": ""} {
		t.Run(name, func(t *testing.T) {
			a := waitingIn(t, "member", false)
			child := a.delegate(t)
			row, err := a.store.GetRun(t.Context(), child)
			if err != nil {
				t.Fatalf("GetRun: %v", err)
			}
			a.answered(t)
			k := &stepKicks{}
			var enqueued []uuid.UUID
			e := &Executor{
				store: a.store, logger: quietLogger(), kickEvent: k.kick,
				enqueue: func(id uuid.UUID, _ int32) error { enqueued = append(enqueued, id); return nil },
			}

			if err := e.park(t.Context(), row, Lineage{Worker: worker}, said, waitsForPerson); err != nil {
				t.Fatalf("park: %v", err)
			}
			if got := a.runStatus(t, child); got != "waiting" {
				t.Errorf("the delegate is %s; want waiting for its parent", got)
			}
			out := a.output(t, child)
			switch {
			case said == "" && out != nil:
				t.Errorf("the delegate's output %q; want none, it said nothing", *out)
			case said != "" && (out == nil || *out != said):
				t.Errorf("the delegate's output %v; want what it said, for its parent", out)
			}
			var replies int
			if err := a.raw.QueryRow(t.Context(), `SELECT count(*) FROM replies WHERE run_id = $1`, child).Scan(&replies); err != nil {
				t.Fatalf("count the replies: %v", err)
			}
			if replies != 0 {
				t.Errorf("%d replies for a delegate; want none", replies)
			}
			if len(k.seqs) != 0 || len(enqueued) != 0 {
				t.Errorf("kicked %v, enqueued %v; want neither for a delegate", k.seqs, enqueued)
			}
		})
	}
}

// A delegate no longer its worker's to park is left as it is, waiting event
// and all: another worker took it, it was cancelled while held, or it is no
// delegate at all.
func TestADelegateNoLongerItsWorkersToParkIsLeftAsItIs(t *testing.T) {
	for name, c := range map[string]struct {
		worker string
		root   bool
		setup  func(*testing.T, waitingRun, uuid.UUID)
	}{
		"another worker holds it": {worker: "someone-else"},
		"cancelled while held": {worker: worker, setup: func(t *testing.T, a waitingRun, id uuid.UUID) {
			a.exec(t, `UPDATE runs SET status = 'cancelled', finished_at = now() WHERE id = $1`, id)
		}},
		"a top-level run": {worker: worker, root: true},
	} {
		t.Run(name, func(t *testing.T) {
			a := waitingIn(t, "member", false)
			id := a.run.ID
			if !c.root {
				id = a.delegate(t)
			}
			if c.setup != nil {
				c.setup(t, a, id)
			}
			before := a.runStatus(t, id)

			if err := parkChild(t.Context(), a.store, parking{run: id, worker: c.worker, why: waitsForPerson, said: "Done looking."}); err != nil {
				t.Fatalf("park: %v", err)
			}
			if got := a.runStatus(t, id); got != before {
				t.Errorf("the run is %s; want it left %s", got, before)
			}
			if got := a.waitingEvents(t, id); got != 0 {
				t.Errorf("%d waiting events kept; want none", got)
			}
		})
	}
}

// A park that no longer finds the run its worker's to park sends nothing of
// what it said: another worker took it, or it was cancelled while this one
// still held it. Whoever holds it now decides what is said.
func TestARunNoLongerItsWorkersToParkSaysNothing(t *testing.T) {
	for name, c := range map[string]struct {
		worker string
		setup  func(*testing.T, waitingRun)
	}{
		"another worker holds it": {worker: "someone-else"},
		"cancelled while held": {worker: worker, setup: func(t *testing.T, a waitingRun) {
			a.exec(t, `UPDATE runs SET status = 'cancelled', finished_at = now() WHERE id = $1`, a.run.ID)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			a := waitingIn(t, "member", false)
			a.answered(t)
			if c.setup != nil {
				c.setup(t, a)
			}
			before := a.runStatus(t, a.run.ID)

			parked, again, replied, err := parkAndReply(t.Context(), a.store, parking{run: a.run.ID, worker: c.worker, why: waitsForPerson, said: "Here is the summary."})
			if err != nil || parked || again != nil || replied != 0 {
				t.Fatalf("park = parked %v, queued %v, replied %d, %v; want nothing", parked, again, replied, err)
			}
			if got := a.events(t); len(got) != 0 {
				t.Errorf("events %+v; want none", got)
			}
			if got := a.waitingEvents(t, a.run.ID); got != 0 {
				t.Errorf("%d waiting events kept; want none, the park rolled back", got)
			}
			if got := a.runStatus(t, a.run.ID); got != before {
				t.Errorf("the run is %s; want it left %s", got, before)
			}
		})
	}
}

// The executor's park sends what a run queued again at once said right
// away, kicked by its waiting event, and hands the run back to the workers;
// a kick that fails leaves the reply to the sweep and still enqueues it.
func TestAParkQueuedAgainKicksWhatItSaidAndEnqueuesTheRun(t *testing.T) {
	for name, kickErr := range map[string]error{"kicked": nil, "kick fails": errors.New("queue down")} {
		t.Run(name, func(t *testing.T) {
			a := waitingIn(t, "member", false)
			a.answered(t)
			k := &stepKicks{err: kickErr}
			var enqueued []uuid.UUID
			e := &Executor{
				store: a.store, logger: quietLogger(), kickEvent: k.kick,
				enqueue: func(id uuid.UUID, _ int32) error { enqueued = append(enqueued, id); return nil },
			}

			if err := e.park(t.Context(), a.run, Lineage{Worker: worker}, "Here is the summary.", waitsForPerson); err != nil {
				t.Fatalf("park: %v", err)
			}

			got := a.events(t)
			if len(got) != 1 {
				t.Fatalf("events %+v; want one", got)
			}
			k.mu.Lock()
			defer k.mu.Unlock()
			if len(k.seqs) != 1 || k.seqs[0] != got[0].seq {
				t.Errorf("kicked %v; want the waiting event %d once", k.seqs, got[0].seq)
			}
			if len(enqueued) != 1 || enqueued[0] != a.run.ID {
				t.Errorf("enqueued %v; want the run once", enqueued)
			}
		})
	}
}

// The final answer is still the run's one answer: a prompt does not take its
// place, and a run that asks twice asks twice.
func TestAPromptIsNotTheRunsAnswer(t *testing.T) {
	a := waitingIn(t, "member", false)
	first := a.park(t, "OK to open it?")
	a.exec(t, `
		UPDATE runs SET status = 'running', worker = $2, heartbeat_at = now(), waiting_since = NULL WHERE id = $1`,
		a.run.ID, worker)
	second := a.park(t, "Still waiting on that OK.")
	if second == 0 || second == first {
		t.Fatalf("the second park replied %d after %d; want a prompt of its own", second, first)
	}
	if got := a.prompts(t); len(got) != 2 {
		t.Fatalf("%d prompts, want 2", len(got))
	}
	a.exec(t, `
		INSERT INTO replies (team_id, run_id, session_id, channel_id, kind, text)
		SELECT r.team_id, r.id, r.session_id, s.channel_id, 'answer', 'Done.'
		FROM runs r JOIN sessions s ON s.id = r.session_id WHERE r.id = $1`, a.run.ID)
}

// A prompt is sent as soon as the park commits, kicked by its waiting event
// as a step is: kicked by the run, it would take the run's own kick, and the
// answer that follows would wait for the sweep.
func TestAParkKicksItsPromptByItsWaitingEvent(t *testing.T) {
	a := waitingIn(t, "member", false)
	k := &stepKicks{}
	e := &Executor{store: a.store, logger: quietLogger(), kickEvent: k.kick}

	if err := e.park(t.Context(), a.run, Lineage{Worker: worker}, "OK to open the issue?", waitsForPerson); err != nil {
		t.Fatalf("park: %v", err)
	}

	p := a.prompts(t)
	if len(p) != 1 || p[0].seq == nil {
		t.Fatalf("prompts %+v", p)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.seqs) != 1 || k.seqs[0] != *p[0].seq {
		t.Errorf("kicked %v, want the waiting event %d", k.seqs, *p[0].seq)
	}
}
