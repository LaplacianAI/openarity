package triggers

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// inDM is a schedule of the maker's answering in their Slack direct
// conversation, where they last wrote an hour ago, and that conversation.
func inDM(t *testing.T, c *chats, name string) (ScheduleView, uuid.UUID) {
	t.Helper()
	c.clock = time.Now().Truncate(time.Second)
	dm := c.session(t, c.slack, "D0MAKERDM", "direct", &c.maker, c.clock.Add(-time.Hour))
	in := hourly(name)
	in.Target = Target{Kind: TargetChat, SessionID: dm}
	return c.make(t, in), dm
}

// fire fires what is due at the world's clock.
func (w *world) fire(t *testing.T) {
	t.Helper()
	if _, err := w.firer.FireDue(t.Context(), 100, time.Minute); err != nil {
		t.Fatalf("FireDue: %v", err)
	}
}

// personRun is a run of agentName, or of the hub for "", answering the
// person and at work in the conversation, on the transcript the gateway
// gives it there.
func (c *chats) personRun(t *testing.T, session uuid.UUID, agentName string) uuid.UUID {
	t.Helper()
	var agent *uuid.UUID
	if agentName != "" {
		c.exec(t, `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
			SELECT $1, $2, 'test/model', 1024, 'react', 5
			WHERE NOT EXISTS (SELECT 1 FROM agents WHERE team_id = $1 AND name = $2)`, c.team, agentName)
		var id uuid.UUID
		c.scan(t, &id, `SELECT id FROM agents WHERE team_id = $1 AND name = $2`, c.team, agentName)
		agent = &id
	}
	var run uuid.UUID
	c.scan(t, &run, `INSERT INTO runs (id, team_id, session_id, root_run_id, agent_id, agent_name, user_id, input,
		token_budget, hub, transcript, reply_to_channel, status)
		SELECT x.id, $1, $2, x.id, $3, coalesce($4, 'orchestrator'), $5, 'start on it', 10000, $3::uuid IS NULL,
		       agent_transcript($2, $3, $3::uuid IS NULL, false), true, 'queued'
		FROM (SELECT gen_random_uuid() AS id) x RETURNING id`, c.team, session, agent, nullIf(agentName), c.maker)
	return run
}

