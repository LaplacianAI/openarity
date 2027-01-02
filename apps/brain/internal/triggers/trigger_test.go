package triggers

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/testhttp"
	"github.com/LaplacianAI/openarity/apps/brain/internal/triggers/when"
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

// personRun is a run of the agent named, made when the team has none of that
// name, answering the person and at work in the conversation, on the
// transcript the gateway gives it there.
func (c *chats) personRun(t *testing.T, session uuid.UUID, agentName string) uuid.UUID {
	t.Helper()
	c.exec(t, `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		SELECT $1, $2, 'test/model', 1024, 'react', 5
		WHERE NOT EXISTS (SELECT 1 FROM agents WHERE team_id = $1 AND name = $2)`, c.team, agentName)
	var run uuid.UUID
	c.scan(t, &run, `INSERT INTO runs (id, team_id, session_id, root_run_id, agent_id, agent_name, user_id, input,
		token_budget, transcript, reply_to_channel, status)
		SELECT x.id, $1, $2, x.id, a.id, a.name, $4, 'start on it', 10000,
		       agent_transcript($2, a.id, false, false), true, 'queued'
		FROM (SELECT gen_random_uuid() AS id) x, agents a WHERE a.team_id = $1 AND a.name = $3 RETURNING id`,
		c.team, session, agentName, c.maker)
	return run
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
	// The person's reply starts a run of the schedule's agent, in
	// the DM: on the fire's own transcript, so it carries on from the answer
	// it gave rather than reading it as someone else's.
	reply := c.personRun(t, dm, "quill")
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
	busy := c.personRun(t, dm, "quill")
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

// An agent at work there for people who may use more or less than the
// schedule's maker holds nothing up: the fire's work is on another transcript.
func TestWorkForOtherAccessDoesNotHoldAFire(t *testing.T) {
	c := newChats(t)
	v, dm := inDM(t, c, "plan")
	c.personRun(t, dm, "quill") // on the full transcript
	c.exec(t, `UPDATE agents SET workspace = true WHERE team_id = $1 AND name = 'quill'`, c.team)
	c.exec(t, `INSERT INTO team_settings (team_id, sandbox_provider, sandbox_secret_id) VALUES ($1, 'e2b', gen_random_uuid())
		ON CONFLICT (team_id) DO UPDATE SET sandbox_provider = EXCLUDED.sandbox_provider, sandbox_secret_id = EXCLUDED.sandbox_secret_id`, c.team)
	c.clock = *v.NextFireAt
	c.fire(t)
	if n := c.runs.count(); n != 0 {
		t.Fatalf("%d runs started beside work for the same access", n)
	}
	var held bool
	if c.scan(t, &held, `SELECT retry_at IS NOT NULL AND consecutive_failures = 0 FROM schedules WHERE id = $1`, v.ID); !held {
		t.Error("the fire was not held, as it is for work of the same access")
	}
	c.exec(t, `UPDATE team_members SET role = 'guest' WHERE team_id = $1 AND user_id = $2`, c.team, c.maker)
	c.clock = c.clock.Add(retryAfter)
	c.fire(t)
	var key string
	c.scan(t, &key, `SELECT transcript FROM runs WHERE id = $1`, c.onlyRun(t, v.ID))
	if !strings.HasSuffix(key, ":for:everyone") {
		t.Errorf("the fire's run is on %s, want its maker's own", key)
	}
}

// A chat still busy past the fire's grace is skipped, as the last run's
// conversation always was, and the next time is due as usual.
func TestABusyChatPastItsGraceSkipsTheFire(t *testing.T) {
	c := newChats(t)
	v, dm := inDM(t, c, "plan")
	c.personRun(t, dm, "quill")
	due := *v.NextFireAt
	c.clock = due.Add(30 * time.Minute) // an hourly schedule's grace ends then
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
		AgentID: quill,
		Name:    "price", Objective: "Price moves.", Source: SourceWebPage, URL: w.site.url("/price"),
		Selector: ".price", Every: time.Hour, Cooldown: &none, Target: Target{Kind: TargetChat, SessionID: dm},
	})
	w.look(t, 0)
	busy := c.personRun(t, dm, "quill")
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
	person := c.personRun(t, dm, "quill")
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

