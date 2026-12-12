package runtime

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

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

// steerOnceAChildWorks writes text into the session once the run has a
// child, steered as the inbox steers it (SteerTree). It sends the message's
// id, or uuid.Nil with the error reported, and never calls t.Fatal off the
// test's goroutine.
func (f *execFixture) steerOnceAChildWorks(t *testing.T, session, channel uuid.UUID, text string) <-chan uuid.UUID {
	t.Helper()
	ctx := t.Context()
	message := make(chan uuid.UUID, 1)
	go func() {
		message <- func() uuid.UUID {
			for range 400 {
				var n int
				if err := f.raw.QueryRow(ctx, `SELECT count(*) FROM runs WHERE parent_run_id = $1 AND status = 'running'`,
					f.run).Scan(&n); err != nil {
					t.Errorf("count the children: %v", err)
					return uuid.Nil
				}
				if n == 0 {
					time.Sleep(5 * time.Millisecond)
					continue
				}
				var user, id uuid.UUID
				if err := f.raw.QueryRow(ctx, `INSERT INTO users (issuer, subject) VALUES ('dev', $1) RETURNING id`,
					uuid.NewString()).Scan(&user); err != nil {
					t.Errorf("insert the writer: %v", err)
					return uuid.Nil
				}
				if err := f.raw.QueryRow(ctx, `INSERT INTO messages (channel_id, session_id, user_id, external_id, text, asks)
					VALUES ($1, $2, $3, $4, $5, true) RETURNING id`, channel, session, user, uuid.NewString(), text).Scan(&id); err != nil {
					t.Errorf("insert the message: %v", err)
					return uuid.Nil
				}
				if _, err := f.store.SteerTree(ctx, db.SteerTreeParams{RootID: f.run, Text: text}); err != nil {
					t.Errorf("SteerTree: %v", err)
					return uuid.Nil
				}
				return id
			}
			t.Error("no child started")
			return uuid.Nil
		}()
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
	if message == uuid.Nil {
		t.FailNow()
	}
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

// requestSystem is a request's system prompt, its blocks joined.
func requestSystem(r agent.Request) string {
	var parts []string
	for _, c := range r.System {
		parts = append(parts, c.Text)
	}
	return strings.Join(parts, "\n")
}
