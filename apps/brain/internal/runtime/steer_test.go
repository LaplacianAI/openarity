package runtime

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

const darker = "Asha: use the darker theme"

// onTheDashboard puts the fixture's run on the team's dashboard, answering
// its person, so its tree holds reply.
func (f *execFixture) onTheDashboard(t *testing.T) (session, channel uuid.UUID) {
	t.Helper()
	f.mustScan(t, `SELECT session_id FROM runs WHERE id = $1`, []any{f.run}, &session)
	f.mustScan(t, `SELECT id FROM channels WHERE team_id = $1 AND provider = 'dashboard'`, []any{f.team}, &channel)
	f.mustExec(t, `UPDATE sessions SET channel_id = $1, provider_ref = 'dash-1' WHERE id = $2`, channel, session)
	f.answersAChannel(t)
	return session, channel
}

// written is a message the person wrote into the run's session as it works,
// waiting for a run to read it.
func (f *execFixture) written(t *testing.T, session, channel uuid.UUID, text string) uuid.UUID {
	t.Helper()
	var user, id uuid.UUID
	f.mustScan(t, `INSERT INTO users (issuer, subject) VALUES ('dev', $1) RETURNING id`, []any{uuid.NewString()}, &user)
	f.mustScan(t, `INSERT INTO messages (channel_id, session_id, user_id, external_id, text, asks)
		VALUES ($1, $2, $3, $4, $5, true) RETURNING id`, []any{channel, session, user, uuid.NewString(), text}, &id)
	return id
}

