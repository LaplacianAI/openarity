package store

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/storetest"
)

func ask(t *testing.T, s *Store, run uuid.UUID, call, question string) db.InsertQuestionRow {
	t.Helper()
	q, full, err := s.AskQuestion(t.Context(), db.InsertQuestionParams{RunID: run, CallID: call, Question: question, TtlSeconds: 3600}, 3)
	if err != nil || full {
		t.Fatalf("AskQuestion: full %v, %v", full, err)
	}
	return q
}

func awaitsOf(t *testing.T, s *Store, run uuid.UUID) db.RunAwaitsRow {
	t.Helper()
	got, err := s.RunAwaits(t.Context(), run)
	if err != nil {
		t.Fatalf("RunAwaits: %v", err)
	}
	return got
}

// A question is kept only while its run runs, in its root's conversation,
// once a call: the same call asked again is the question already kept.
func TestAQuestionIsKeptOnceWhileItsRunRuns(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	c := newConversation(t, s, "ask-keep")
	root := c.working(t, s, "m1")
	child := delegateOf(t, s, root, "billing")

	first := ask(t, s, child, "c1", "Refund in full?")
	if first.RootRunID != root.ID || first.SessionID != c.session.ID || first.Status != "pending" || first.TeamID != c.team || !first.Inserted {
		t.Errorf("question = %+v, want pending in the root's conversation, inserted", first)
	}
	again := ask(t, s, child, "c1", "something else")
	if again.ID != first.ID || again.Question != "Refund in full?" || again.Inserted {
		t.Errorf("the same call asked again = %+v, want the first, unchanged and not inserted", again)
	}

	// The most a run asks counts its other calls: past it nothing is kept,
	// but a call already kept is asked again as itself.
	ask(t, s, child, "c2", "Second?")
	ask(t, s, child, "c3", "Third?")
	if _, full, err := s.AskQuestion(t.Context(), db.InsertQuestionParams{RunID: child, CallID: "c4", Question: "Fourth?", TtlSeconds: 3600}, 3); err != nil || !full {
		t.Errorf("a fourth question: full %v, %v; want full", full, err)
	}
	if n := scalar[int64](t, s, `SELECT count(*) FROM questions WHERE run_id = $1`, child); n != 3 {
		t.Errorf("%d questions kept, want 3", n)
	}
	if third := ask(t, s, child, "c3", "Third?"); third.Inserted {
		t.Error("the third call asked again was kept anew")
	}

	exec(t, s, `UPDATE runs SET status = 'cancelled', worker = NULL, finished_at = now() WHERE id = '`+root.ID.String()+`'`)
	if _, _, err := s.AskQuestion(t.Context(), db.InsertQuestionParams{RunID: root.ID, CallID: "c9", Question: "late?", TtlSeconds: 3600}, 3); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a run no longer running asked: %v", err)
	}
}