// At a Telegram group's top level a schedule joins the group's conversation:
// the group has one, and a reply there is in it. At a Slack channel's top
// level it keeps its own: each post starts a thread, and none is opened.
func TestAGroupsTopLevelJoinsItsConversationOnlyWhereItHasOne(t *testing.T) {
	c := newChats(t)
	c.clock = time.Now().Truncate(time.Second)
	group := c.session(t, c.telegram, "-100777", "group", nil, c.clock)
	in := hourly("to the group")
	in.Target = Target{Kind: TargetChannel, SessionID: group}
	g, err := c.service.CreateSchedule(t.Context(), c.writer(t), Origin{}, in)
	if err != nil {
		t.Fatal(err)
	}
	if g.SessionID != group {
		t.Errorf("the group's schedule is in %s, want the group's conversation %s", g.SessionID, group)
	}
	in = hourly("release notes")
	in.Target = Target{Kind: TargetChannel, ChannelID: c.slack, Ref: "C0RELEASE"}
	sl, err := c.service.CreateSchedule(t.Context(), c.writer(t), Origin{}, in)
	if err != nil {
		t.Fatal(err)
	}
	var own uuid.UUID
	c.scan(t, &own, `SELECT id FROM sessions WHERE schedule_id = $1`, sl.ID)
	before := c.count(t, `SELECT count(*) FROM sessions`)

	c.clock = *g.NextFireAt
	c.fire(t)
	var at uuid.UUID
	c.scan(t, &at, `SELECT session_id FROM runs WHERE id = $1`, c.onlyRun(t, g.ID))
	if at != group {
		t.Errorf("the group's fire ran in %s, want the group's conversation", at)
	}
	c.scan(t, &at, `SELECT session_id FROM runs WHERE id = $1`, c.onlyRun(t, sl.ID))
	if at != own || sl.SessionID != own || c.count(t, `SELECT count(*) FROM sessions`) != before {
		t.Errorf("the Slack channel's fire ran in %s (own %s), sessions %d→%d; want its own and none opened",
			at, own, before, c.count(t, `SELECT count(*) FROM sessions`))
	}
}

// Run now with its agent at work in the chat is refused, saying so, and
// neither records a fire nor puts the schedule off.
func TestRunNowWithItsAgentBusyInTheChatIsRefused(t *testing.T) {
	c := newChats(t)
	v, dm := inDM(t, c, "plan")
	c.personRun(t, dm, "quill")
	_, err := c.service.RunNow(t.Context(), c.who(), Ref{ID: v.ID})
	kindIs(t, err, Conflict, "at work in the chat it answers in")
	var retry *time.Time
	c.scan(t, &retry, `SELECT retry_at FROM schedules WHERE id = $1`, v.ID)
	if got := c.fires(t, v.ID); len(got) != 0 || retry != nil {
		t.Errorf("fires %v, retry_at %v; want nothing recorded or put off", got, retry)
	}
}

// The last try is at the grace's end itself: deferred until then, skipped
// at it.
func TestABusyChatsLastTryIsAtTheEndOfItsGrace(t *testing.T) {
	c := newChats(t)
	v, dm := inDM(t, c, "plan")
	c.personRun(t, dm, "quill")
	due := *v.NextFireAt
	end := due.Add(30 * time.Minute) // an hourly schedule's grace
	c.clock = end.Add(-30 * time.Second)
	c.fire(t)
	var retry *time.Time
	c.scan(t, &retry, `SELECT retry_at FROM schedules WHERE id = $1`, v.ID)
	if got := c.fires(t, v.ID); len(got) != 0 || retry == nil || !retry.Equal(end) {
		t.Fatalf("fires %v, retry at %v; want it put off to the grace's end %v", got, retry, end)
	}
	c.clock = end
	c.fire(t)
	if got := c.fires(t, v.ID); got["skipped_busy"] != 1 {
		t.Errorf("fires %v at the grace's end, want skipped_busy", got)
	}
}