func nullIf(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// The staging case: a schedule posts in a person's DM, they reply, and the
// run answering them reads what it posted, because both are one
// conversation and one transcript.
func TestAReplyToAScheduledPostCatchesUpOnIt(t *testing.T) {
	c := newChats(t)
	v, dm := inDM(t, c, "plan")
	c.clock = *v.NextFireAt
	c.fire(t)
	run := c.onlyRun(t, v.ID)
	c.finish(t, run, "succeeded", "Today: take issue #297, the flaky upload test.")

	// The post is in the DM's conversation, where history and every other
	// agent's catch-up read it.
	var said string
	c.scan(t, &said, `SELECT coalesce(string_agg(text, ' | '), '') FROM posts WHERE session_id = $1`, dm)
	if !strings.Contains(said, "#297") {
		t.Errorf("posts in the DM %q, want the schedule's answer", said)
	}
	// The person's reply starts a run of the hub, the schedule's agent, in
	// the DM: on the fire's own transcript, so it carries on from the answer
	// it gave rather than reading it as someone else's.
	var reply uuid.UUID
	c.scan(t, &reply, `INSERT INTO runs (id, team_id, session_id, root_run_id, agent_name, user_id, input,
		token_budget, hub, transcript, reply_to_channel)
		SELECT x.id, $1, $2, x.id, 'orchestrator', $3, 'Start code for this', 10000, true,
		       agent_transcript($2, NULL, true, false), true
		FROM (SELECT gen_random_uuid() AS id) x RETURNING id`, c.team, dm, c.maker)
	var same bool
	c.scan(t, &same, `SELECT a.transcript = b.transcript FROM runs a, runs b WHERE a.id = $1 AND b.id = $2`, run, reply)
	if !same {
		t.Errorf("the reply's run is on another transcript than the fire's")
	}
}

// A chat whose agent is at work there holds the fire within its grace, with
// nothing recorded, then starts it late once the agent is done.
func TestABusyChatHoldsAFireWithinItsGraceThenStartsItLate(t *testing.T) {
	c := newChats(t)
	v, dm := inDM(t, c, "plan")
	busy := c.personRun(t, dm, "")
	c.clock = *v.NextFireAt
	c.fire(t)
	if got := c.fires(t, v.ID); len(got) != 0 || c.runs.count() != 0 {
		t.Fatalf("fires %v and %d runs while the chat is busy, want the fire held", got, c.runs.count())
	}
	var retry *time.Time
	c.scan(t, &retry, `SELECT retry_at FROM schedules WHERE id = $1`, v.ID)
	if retry == nil || !retry.Equal(c.clock.Add(retryAfter)) {
		t.Errorf("retry at %v, want a minute on", retry)
	}

	c.finish(t, busy, "succeeded", "On it.")
	c.clock = c.clock.Add(5 * time.Minute)
	c.fire(t)
	if got := c.fires(t, v.ID); got["late"] != 1 {
		t.Errorf("fires %v, want it started late", got)
	}
	var session uuid.UUID
	c.scan(t, &session, `SELECT session_id FROM runs WHERE id = $1`, c.onlyRun(t, v.ID))
	if session != dm {
		t.Errorf("the late run is in %s, want the DM's conversation", session)
	}
}

// A chat still busy past the fire's grace is skipped, as the last run's
// conversation always was, and the next time is due as usual.
func TestABusyChatPastItsGraceSkipsTheFire(t *testing.T) {
	c := newChats(t)
	v, dm := inDM(t, c, "plan")
	c.personRun(t, dm, "")
	due := *v.NextFireAt
	c.clock = due.Add(29 * time.Minute) // an hourly schedule's grace is 30 minutes
	c.exec(t, `UPDATE schedules SET retry_at = NULL WHERE id = $1`, v.ID)
	c.fire(t)
	if got := c.fires(t, v.ID); got["skipped_busy"] != 1 || c.runs.count() != 0 {
		t.Errorf("fires %v and %d runs past the grace, want one skipped_busy and no run", got, c.runs.count())
	}
	var next time.Time
	c.scan(t, &next, `SELECT next_fire_at FROM schedules WHERE id = $1`, v.ID)
	if !next.Equal(due.Add(time.Hour)) {
		t.Errorf("next fire %v, want the next hour", next)
	}
}

// Another agent at work in the chat is not busy for the schedule: each agent
// writes its own transcript there.
func TestAnotherAgentAtWorkInTheChatDoesNotHoldTheFire(t *testing.T) {
	c := newChats(t)
	v, dm := inDM(t, c, "plan")
	c.personRun(t, dm, "scout")
	c.clock = *v.NextFireAt
	c.fire(t)
	if got := c.fires(t, v.ID); got["started"] != 1 {
		t.Errorf("fires %v, want it started beside the other agent", got)
	}
}

// A chat's conversation held by another transaction (a message being
// delivered) holds the fire without waiting on it.
func TestAChatHeldByADeliveryHoldsTheFireWithoutWaiting(t *testing.T) {
	c := newChats(t)
	v, dm := inDM(t, c, "plan")
	conn, err := pgx.Connect(t.Context(), c.raw.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.WithoutCancel(t.Context())) })
	tx, err := conn.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), `SELECT id FROM sessions WHERE id = $1 FOR UPDATE`, dm); err != nil {
		t.Fatal(err)
	}
	c.clock = *v.NextFireAt
	if err := within(t, func() error { _, err := c.firer.FireDue(t.Context(), 100, time.Minute); return err }); err != nil {
		t.Fatal(err)
	}
	if got := c.fires(t, v.ID); len(got) != 0 || c.runs.count() != 0 {
		t.Errorf("fires %v and %d runs while the chat is held, want the fire held", got, c.runs.count())
	}
	_ = tx.Rollback(t.Context())
	c.exec(t, `UPDATE schedules SET retry_at = NULL WHERE id = $1`, v.ID)
	c.fire(t)
	if c.runs.count() != 1 {
		t.Errorf("%d runs once the chat is let go, want 1", c.runs.count())
	}
}