// A run waits while a question it asked is unanswered or untold; it waits on
// a person, and on a question alone unless an approval is pending too. Its
// root is queued again only once no question of the tree is pending.
func TestARunWaitsOnItsQuestion(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newRunFixture(t, s, "ask-awaits")
	root := mustInsertRun(t, s, inState(f.root(), "running"))

	q := ask(t, s, root, "c1", "Which tag?")
	if got := awaitsOf(t, s, root); !got.Awaits || !got.Person || !got.Question {
		t.Fatalf("a run that asked = %+v, want it waiting on a question", got)
	}
	storetest.Park(t, s.pool, root)
	if _, err := s.RequeueAnswered(t.Context(), root); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("a run with a question pending was queued: %v", err)
	}

	if _, err := s.AnswerQuestion(t.Context(), db.AnswerQuestionParams{ID: q.ID, Answer: "v1.0.0"}); err != nil {
		t.Fatal(err)
	}
	if got := awaitsOf(t, s, root); !got.Awaits {
		t.Fatal("an answer not yet told does not await")
	}
	if _, err := s.RequeueAnswered(t.Context(), root); err != nil {
		t.Fatalf("an answered run was not queued: %v", err)
	}
	if err := s.MarkQuestionsTold(t.Context(), []uuid.UUID{q.ID}); err != nil {
		t.Fatal(err)
	}
	if got := awaitsOf(t, s, root); got.Awaits {
		t.Fatalf("a told answer still awaits: %+v", got)
	}

	// A child that waits on its question waits its parent on a question;
	// one on an approval, on an approval, even beside a question.
	f2 := newRunFixture(t, s, "ask-awaits-child")
	parent := mustInsertRun(t, s, inState(f2.root(), "running"))
	child := mustInsertRun(t, s, inState(f2.child(parent, "call_1#c"), "running"))
	storetest.ParkFor(t, s.pool, child, "question")
	if got := awaitsOf(t, s, parent); !got.Awaits || !got.Person || !got.Question {
		t.Fatalf("a child waiting on a question = %+v", got)
	}
	exec(t, s, `UPDATE runs SET waiting_for = 'approval' WHERE id = '`+child.String()+`'`)
	ask(t, s, parent, "c2", "And this?")
	if got := awaitsOf(t, s, parent); !got.Awaits || !got.Person || got.Question {
		t.Fatalf("an approval beside a question = %+v, want waiting on the approval", got)
	}
}

// The next message in a conversation answers its oldest question in time; in
// a person's own chat with none, a schedule's of theirs that posts there,
// and nobody else's.
func TestWhichQuestionAMessageAnswers(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	c := newConversation(t, s, "ask-which")
	root := c.working(t, s, "m1")
	older := ask(t, s, root.ID, "c1", "First?")
	ask(t, s, root.ID, "c2", "Second?")
	pending := func(user uuid.UUID) (db.Question, error) {
		return s.PendingSessionQuestion(t.Context(), db.PendingSessionQuestionParams{SessionID: c.session.ID, UserID: user, RootRunID: root.ID})
	}
	if got, err := pending(c.user); err != nil || got.ID != older.ID {
		t.Errorf("PendingSessionQuestion = %v, %v; want the oldest", got.ID, err)
	}
	// In a group, a run asks the person it runs for: another member's
	// message in the same conversation answers nothing.
	if _, err := pending(insertUser(t, s, testIssuer, "ask-which-member")); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("another member answers the run's question: %v", err)
	}
	// Nor is it a message for another agent's run in the conversation: the
	// root named is the one at work for the agent the message is for.
	if _, err := s.PendingSessionQuestion(t.Context(), db.PendingSessionQuestionParams{
		SessionID: c.session.ID, UserID: c.user, RootRunID: uuid.New(),
	}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a message for another agent's run answers this run's question: %v", err)
	}
	exec(t, s, `UPDATE questions SET expires_at = now() - interval '1 second' WHERE id = '`+older.ID.String()+`'`)
	if got, _ := pending(c.user); got.ID == older.ID {
		t.Error("a question past its time is still answered")
	}
	if _, err := s.AnswerQuestion(t.Context(), db.AnswerQuestionParams{ID: older.ID, Answer: "late"}); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a question past its time was answered: %v", err)
	}

	// A schedule of the person's, in a conversation of its own on the same
	// chat.
	other := newConversation(t, s, "ask-which-2")
	sched := scalar[uuid.UUID](t, s, `INSERT INTO schedules (id, team_id, created_by, hub, name, objective, kind, rule, anchor, timezone, status, next_fire_at)
		VALUES (gen_random_uuid(), $1, $2, true, 'daily', 'o', 'every', '3600', now(), 'UTC', 'active', now() + interval '1 hour') RETURNING id`, other.team, other.user)
	ref := *other.session.ProviderRef
	trigger, err := s.CreateTriggerSession(t.Context(), db.CreateTriggerSessionParams{
		TeamID: other.team, ChannelID: other.channel.ID, ProviderRef: ref, Kind: "direct", UserID: &other.user, ScheduleID: &sched,
	})
	if err != nil {
		t.Fatalf("CreateTriggerSession: %v", err)
	}
	// A question of the person's own conversation, theirs and asked first,
	// is never an automation's.
	exec(t, s, `UPDATE sessions SET user_id = '`+other.user.String()+`' WHERE id = '`+other.session.ID.String()+`'`)
	ask(t, s, other.working(t, s, "m2").ID, "c1", "Mine?")
	fired := mustInsertRun(t, s, inState(run{id: uuid.New(), team: other.team, session: trigger.ID, user: &other.user}, "running"))
	asked := ask(t, s, fired, "c1", "Publish the notes?")

	find := func(user uuid.UUID, ref string) (db.Question, error) {
		return s.PendingAutomationQuestion(t.Context(), db.PendingAutomationQuestionParams{
			ChannelID: other.channel.ID, ProviderRef: ref, UserID: user,
		})
	}
	if got, err := find(other.user, ref); err != nil || got.ID != asked.ID {
		t.Errorf("the owner in their chat = %v, %v; want the schedule's question", got.ID, err)
	}
	stranger := insertUser(t, s, testIssuer, "stranger")
	if _, err := find(stranger, ref); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("someone else answers the schedule's question: %v", err)
	}
	if _, err := find(other.user, "another-chat"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("another chat answers the schedule's question: %v", err)
	}
	// One that posts to a group's top level has no person of its own: its
	// owner is the run's.
	exec(t, s, `UPDATE sessions SET user_id = NULL WHERE id = '`+trigger.ID.String()+`'`)
	if got, err := find(other.user, ref); err != nil || got.ID != asked.ID {
		t.Errorf("the owner where the schedule posts to a group = %v, %v; want its question", got.ID, err)
	}
}