// A catch-up whose newest time is past its grace already is skipped at once
// in a busy chat; one within it waits, as any fire.
func TestACatchUpPastItsGraceInABusyChatIsSkippedAtOnce(t *testing.T) {
	c := newChats(t)
	v, dm := inDM(t, c, "plan")
	c.personRun(t, dm, "quill")
	c.clock = v.NextFireAt.Add(3*time.Hour + 40*time.Minute) // 40 minutes past its newest time
	c.fire(t)
	if got := c.fires(t, v.ID); got["skipped_busy"] != 1 || got["missed"] == 0 {
		t.Errorf("fires %v, want the catch-up skipped at once and the rest missed", got)
	}
}

// startedHandover writes a hand-over in state to to, from a post of from.
func (c *chats) startedHandover(t *testing.T, session, from, to uuid.UUID, state string) {
	t.Helper()
	var chain, agent uuid.UUID
	c.scan(t, &chain, `INSERT INTO chains (id, team_id, session_id, max_handovers, token_budget) VALUES (gen_random_uuid(), $1, $2, 5, 1000) RETURNING id`, c.team, session)
	c.exec(t, `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		SELECT $1, 'ledger', 'test/model', 1024, 'react', 5 WHERE NOT EXISTS (SELECT 1 FROM agents WHERE team_id = $1 AND name = 'ledger')`, c.team)
	c.scan(t, &agent, `SELECT id FROM agents WHERE team_id = $1 AND name = 'ledger'`, c.team)
	c.exec(t, `INSERT INTO handovers (id, chain_id, team_id, session_id, from_run_id, event_seq, from_agent, to_agent_id, hop, text, state, run_id, done_at, reason)
		VALUES (gen_random_uuid(), $1, $2, $3, $4, (SELECT count(*) + 1 FROM handovers WHERE from_run_id = $4), 'orchestrator', $5, 1, 'over to you', $6, $7,
		        CASE WHEN $6 = 'pending' THEN NULL ELSE now() END, CASE WHEN $6 = 'refused' THEN 'not here' END)`,
		chain, c.team, session, from, agent, state, to)
}

// A run a fired run handed over to is a fired run too; one a person's run
// handed over to is not, nor a person's run a fired one's hand-over steered.
func TestAHandoverFromAFiredRunIsFired(t *testing.T) {
	c := newChats(t)
	v, dm := inDM(t, c, "plan")
	c.clock = *v.NextFireAt
	c.fire(t)
	fired := c.onlyRun(t, v.ID)
	c.finish(t, fired, "succeeded", "@ledger take it.")
	handed := c.personRun(t, dm, "ledger")
	c.startedHandover(t, dm, fired, handed, "started")
	c.finish(t, handed, "succeeded", "Done.")
	person := c.personRun(t, dm, "quill")
	again := c.personRun(t, dm, "ledger")
	c.startedHandover(t, dm, person, again, "started")
	c.finish(t, again, "succeeded", "Done.")
	steered := c.personRun(t, dm, "ledger")
	c.startedHandover(t, dm, fired, steered, "steered")
	for id, want := range map[uuid.UUID]bool{handed: true, again: false, steered: false} {
		if got, err := c.store.RunFired(t.Context(), id); err != nil || got != want {
			t.Errorf("RunFired(%s) = %v, %v; want %v", id, got, err, want)
		}
	}
}

// A hand-over chain is followed back every hop, and through a delegate's
// hand-over to its root; a hand-over that started nothing (pending, woken,
// refused) makes nobody fired.
func TestRunFiredFollowsEveryStartedHopAndNoOther(t *testing.T) {
	c := newChats(t)
	v, dm := inDM(t, c, "plan")
	c.clock = *v.NextFireAt
	c.fire(t)
	fired := c.onlyRun(t, v.ID)
	c.finish(t, fired, "succeeded", "@ledger take it.")
	a := c.personRun(t, dm, "ledger")
	c.startedHandover(t, dm, fired, a, "started")
	var delegate uuid.UUID
	c.scan(t, &delegate, `INSERT INTO runs (id, team_id, session_id, root_run_id, parent_run_id, parent_tool_call, depth, agent_name, user_id, input, token_budget, status)
		SELECT gen_random_uuid(), $1, $2, $3, $3, 'call-1', 1, 'scout', $4, 'look it up', 1000, 'queued' RETURNING id`, c.team, dm, a, c.maker)
	c.finish(t, delegate, "succeeded", "@scribe write it.")
	c.finish(t, a, "succeeded", "@scribe write it.")
	b := c.personRun(t, dm, "scribe")
	c.startedHandover(t, dm, delegate, b, "started")
	c.finish(t, b, "succeeded", "Written.")
	want := map[uuid.UUID]bool{a: true, b: true}
	for _, state := range []string{"pending", "woken", "refused"} {
		run := c.personRun(t, dm, "quill")
		c.startedHandover(t, dm, fired, run, state)
		c.finish(t, run, "succeeded", "Done.")
		want[run] = false
	}
	for id, w := range want {
		if got, err := c.store.RunFired(t.Context(), id); err != nil || got != w {
			t.Errorf("RunFired(%s) = %v, %v; want %v", id, got, err, w)
		}
	}
}