// steerOnceAChildWorks writes text into the session once the run has a
// child, steered as the inbox steers it: to the run of the tree at work.
func (f *execFixture) steerOnceAChildWorks(t *testing.T, session, channel uuid.UUID, text string) (message chan uuid.UUID) {
	t.Helper()
	message = make(chan uuid.UUID, 1)
	go func() {
		defer close(message)
		for range 400 {
			var n int
			_ = f.raw.QueryRow(context.Background(), `SELECT count(*) FROM runs WHERE parent_run_id = $1 AND status = 'running'`, f.run).Scan(&n)
			if n > 0 {
				id := f.written(t, session, channel, text)
				run, err := f.store.WorkingRun(context.Background(), f.run)
				if errors.Is(err, pgx.ErrNoRows) {
					run = f.run
				}
				_ = f.store.AddSteer(context.Background(), db.AddSteerParams{RunID: run, Text: text})
				message <- id
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	return message
}

// A message written while a delegate works reaches the delegate at its next
// step, which reads it, rather than its root after the delegate returns.
func TestAMessageReachesTheDelegateAtWork(t *testing.T) {
	f := newExecFixture(t, nil)
	f.teamLead(t)
	slow := callTool("c2", GraphToolName, `{"query":"themes"}`)
	slow.delay = time.Second
	f.model = newScripted(callTool("c1", DelegateToolName, delegateArgs), slow, answer("Rendered dark.", 1, 1), answer("Done.", 1, 1))
	f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) { return f.model, nil },
		agent.Endpoint{BaseURL: "http://model.test"})
	f.exec.builder.WithReplies(f.store)
	session, channel := f.onTheDashboard(t)
	written := f.steerOnceAChildWorks(t, session, channel, darker)

	f.mustExecute(t)

	message := <-written
	children := f.children(t, f.run)
	if len(children) != 1 {
		t.Fatalf("%d children, want 1", len(children))
	}
	reqs := f.model.requests()
	if len(reqs) != 4 {
		t.Fatalf("the model was asked %d times", len(reqs))
	}
	if !strings.Contains(textOf(reqs[2].Messages), "The user sent this while you were working:\n"+darker) {
		t.Errorf("the delegate's next request reads %q; want the message", textOf(reqs[2].Messages))
	}
	if !strings.Contains(requestSystem(reqs[1]), delegateSteers) {
		t.Error("the delegate was not told how its person's messages reach it")
	}
	if strings.Contains(textOf(reqs[3].Messages), darker) {
		t.Error("the root read the message too")
	}
	var by *uuid.UUID
	f.mustScan(t, `SELECT consumed_by FROM messages WHERE id = $1`, []any{message}, &by)
	if by == nil || *by != children[0].ID {
		t.Errorf("the message was read by %v, want the delegate %s", by, children[0].ID)
	}
}

// A delegate that ends without reading a message steered to it hands it to
// its parent, in the same transaction as its finish: the parent's loop reads
// it next.
func TestAMessageADelegateNeverReadGoesToItsParent(t *testing.T) {
	f := newExecFixture(t, newScripted())
	f.resumes(t, []agent.Message{userSaid(runInput)})
	child := f.orphan(t, f.run, f.agent, "call_1", 0)
	if err := f.store.AddSteer(t.Context(), db.AddSteerParams{RunID: child.ID, Text: darker}); err != nil {
		t.Fatal(err)
	}

	rendered := "Rendered."
	n, _, err := f.store.FinishRunWithEvent(t.Context(),
		db.FinishRunParams{ID: child.ID, Worker: "w-dead", Status: "succeeded", Output: &rendered},
		db.AppendRunEventParams{RunID: child.ID, Kind: "finished", Payload: []byte(`{"status":"succeeded"}`), Worker: "w-dead"})
	if err != nil || n != 1 {
		t.Fatalf("FinishRunWithEvent = %d, %v", n, err)
	}

	if got, _ := f.sessions.TakeSteers(t.Context(), child.ID.String()); len(got) != 0 {
		t.Errorf("the ended delegate still holds %q", got)
	}
	got, err := f.sessions.TakeSteers(t.Context(), transcriptOf(f.row(t)))
	if err != nil || len(got) != 1 || got[0] != darker {
		t.Errorf("the parent's steers = %q, %v; want the message", got, err)
	}
}

// The run at work is the deepest running one; with none, the root is.
func TestTheRunAtWorkIsTheDeepestRunning(t *testing.T) {
	f := newExecFixture(t, newScripted())
	f.mustExec(t, `UPDATE runs SET status = 'running', worker = 'w', heartbeat_at = now() WHERE id = $1`, f.run)
	if _, err := f.store.WorkingRun(t.Context(), f.run); !errors.Is(err, pgx.ErrNoRows) && err != nil {
		t.Fatal(err)
	}
	child := f.orphan(t, f.run, f.agent, "call_1", 0)
	grandchild := f.orphan(t, child.ID, f.agent, "call_2", 0)
	if got, err := f.store.WorkingRun(t.Context(), f.run); err != nil || got != grandchild.ID {
		t.Errorf("WorkingRun = %v, %v; want the grandchild", got, err)
	}
	f.mustExec(t, `UPDATE runs SET status = 'succeeded', finished_at = now() WHERE id = $1`, grandchild.ID)
	if got, err := f.store.WorkingRun(t.Context(), f.run); err != nil || got != child.ID {
		t.Errorf("WorkingRun = %v, %v; want the child once the grandchild ended", got, err)
	}
	f.mustExec(t, `UPDATE runs SET status = 'waiting', worker = NULL, heartbeat_at = NULL, waiting_since = now() WHERE id = $1`, child.ID)
	if got, err := f.store.WorkingRun(t.Context(), f.run); err != nil || got != f.run {
		t.Errorf("WorkingRun = %v, %v; want the root when no delegate runs", got, err)
	}
}

// Each message the tree read while it worked makes room for its answer, so
// a tree that said all it may still answers a person who asks; the message
// that started it does not.
func TestEachMessageReadMakesRoomForItsAnswer(t *testing.T) {
	f := newExecFixture(t, newScripted())
	session, channel := f.onTheDashboard(t)
	for i := range repliesPerTree {
		f.mustExec(t, `INSERT INTO run_events (run_id, seq, kind, payload) VALUES ($1, $2, 'said', '{}')`, f.run, i+1)
	}
	count := func() int64 {
		n, err := f.store.CountSaidInTree(t.Context(), f.run)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(); n != repliesPerTree {
		t.Fatalf("counted %d, want %d", n, repliesPerTree)
	}
	started := f.written(t, session, channel, "render the episodes")
	f.mustExec(t, `UPDATE runs SET message_id = $1 WHERE id = $2`, started, f.run)
	f.mustExec(t, `UPDATE messages SET consumed_by = $1 WHERE id = $2`, f.run, started)
	if n := count(); n != repliesPerTree {
		t.Errorf("counted %d after the starting message, want it to make no room", n)
	}
	asked := f.written(t, session, channel, "status?")
	f.mustExec(t, `UPDATE messages SET consumed_by = $1 WHERE id = $2`, f.run, asked)
	if n := count(); n != repliesPerTree-1 {
		t.Errorf("counted %d after a message read, want room for its answer", n)
	}
}

// requestSystem is a request's system prompt, its blocks joined.
func requestSystem(r agent.Request) string {
	var parts []string
	for _, c := range r.System {
		parts = append(parts, c.Text)
	}
	return strings.Join(parts, "\n")
}