// A question nobody answers expires under its root's session, is said to
// have on its run, and queues the root; a tree that ends cancels the rest.
func TestAQuestionExpiresAndATreeEndingCancelsIt(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newRunFixture(t, s, "ask-expire")
	root := mustInsertRun(t, s, inState(f.root(), "running"))
	q := ask(t, s, root, "c1", "Which tag?")
	storetest.Park(t, s.pool, root)

	if ok, _, err := s.ExpireQuestionOf(t.Context(), q.ID, root); err != nil || ok {
		t.Fatalf("a question in time expired: %v, %v", ok, err)
	}
	exec(t, s, `UPDATE questions SET expires_at = now() - interval '1 second' WHERE id = '`+q.ID.String()+`'`)
	due, err := s.ListDueQuestions(t.Context(), 100)
	if err != nil || !containsQuestion(due, q.ID) {
		t.Fatalf("ListDueQuestions = %v, %v", due, err)
	}
	ok, again, err := s.ExpireQuestionOf(t.Context(), q.ID, root)
	if err != nil || !ok || again == nil || again.ID != root {
		t.Fatalf("ExpireQuestionOf = %v, %+v, %v; want expired and the root queued", ok, again, err)
	}
	if n := scalar[int64](t, s, `SELECT count(*) FROM run_events WHERE run_id = $1 AND kind = 'answered' AND payload->>'status' = 'expired'`, root); n != 1 {
		t.Errorf("%d expired events", n)
	}
	told, err := s.ListUntoldQuestions(t.Context(), root)
	if err != nil || len(told) != 1 || told[0].Status != "expired" {
		t.Errorf("ListUntoldQuestions = %+v, %v", told, err)
	}

	f2 := newRunFixture(t, s, "ask-end")
	ended := mustInsertRun(t, s, inState(f2.root(), "running"))
	pending := ask(t, s, ended, "c1", "Still there?")
	if err := s.InTx(t.Context(), func(q *db.Queries) error { return endApprovals(t.Context(), q, ended) }); err != nil {
		t.Fatal(err)
	}
	if st := scalar[string](t, s, `SELECT status FROM questions WHERE id = $1`, pending.ID); st != "cancelled" {
		t.Errorf("a question of a tree that ended is %s", st)
	}
	if n := scalar[int64](t, s, `SELECT count(*) FROM run_events WHERE run_id = $1 AND kind = 'answered'
		AND payload->>'status' = 'cancelled' AND payload->>'tool_call_id' = 'c1'`, ended); n != 1 {
		t.Errorf("%d cancelled events, want 1", n)
	}
}