// A run a fired run handed over to is held to a fired run's rules: it quotes
// no message, its memory is nobody's own, and it may not make schedules.
func TestAHandedOverRunKeepsAFiredRunsRules(t *testing.T) {
	c := newChats(t)
	v, dm := inDM(t, c, "plan")
	c.clock = *v.NextFireAt
	c.fire(t)
	fired := c.onlyRun(t, v.ID)
	c.finish(t, fired, "succeeded", "@ledger take it.")
	handed := c.personRun(t, dm, "ledger")
	c.startedHandover(t, dm, fired, handed, "started")
	person := c.personRun(t, dm, "scout")
	for id, isFired := range map[uuid.UUID]bool{handed: true, person: false} {
		r, err := c.store.InsertReply(t.Context(), db.InsertReplyParams{RunID: id, Kind: "answer", Text: "Done."})
		if err != nil || (r.InReplyTo == nil) != isFired {
			t.Errorf("run %s (fired %v) replies quoting %v, %v", id, isFired, r.InReplyTo, err)
		}
		if n, err := c.store.InsertApprovalPrompt(t.Context(), db.InsertApprovalPromptParams{RunID: id, Text: "May I?", EventSeq: 1, Detail: []byte(`{}`)}); err != nil || n != 1 {
			t.Fatalf("approval prompt for %s: %d, %v", id, n, err)
		}
		var quoted *uuid.UUID
		c.scan(t, &quoted, `SELECT in_reply_to FROM replies WHERE run_id = $1 AND kind = 'approval'`, id)
		if (quoted == nil) != isFired {
			t.Errorf("run %s (fired %v) asks quoting %v", id, isFired, quoted)
		}
		sess, err := c.store.GetMemorySession(t.Context(), db.GetMemorySessionParams{TeamID: c.team, ID: dm, RunID: &id})
		if err != nil || sess.Automated != isFired {
			t.Errorf("run %s (fired %v) reads the DM as automated %v, %v", id, isFired, sess.Automated, err)
		}
		_, why, err := c.service.Tools(t.Context(), c.runOf(Origin{Run: id, Session: dm}))
		if err != nil || strings.Contains(why, "a schedule or watcher started") != isFired {
			t.Errorf("run %s (fired %v) tools: %q, %v", id, isFired, why, err)
		}
	}
}