// A chat nobody has an open conversation in (closed since) is opened as a
// message would open it, and a message arriving after finds that one.
func TestAFireOpensItsChatsConversationAsAMessageWould(t *testing.T) {
	c := newChats(t)
	v, dm := inDM(t, c, "plan")
	c.exec(t, `UPDATE sessions SET status = 'closed' WHERE id = $1`, dm)
	c.clock = *v.NextFireAt
	c.fire(t)
	var session uuid.UUID
	c.scan(t, &session, `SELECT session_id FROM runs WHERE id = $1`, c.onlyRun(t, v.ID))
	if session == dm {
		t.Fatal("the fire ran in the closed conversation")
	}
	found, err := c.store.EnsureSession(t.Context(), db.EnsureSessionParams{
		TeamID: c.team, ChannelID: c.slack, ProviderRef: "D0MAKERDM", Kind: "direct", UserID: &c.maker,
	})
	if err != nil || found.ID != session {
		t.Errorf("a message found %v, %v; want the conversation the fire opened (%s)", found.ID, err, session)
	}
	var kind string
	var user *uuid.UUID
	c.scan(t, &kind, `SELECT kind FROM sessions WHERE id = $1`, session)
	c.scan(t, &user, `SELECT user_id FROM sessions WHERE id = $1`, session)
	if kind != "direct" || user == nil || *user != c.maker {
		t.Errorf("opened as %s with %v, want the maker's direct conversation", kind, user)
	}
}

// One on the dashboard keeps its own conversation, as before.
func TestAScheduleOnTheDashboardKeepsItsOwnConversation(t *testing.T) {
	c := newChats(t)
	v := c.make(t, hourly("own"))
	c.clock = *v.NextFireAt
	c.fire(t)
	var own, session uuid.UUID
	c.scan(t, &own, `SELECT id FROM sessions WHERE schedule_id = $1`, v.ID)
	c.scan(t, &session, `SELECT session_id FROM runs WHERE id = $1`, c.onlyRun(t, v.ID))
	if session != own || v.SessionID != own || v.EarlierSessionID != nil {
		t.Errorf("run in %s, view %s earlier %v; want its own %s", session, v.SessionID, v.EarlierSessionID, own)
	}
}

// A schedule made before its runs moved keeps its earlier runs where they
// are, named on its view as its earlier conversation.
func TestEarlierRunsStayInTheSchedulesOwnConversation(t *testing.T) {
	c := newChats(t)
	v, dm := inDM(t, c, "plan")
	var own uuid.UUID
	c.scan(t, &own, `SELECT id FROM sessions WHERE schedule_id = $1`, v.ID)
	c.exec(t, `INSERT INTO runs (id, team_id, session_id, root_run_id, agent_name, user_id, input, token_budget, hub, status, finished_at)
		SELECT x.id, $1, $2, x.id, 'orchestrator', $3, 'old', 1000, true, 'succeeded', now() FROM (SELECT gen_random_uuid() AS id) x`,
		c.team, own, c.maker)
	got, err := c.service.Schedule(t.Context(), c.who(), Ref{ID: v.ID})
	if err != nil {
		t.Fatal(err)
	}
	if got.SessionID != dm || got.EarlierSessionID == nil || *got.EarlierSessionID != own {
		t.Errorf("view %s earlier %v, want the DM %s and its own %s", got.SessionID, got.EarlierSessionID, dm, own)
	}
}