func containsQuestion(rows []db.ListDueQuestionsRow, id uuid.UUID) bool {
	for _, r := range rows {
		if r.ID == id {
			return true
		}
	}
	return false
}

// What a tree asks is listed oldest first with who asked, for its root's
// waiting message; and where a run reaches its person to ask: a schedule's
// conversation too, which reply does not.
func TestWhatATreeAsksAndWhereItCanAsk(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	c := newConversation(t, s, "ask-list")
	root := c.working(t, s, "m1")
	child := delegateOf(t, s, root, "billing")
	ask(t, s, root.ID, "c1", "Mine?")
	ask(t, s, child, "c2", "The delegate's?")
	got, err := s.ListTreePendingQuestions(t.Context(), root.ID)
	if err != nil || len(got) != 2 || got[0].Question != "Mine?" || got[0].Delegated ||
		got[1].AgentName != "billing" || !got[1].Delegated {
		t.Fatalf("ListTreePendingQuestions = %+v, %v", got, err)
	}
	if r := reachOf(t, s, root.ID); !r.Asks || !r.Answers {
		t.Errorf("a chat run: %+v, want it to ask and answer", r)
	}

	sched := scalar[uuid.UUID](t, s, `INSERT INTO schedules (id, team_id, created_by, hub, name, objective, kind, rule, anchor, timezone, status, next_fire_at)
		VALUES (gen_random_uuid(), $1, $2, true, 'daily', 'o', 'every', '3600', now(), 'UTC', 'active', now() + interval '1 hour') RETURNING id`, c.team, c.user)
	trigger, err := s.CreateTriggerSession(t.Context(), db.CreateTriggerSessionParams{
		TeamID: c.team, ChannelID: c.channel.ID, ProviderRef: *c.session.ProviderRef, Kind: "direct", UserID: &c.user, ScheduleID: &sched,
	})
	if err != nil {
		t.Fatal(err)
	}
	fired := scalar[uuid.UUID](t, s, `INSERT INTO runs (id, team_id, session_id, root_run_id, agent_name, input, reply_to_channel, status)
		VALUES ($1, $2, $3, $1, 'orchestrator', 'go', true, 'queued') RETURNING id`, uuid.New(), c.team, trigger.ID)
	if r := reachOf(t, s, fired); !r.Asks || r.Answers {
		t.Errorf("a schedule's run: %+v, want it to ask and not to reply", r)
	}

	// In a conversation of its own, where nobody writes, it asks nothing.
	own := scalar[uuid.UUID](t, s, `INSERT INTO schedules (id, team_id, created_by, hub, name, objective, kind, rule, anchor, timezone, status, next_fire_at)
		VALUES (gen_random_uuid(), $1, $2, true, 'own', 'o', 'every', '3600', now(), 'UTC', 'active', now() + interval '1 hour') RETURNING id`, c.team, c.user)
	ownSession, err := s.CreateTriggerSession(t.Context(), db.CreateTriggerSessionParams{
		TeamID: c.team, ChannelID: c.channel.ID, ProviderRef: "trigger:" + own.String(), Kind: "direct", UserID: &c.user, ScheduleID: &own,
	})
	if err != nil {
		t.Fatal(err)
	}
	alone := scalar[uuid.UUID](t, s, `INSERT INTO runs (id, team_id, session_id, root_run_id, agent_name, input, reply_to_channel, status)
		VALUES ($1, $2, $3, $1, 'orchestrator', 'go', true, 'queued') RETURNING id`, uuid.New(), c.team, ownSession.ID)
	if r := reachOf(t, s, alone); r.Asks {
		t.Errorf("a schedule's run in its own conversation: %+v, want it not to ask", r)
	}
}