// A run a trigger starts goes only into its own conversation or the open
// chat it answers in: any other session of the team, the chat once closed,
// and the chat for a target with no chat conversation are refused.
func TestATriggeredRunStartsOnlyWhereItsTriggerRuns(t *testing.T) {
	c := newChats(t)
	v, dm := inDM(t, c, "plan")
	var own uuid.UUID
	c.scan(t, &own, `SELECT id FROM sessions WHERE schedule_id = $1`, v.ID)
	other := c.session(t, c.slack, "D0OTHERDM", "direct", &c.other, c.clock)
	for _, tc := range []struct {
		name          string
		session       uuid.UUID
		target        string
		close, allows bool
	}{
		{"its own", own, TargetChat, false, true},
		{"its chat", dm, TargetChat, false, true},
		{"its chat as a direct target", dm, TargetDirect, false, true},
		{"its chat as a channel target", dm, TargetChannel, false, true},
		{"its chat for a dashboard target", dm, TargetOwn, false, false},
		{"another person's chat", other, TargetChat, false, false},
		{"its own once its chat closed", own, TargetChat, true, true},
		{"its chat once closed", dm, TargetChat, true, false},
	} {
		if tc.close {
			c.exec(t, `UPDATE sessions SET status = 'closed' WHERE id = $1`, dm)
		}
		_, err := c.store.CreateTriggeredRun(t.Context(), db.CreateTriggeredRunParams{
			ID: uuid.New(), TeamID: c.team, SessionID: tc.session, Own: own, Target: tc.target,
			UserID: c.maker, AgentID: quill, Input: "x",
		})
		if tc.allows != (err == nil) || (!tc.allows && !errors.Is(err, pgx.ErrNoRows)) {
			t.Errorf("%s: %v, want allowed %v", tc.name, err, tc.allows)
		}
		c.exec(t, `UPDATE runs SET status = 'succeeded', finished_at = now() WHERE session_id = $1 AND status = 'queued'`, tc.session)
	}
}

// An agent of another team's runs nothing here, whatever the trigger names.
func TestATriggeredRunIsOnlyOfItsTeamsAgent(t *testing.T) {
	w := newWorld(t)
	v := w.make(t, hourly("standup"))
	var theirs uuid.UUID
	w.scan(t, &theirs, `WITH other AS (INSERT INTO teams (name) VALUES ('another') RETURNING id)
		INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		SELECT id, 'theirs', 'test/model', 1024, 'react', 5 FROM other RETURNING id`)
	for agent, allows := range map[uuid.UUID]bool{quill: true, theirs: false} {
		_, err := w.store.CreateTriggeredRun(t.Context(), db.CreateTriggeredRunParams{
			ID: uuid.New(), TeamID: w.team, SessionID: v.SessionID, Own: v.SessionID, Target: TargetOwn,
			UserID: w.maker, AgentID: agent, Input: "x",
		})
		if allows != (err == nil) || (!allows && !errors.Is(err, pgx.ErrNoRows)) {
			t.Errorf("a run of %s: %v, want allowed %v", agent, err, allows)
		}
	}
}

// A Slack channel's top level has no conversation of its own (each post
// starts a thread), so a run its schedule starts goes into its own
// conversation alone, never a thread's.
func TestATriggeredRunAtASlackTopLevelStartsOnlyInItsOwn(t *testing.T) {
	c := newChats(t)
	in := hourly("release notes")
	in.Target = Target{Kind: TargetChannel, ChannelID: c.slack, Ref: "C0RELEASE"}
	v, err := c.service.CreateSchedule(t.Context(), c.writer(t), Origin{}, in)
	if err != nil {
		t.Fatal(err)
	}
	var own uuid.UUID
	c.scan(t, &own, `SELECT id FROM sessions WHERE schedule_id = $1`, v.ID)
	top := c.session(t, c.slack, "C0RELEASE:1700000000.000500", "thread", &c.maker, time.Now())
	for session, allows := range map[uuid.UUID]bool{own: true, top: false} {
		_, err := c.store.CreateTriggeredRun(t.Context(), db.CreateTriggeredRunParams{
			ID: uuid.New(), TeamID: c.team, SessionID: session, Own: own, Target: TargetChannel,
			UserID: c.maker, AgentID: quill, Input: "x",
		})
		if allows != (err == nil) {
			t.Errorf("a run in %s: %v, want allowed %v", session, err, allows)
		}
	}
}