// A watcher's change in a busy chat is held, as its own conversation's was,
// and runs in the chat once its agent is done.
func TestAWatchersChangeInABusyChatIsHeldThenRunThere(t *testing.T) {
	w := newWatching(t)
	c := &chats{world: w.world, plat: &platform{}}
	w.scan(t, &c.slack, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'Acme Slack') RETURNING id`, w.team)
	w.service.WithChats(c.plat)
	dm := c.session(t, c.slack, "D0MAKERDM", "direct", &w.maker, time.Now().Add(-time.Hour))
	w.clock = time.Now().Truncate(time.Second)
	w.site.set("/price", pricePage("$10"))
	none := time.Duration(0)
	v := w.watcher(t, WatcherInput{
		Name: "price", Objective: "Price moves.", Source: SourceWebPage, URL: w.site.url("/price"),
		Selector: ".price", Every: time.Hour, Cooldown: &none, Target: Target{Kind: TargetChat, SessionID: dm},
	})
	w.look(t, 0)
	busy := c.personRun(t, dm, "")
	w.site.set("/price", pricePage("$12"))
	w.look(t, time.Hour)
	if got := w.checks(t, v.ID); got[len(got)-1] != "held" || w.runs.count() != 0 {
		t.Fatalf("checks %v, want the change held while the chat is busy", got)
	}
	w.finish(t, busy, "succeeded", "Done.")
	w.look(t, time.Hour)
	run, _ := w.lastRun(t, v.ID)
	var session uuid.UUID
	w.scan(t, &session, `SELECT session_id FROM runs WHERE id = $1`, run)
	if session != dm {
		t.Errorf("the change ran in %s, want the chat's conversation", session)
	}
}

// What started a run is named on it, and a run a person started in the
// same chat is not a fired one.
func TestARunNamesTheScheduleThatStartedIt(t *testing.T) {
	c := newChats(t)
	v, dm := inDM(t, c, "plan")
	c.clock = *v.NextFireAt
	c.fire(t)
	run := c.onlyRun(t, v.ID)
	person := c.personRun(t, dm, "scout")
	found, err := c.store.RunTriggers(t.Context(), []uuid.UUID{run, person})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].RunID != run || found[0].Kind != "schedule" || found[0].ID != v.ID || found[0].Name != "plan" {
		t.Errorf("triggers %+v, want only the fire's, named plan", found)
	}
	for id, want := range map[uuid.UUID]bool{run: true, person: false} {
		if got, err := c.store.RunFired(t.Context(), id); err != nil || got != want {
			t.Errorf("RunFired(%s) = %v, %v; want %v", id, got, err, want)
		}
	}
}

// A run a schedule started in a chat makes no schedules of its own, though
// it shares the chat's conversation; a person's run there still may.
func TestAFiredRunInAChatProposesNoMoreButThePersonsRunMay(t *testing.T) {
	c := newChats(t)
	v, dm := inDM(t, c, "plan")
	c.clock = *v.NextFireAt
	c.fire(t)
	fired := c.onlyRun(t, v.ID)
	_, why, err := c.service.Tools(t.Context(), c.runOf(Origin{Run: fired, Session: dm}))
	if err != nil || !strings.Contains(why, "a schedule or watcher started") {
		t.Errorf("a fired run in the chat: %q, %v; want it refused the tools", why, err)
	}
	c.finish(t, fired, "succeeded", "Done.")
	person := c.personRun(t, dm, "")
	if _, why, err := c.service.Tools(t.Context(), c.runOf(Origin{Run: person, Session: dm})); err != nil ||
		strings.Contains(why, "a schedule or watcher started") {
		t.Errorf("the person's run in the chat: %q, %v; want it not refused as a fired one", why, err)
	}
}

// What a fired run in a chat asks its maker is answered by their next
// message there, as when it ran in its own conversation, and its memory is
// nobody's own.
func TestAFiredRunInAChatAsksItsMakerAndKeepsNoMemoryOfTheirs(t *testing.T) {
	c := newChats(t)
	v, dm := inDM(t, c, "plan")
	c.clock = *v.NextFireAt
	c.fire(t)
	fired := c.onlyRun(t, v.ID)
	c.exec(t, `UPDATE runs SET status = 'running', worker = 'w', heartbeat_at = now() WHERE id = $1`, fired)
	c.exec(t, `INSERT INTO questions (team_id, run_id, root_run_id, session_id, call_id, question, expires_at)
		VALUES ($1, $2, $2, $3, 'c1', 'Publish it?', now() + interval '1 hour')`, c.team, fired, dm)
	got, err := c.store.PendingAutomationQuestion(t.Context(), db.PendingAutomationQuestionParams{
		ChannelID: c.slack, ProviderRef: "D0MAKERDM", UserID: c.maker,
	})
	if err != nil || got.RunID != fired {
		t.Errorf("the maker's next message answers %v, %v; want the fired run's question", got.RunID, err)
	}
	for id, want := range map[*uuid.UUID]bool{&fired: true, nil: false} {
		sess, err := c.store.GetMemorySession(t.Context(), db.GetMemorySessionParams{TeamID: c.team, ID: dm, RunID: id})
		if err != nil || sess.Automated != want {
			t.Errorf("the DM read for run %v: automated %v, %v; want %v", id, sess.Automated, err, want)
		}
	}
}