// What another person wrote in a group while a fired run worked is answered
// by a follow-up that runs as the run's person, the maker, as every steered
// run's follow-up is; and it is the person's, not a fired run.
func TestAFiredRunsFollowUpRunsAsItsMakerAndIsNotFired(t *testing.T) {
	c := newChats(t)
	c.clock = time.Now().Truncate(time.Second)
	group := c.session(t, c.telegram, "-100777", "group", nil, c.clock)
	in := hourly("to the group")
	in.Target = Target{Kind: TargetChannel, SessionID: group}
	v, err := c.service.CreateSchedule(t.Context(), c.writer(t), Origin{}, in)
	if err != nil {
		t.Fatal(err)
	}
	c.clock = *v.NextFireAt
	c.fire(t)
	fired := c.onlyRun(t, v.ID)
	c.exec(t, `INSERT INTO messages (channel_id, user_id, external_id, text, session_id, received_at)
		VALUES ($1, $2, 'other-1', 'and the docs too', $3, now())`, c.telegram, c.other, group)
	if _, err := c.store.SteerTree(t.Context(), db.SteerTreeParams{RootID: fired, Text: "and the docs too"}); err != nil {
		t.Fatal(err)
	}
	c.finish(t, fired, "succeeded", "Here is the plan.")
	var follow, user uuid.UUID
	c.scan(t, &follow, `SELECT id FROM runs WHERE id <> $1 AND input = 'and the docs too'`, fired)
	c.scan(t, &user, `SELECT user_id FROM runs WHERE id = $1`, follow)
	if user != c.maker {
		t.Errorf("the follow-up of another person's message runs as %s, want the maker", user)
	}
	if got, err := c.store.RunFired(t.Context(), follow); err != nil || got {
		t.Errorf("RunFired(follow-up) = %v, %v; want false", got, err)
	}
}

// A thread under a schedule's top-level post still reads its posted answer,
// though the schedule's runs are in its own conversation there.
func TestAThreadUnderAPostReadsWhatItsOwnConversationPosted(t *testing.T) {
	c := newChats(t)
	in := hourly("release notes")
	in.Target = Target{Kind: TargetChannel, ChannelID: c.slack, Ref: "C0RELEASE"}
	v, err := c.service.CreateSchedule(t.Context(), c.writer(t), Origin{}, in)
	if err != nil {
		t.Fatal(err)
	}
	c.clock = *v.NextFireAt
	c.fire(t)
	run := c.onlyRun(t, v.ID)
	c.finish(t, run, "succeeded", "Release 2.4 went out.")
	c.sent(t, run, "C0RELEASE:1700000000.000500")
	thread := c.session(t, c.slack, "C0RELEASE:1700000000.000500", "thread", &c.maker, time.Now())
	posted, err := c.store.ListPostedTriggerAnswers(t.Context(), db.ListPostedTriggerAnswersParams{
		SessionID: thread, After: time.Time{}, Before: time.Now().Add(time.Minute), PageSize: 10,
	})
	if err != nil || len(posted) != 1 || posted[0].Text != "Release 2.4 went out." {
		t.Errorf("the thread reads %+v, %v; want the post it replies to", posted, err)
	}
}

// A catch-up whose newest time is within its grace waits in a busy chat, as
// any fire does: its missed times are kept once, and it runs when the agent
// is done.
func TestACatchUpWithinItsGraceInABusyChatWaits(t *testing.T) {
	c := newChats(t)
	v, dm := inDM(t, c, "plan")
	busy := c.personRun(t, dm, "quill")
	c.clock = v.NextFireAt.Add(3*time.Hour + 10*time.Minute) // 10 minutes past its newest time
	c.fire(t)
	var retry *time.Time
	c.scan(t, &retry, `SELECT retry_at FROM schedules WHERE id = $1`, v.ID)
	if got := c.fires(t, v.ID); got["catch_up"]+got["skipped_busy"] != 0 || retry == nil || !retry.Equal(c.clock.Add(retryAfter)) {
		t.Fatalf("fires %v, retry at %v; want the catch-up put off a minute", got, retry)
	}
	missed := c.fires(t, v.ID)["missed"]
	c.finish(t, busy, "succeeded", "Done.")
	c.clock = c.clock.Add(retryAfter)
	c.fire(t)
	if got := c.fires(t, v.ID); got["catch_up"] != 1 || got["missed"] != missed {
		t.Errorf("fires %v once the chat was free, want the catch-up run and %d missed kept once", got, missed)
	}
}

// A one-shot in a busy chat waits up to a day, then is skipped.
func TestAOneShotInABusyChatWaitsADay(t *testing.T) {
	c := newChats(t)
	c.clock = time.Now().Truncate(time.Second)
	dm := c.session(t, c.slack, "D0MAKERDM", "direct", &c.maker, c.clock.Add(-time.Hour))
	at := c.clock.Add(time.Hour)
	v := c.make(t, ScheduleInput{
		AgentID: quill,
		Name:    "once", Objective: "Remind me.", When: When{Kind: when.At, At: at},
		Target: Target{Kind: TargetChat, SessionID: dm},
	})
	c.personRun(t, dm, "quill")
	for _, now := range []time.Time{at, at.Add(23 * time.Hour)} {
		c.clock = now
		c.fire(t)
		if got := c.fires(t, v.ID); len(got) != 0 {
			t.Fatalf("fires %v at %v, want it still waiting", got, now.Sub(at))
		}
	}
	c.clock = at.Add(24 * time.Hour)
	c.fire(t)
	if got := c.fires(t, v.ID); got["skipped_busy"] != 1 {
		t.Errorf("fires %v a day on, want skipped_busy", got)
	}
}

// watcherInDM is w's Slack DM of the maker's, and a chats view of w for it.
func watcherInDM(t *testing.T, w *watching) (*chats, uuid.UUID) {
	t.Helper()
	c := &chats{world: w.world, plat: &platform{}}
	w.scan(t, &c.slack, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'Acme Slack') RETURNING id`, w.team)
	w.service.WithChats(c.plat)
	return c, c.session(t, c.slack, "D0MAKERDM", "direct", &w.maker, time.Now().Add(-time.Hour))
}

// A watcher's run in a chat names the watcher, and its view gives the chat,
// with its own conversation as the earlier one once that holds runs.
func TestAWatchersRunNamesItAndItsViewItsEarlierConversation(t *testing.T) {
	w := newWatching(t)
	c, dm := watcherInDM(t, w)
	w.clock = time.Now().Truncate(time.Second)
	w.site.set("/price", pricePage("$10"))
	none := time.Duration(0)
	v := w.watcher(t, WatcherInput{
		AgentID: quill,
		Name:    "price", Objective: "Price moves.", Source: SourceWebPage, URL: w.site.url("/price"),
		Selector: ".price", Every: time.Hour, Cooldown: &none, Target: Target{Kind: TargetChat, SessionID: dm},
	})
	w.look(t, 0)
	w.site.set("/price", pricePage("$12"))
	w.look(t, time.Hour)
	run, _ := w.lastRun(t, v.ID)
	found, err := w.store.RunTriggers(t.Context(), []uuid.UUID{run})
	if err != nil || len(found) != 1 || found[0].Kind != "watcher" || found[0].ID != v.ID || found[0].Name != "price" {
		t.Errorf("triggers %+v, %v; want the watcher, named price", found, err)
	}
	got, err := w.service.Watcher(t.Context(), w.who(), Ref{ID: v.ID})
	if err != nil || got.SessionID != dm || got.EarlierSessionID != nil {
		t.Fatalf("view %s earlier %v, %v; want the DM and no earlier", got.SessionID, got.EarlierSessionID, err)
	}
	var own uuid.UUID
	c.scan(t, &own, `SELECT id FROM sessions WHERE watcher_id = $1`, v.ID)
	c.exec(t, `INSERT INTO runs (id, team_id, session_id, root_run_id, agent_name, user_id, input, token_budget, hub, status, finished_at)
		SELECT x.id, $1, $2, x.id, 'orchestrator', $3, 'old', 1000, true, 'succeeded', now() FROM (SELECT gen_random_uuid() AS id) x`,
		c.team, own, c.maker)
	if got, err = w.service.Watcher(t.Context(), w.who(), Ref{ID: v.ID}); err != nil || got.EarlierSessionID == nil || *got.EarlierSessionID != own {
		t.Errorf("earlier %v, %v; want its own %s", got.EarlierSessionID, err, own)
	}
}

// A webhook's delivery while its agent is at work in the chat is held, not
// skipped, and runs in the chat once the agent is done.
func TestAWebhookDeliveryInABusyChatIsHeldThenRunThere(t *testing.T) {
	h := newHooking(t)
	c, dm := watcherInDM(t, h.watching)
	none := time.Duration(0)
	v := h.watcher(t, WatcherInput{
		AgentID: quill,
		Name:    "releases", Objective: "Tell me what was released.", Source: SourceWebhook, Cooldown: &none,
		Target: Target{Kind: TargetChat, SessionID: dm},
	})
	busy := c.personRun(t, dm, "quill")
	if err := h.deliver(t, v, h.ours(v.Secret, "v1", "1")); err != nil {
		t.Fatal(err)
	}
	if got := h.checks(t, v.ID); !same(got, "held") || h.runs.count() != 0 {
		t.Fatalf("checks %v, %d runs; want it held while the chat is busy", got, h.runs.count())
	}
	h.finish(t, busy, "succeeded", "Done.")
	if n := h.release(t); n != 1 {
		t.Fatalf("released %d once the chat was free, want one", n)
	}
	run, _ := h.lastRun(t, v.ID)
	var session uuid.UUID
	h.scan(t, &session, `SELECT session_id FROM runs WHERE id = $1`, run)
	if session != dm {
		t.Errorf("the delivery ran in %s, want the chat's conversation", session)
	}
}

// What says that a schedule or a watcher began some work is kept until that is
// over, however many came since: while it goes on, on its way to another agent,
// and with that one. Then it goes as any other.
func TestWhatBeganWorkIsKeptUntilThatIsOver(t *testing.T) {
	c := newChats(t)
	v, dm := inDM(t, c, "plan")
	fired := c.personRun(t, dm, "quill")
	var watcher uuid.UUID
	c.scan(t, &watcher, `INSERT INTO watchers (id, team_id, created_by, name, objective, source, hook_id, status)
		VALUES (gen_random_uuid(), $1, $2, 'deploys', 'o', 'webhook', 'hook-0123456789abcdef', 'active') RETURNING id`, c.team, c.maker)
	c.exec(t, `INSERT INTO schedule_fires (schedule_id, team_id, scheduled_for, outcome, run_id)
		SELECT $1, $2, now() - make_interval(hours => g), CASE g WHEN 230 THEN 'started' ELSE 'missed' END, CASE g WHEN 230 THEN $3::uuid END
		FROM generate_series(1, 230) g`, v.ID, c.team, fired)
	c.exec(t, `INSERT INTO watcher_checks (watcher_id, team_id, checked_at, outcome, run_id)
		SELECT $1, $2, now() - make_interval(hours => g), CASE g WHEN 230 THEN 'changed' ELSE 'unchanged' END, CASE g WHEN 230 THEN $3::uuid END
		FROM generate_series(1, 230) g`, watcher, c.team, fired)
	j := NewJob(c.store, nil, testhttp.IsolatedClient(t), slog.New(slog.NewTextHandler(io.Discard, nil)))
	stays := func(when string, want int) {
		t.Helper()
		if err := j.sweepOnce(t.Context()); err != nil {
			t.Fatal(err)
		}
		for table, n := range map[string]int{
			"fires":  c.count(t, `SELECT count(*) FROM schedule_fires WHERE schedule_id = $1`, v.ID),
			"checks": c.count(t, `SELECT count(*) FROM watcher_checks WHERE watcher_id = $1`, watcher),
		} {
			if n != keepFires+want {
				t.Errorf("%s: %d %s are kept, want %d", when, n, table, keepFires+want)
			}
		}
	}
	stays("it goes on", 1)
	c.exec(t, `UPDATE runs SET status = 'waiting', waiting_since = now(), waiting_for = 'delegates' WHERE id = $1`, fired)
	stays("it waits", 1)
	c.exec(t, `UPDATE runs SET status = 'queued', waiting_since = NULL, waiting_for = NULL WHERE id = $1`, fired)
	c.personRun(t, c.session(t, c.slack, "C0RELEASE:1700000000.000100", "thread", &c.maker, c.clock), "quill") // elsewhere, which keeps nothing
	c.startedHandover(t, dm, fired, fired, "pending")
	c.finish(t, fired, "succeeded", "@ledger take it.")
	stays("it is on its way to another", 1)
	next := c.personRun(t, dm, "ledger")
	c.exec(t, `UPDATE handovers SET state = 'started', run_id = $2, done_at = now() WHERE from_run_id = $1`, fired, next)
	stays("another is at it", 1)
	c.finish(t, next, "succeeded", "Done.")
	stays("it is over", 0)
}
