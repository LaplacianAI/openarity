package store

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func askOf(t *testing.T, s *Store, message, run uuid.UUID) {
	t.Helper()
	if err := s.MarkMessageAsks(t.Context(), db.MarkMessageAsksParams{MessageID: message, RunID: run}); err != nil {
		t.Fatalf("MarkMessageAsks: %v", err)
	}
}

func consume(t *testing.T, s *Store, run uuid.UUID, only *uuid.UUID) int64 {
	t.Helper()
	n, err := s.ConsumeMessages(t.Context(), db.ConsumeMessagesParams{RunID: run, Only: only})
	if err != nil {
		t.Fatalf("ConsumeMessages: %v", err)
	}
	return n
}

// In a chat two agents share, a message that asks both is taken by a run of
// each; one that asks only one agent is taken by that agent's run alone. The
// message keeps the first run to take it.
func TestEachAgentTakesOnlyWhatAsksIt(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newStreamFixture(t, s)
	a := createRun(t, s, f.runFixture)
	b := beside(t, s, f.runFixture)

	both := f.say(t, s, "both of you: the invoices", false)
	askOf(t, s, both, a.ID)
	askOf(t, s, both, b.ID)
	if n := consume(t, s, a.ID, &both); n != 1 {
		t.Fatalf("a took %d, want the message", n)
	}
	if n := consume(t, s, b.ID, &both); n != 1 {
		t.Fatalf("b took %d, want the message too: it asks b as well", n)
	}
	if by := readerOf(t, s, both); by == nil || *by != a.ID {
		t.Errorf("the message is read by %v, want the first to take it", by)
	}

	onlyB := f.say(t, s, "and you, chase them", false)
	askOf(t, s, onlyB, b.ID)
	if n := consume(t, s, a.ID, nil); n != 0 {
		t.Errorf("a took %d of a message that asks b alone", n)
	}
	if n := consume(t, s, b.ID, nil); n != 1 {
		t.Errorf("b took %d, want its message", n)
	}
}

// Asked twice of one agent, a message is one ask, and taken once.
func TestAMessageAskedTwiceOfOneAgentIsTakenOnce(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newStreamFixture(t, s)
	a := createRun(t, s, f.runFixture)
	m := f.say(t, s, "status?", false)
	askOf(t, s, m, a.ID)
	askOf(t, s, m, a.ID)
	if n := scalar[int](t, s, `SELECT count(*) FROM message_asks WHERE message_id = $1`, m); n != 1 {
		t.Fatalf("%d asks, want 1", n)
	}
	if first, again := consume(t, s, a.ID, nil), consume(t, s, a.ID, nil); first != 1 || again != 0 {
		t.Errorf("took %d then %d, want 1 then none", first, again)
	}
	if ids := scalar[string](t, s, `SELECT payload->>'message_ids' FROM run_events WHERE run_id = $1 AND kind = 'consumed'`, a.ID); ids != `["`+m.String()+`"]` {
		t.Errorf("the run says it took %s, want the message once", ids)
	}
}

// A steer reads the oldest message that asks its own agent: one waiting for
// another agent, older still, is not in its way.
func TestASteerTakesTheOldestMessageThatAsksItsAgent(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newStreamFixture(t, s)
	a := createRun(t, s, f.runFixture)
	b := beside(t, s, f.runFixture)
	theirs := f.say(t, s, "for b", false)
	askOf(t, s, theirs, b.ID)
	mine := f.say(t, s, "for a", false)
	askOf(t, s, mine, a.ID)
	if err := s.ConsumeSteer(t.Context(), a.ID); err != nil {
		t.Fatalf("ConsumeSteer: %v", err)
	}
	if by := readerOf(t, s, mine); by == nil || *by != a.ID {
		t.Errorf("a's message is read by %v, want a's run", by)
	}
	if by := readerOf(t, s, theirs); by != nil {
		t.Errorf("b's message is read by %v, want nobody yet", by)
	}
}

// A message asked before message_asks, with no row there, is taken once by
// any run of its conversation, as every message was then.
func TestAMessageFromBeforeIsTakenByAnyRunOnce(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newStreamFixture(t, s)
	a := createRun(t, s, f.runFixture)
	b := beside(t, s, f.runFixture)
	f.say(t, s, "from before", true)
	if n := consume(t, s, b.ID, nil); n != 1 {
		t.Fatalf("b took %d, want the message", n)
	}
	if n := consume(t, s, a.ID, nil); n != 0 {
		t.Errorf("a took %d of a message already taken", n)
	}
}

// One run per message per agent: a retry for the same agent is refused by
// the database, another agent's run for the message is not.
func TestAMessageStartsOneRunPerAgent(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	c := newConversation(t, s, "per-agent")
	m := c.says(t, s, "m-1", "both of you")
	if _, err := c.startRun(t, s.Queries, &m, "both of you"); err != nil {
		t.Fatalf("first run: %v", err)
	}
	if _, err := c.startRun(t, s.Queries, &m, "both of you"); !isUniqueViolation(err) {
		t.Fatalf("the same agent's second run: %v, want a unique violation", err)
	}
	anotherAgent(t, s, c)
	if _, err := c.startRun(t, s.Queries, &m, "both of you"); err != nil {
		t.Errorf("another agent's run for the message: %v", err)
	}
}

// An agent's next run is not caught up on what its own run took, even when
// another agent's run took the message first.
func TestACatchUpLeavesOutWhatTheAgentTookSecond(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newStreamFixture(t, s)
	a := createRun(t, s, f.runFixture)
	b := beside(t, s, f.runFixture)
	worked(t, s, b.ID, "w-b")
	both := f.say(t, s, "both of you: the invoices", false)
	askOf(t, s, both, a.ID)
	askOf(t, s, both, b.ID)
	consume(t, s, a.ID, &both)
	consume(t, s, b.ID, &both)
	f.ended(t, s, b, "w-b", "succeeded", "chased")
	f.sayAs(t, s, "Priya", "", "thanks")

	next := runOf(t, s, f.runFixture, *b.AgentID)
	got, _ := catchUpOf(t, s, next.ID)
	for _, line := range got {
		if strings.HasSuffix(line, "both of you: the invoices") {
			t.Errorf("catch-up = %q: holds the message the agent's own run took", got)
		}
	}
	if !slices.Contains(got, "Priya: thanks") {
		t.Errorf("catch-up = %q, want what came after", got)
	}
}

// A message a tree read through message_asks gives it a say, even when
// another agent's run took it first.
func TestAMessageReadSecondGivesTheTreeASay(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newStreamFixture(t, s)
	a := createRun(t, s, f.runFixture)
	b := beside(t, s, f.runFixture)
	m := f.say(t, s, "status?", false)
	askOf(t, s, m, a.ID)
	askOf(t, s, m, b.ID)
	consume(t, s, a.ID, &m)
	consume(t, s, b.ID, &m)
	running(t, s, b.ID)
	for range 2 {
		saysOnRun(t, s, b.ID, "progress")
	}
	n, err := s.CountSaidInTree(t.Context(), b.ID)
	if err != nil || n != 1 {
		t.Errorf("CountSaidInTree = %d, %v; want 2 said less the 1 read", n, err)
	}
}

// A yes to a request is a decision, noted with the run that asked. It read
// nothing, so it has no more to say for it.
func TestADecisionGivesTheTreeNoSay(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newStreamFixture(t, s)
	r := createRun(t, s, f.runFixture)
	running(t, s, r.ID)
	saysOnRun(t, s, r.ID, "progress")
	m := f.say(t, s, "yes 7K2F", false)
	askOf(t, s, m, r.ID)
	consume(t, s, r.ID, &m)
	if err := s.MarkMessageAnswer(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	if n, err := s.CountSaidInTree(t.Context(), r.ID); err != nil || n != 1 {
		t.Errorf("CountSaidInTree = %d, %v; want the 1 said", n, err)
	}
}

// first_only takes the oldest message that asks the run's agent, and up_to
// leaves out what came after it, among messages that ask by row.
func TestFirstOnlyAndUpToReadTheAgentsOwnAsks(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newStreamFixture(t, s)
	a := createRun(t, s, f.runFixture)
	var ms []uuid.UUID
	for _, text := range []string{"one", "two", "three"} {
		m := f.say(t, s, text, false)
		askOf(t, s, m, a.ID)
		ms = append(ms, m)
	}
	cut := scalar[time.Time](t, s, `SELECT received_at FROM messages WHERE id = $1`, ms[1])
	exec(t, s, `UPDATE messages SET received_at = $2::timestamptz + interval '1 minute' WHERE id = $1`, ms[2], cut)
	if n, err := s.ConsumeMessages(t.Context(), db.ConsumeMessagesParams{RunID: a.ID, FirstOnly: true}); err != nil || n != 1 {
		t.Fatalf("first_only took %d, %v", n, err)
	}
	if by := readerOf(t, s, ms[0]); by == nil || *by != a.ID {
		t.Errorf("first_only took another than the oldest")
	}
	if _, err := s.ConsumeMessages(t.Context(), db.ConsumeMessagesParams{RunID: a.ID, UpTo: &cut}); err != nil {
		t.Fatal(err)
	}
	if by := readerOf(t, s, ms[1]); by == nil || *by != a.ID {
		t.Errorf("up_to left out a message received by then")
	}
	if by := readerOf(t, s, ms[2]); by != nil {
		t.Errorf("up_to took a message received after it")
	}
}

// A run deleted puts what it took back as pending, by its ask, for the
// agent's next run.
func TestARunDeletedLeavesItsAskPending(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newStreamFixture(t, s)
	a := createRun(t, s, f.runFixture)
	m := f.say(t, s, "status?", false)
	askOf(t, s, m, a.ID)
	consume(t, s, a.ID, &m)
	exec(t, s, `DELETE FROM runs WHERE id = $1`, a.ID)
	if n := scalar[int](t, s, `SELECT count(*) FROM message_asks WHERE message_id = $1 AND consumed_by IS NULL`, m); n != 1 {
		t.Errorf("%d pending asks after the run went, want 1", n)
	}
}

// Whether a message asks whoever answers here: the agent it was asked of, in
// this conversation; not another agent, nor the builder.
func TestWhetherAMessageAsksItsAnswerer(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newStreamFixture(t, s)
	a := createRun(t, s, f.runFixture)
	m := f.say(t, s, "status?", false)
	askOf(t, s, m, a.ID)
	other := insertAgent(t, s, f.team, "auditor")
	for _, c := range []struct {
		name    string
		agent   *uuid.UUID
		builder bool
		want    bool
	}{
		{"its agent", &f.agent, false, true},
		{"another agent", &other, false, false},
		{"the builder", nil, true, false},
	} {
		got, err := s.MessageAsksAnswerer(t.Context(), db.MessageAsksAnswererParams{
			MessageID: m, SessionID: f.session, AgentID: c.agent, Builder: c.builder,
		})
		if err != nil || got != c.want {
			t.Errorf("%s: asked = %v, %v; want %v", c.name, got, err, c.want)
		}
	}
}

// Two runs of one tree taking at once take each ask once.
func TestTwoRunsOfOneTreeTakeAnAskOnce(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	c := newConversation(t, s, "tree-takes")
	root := c.working(t, s, "m1")
	child := delegateOf(t, s, root, "billing")
	m := c.says(t, s, "m2", "status?")
	askOf(t, s, m, root.ID)
	took := make(chan int64, 2)
	for _, run := range []uuid.UUID{root.ID, child} {
		go func() {
			n, err := s.ConsumeMessages(t.Context(), db.ConsumeMessagesParams{RunID: run, Only: &m})
			if err != nil {
				t.Error(err)
			}
			took <- n
		}()
	}
	if total := <-took + <-took; total != 1 {
		t.Errorf("taken %d times, want once", total)
	}
}

// In a builder's conversation the builder is who a message asks: asked of
// it, the message asks the builder, not the conversation's agent.
func TestWhetherAMessageAsksTheBuilder(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newStreamFixture(t, s)
	exec(t, s, `UPDATE sessions SET builder = true WHERE id = $1`, f.session)
	m := f.say(t, s, "build me a page", false)
	b := channelRunFor(t, s, f, m)
	if !b.Builder {
		t.Fatalf("run = %+v, want the builder's", b)
	}
	askOf(t, s, m, b.ID)
	for _, c := range []struct {
		name    string
		agent   *uuid.UUID
		builder bool
		want    bool
	}{
		{"the builder", nil, true, true},
		{"the conversation's agent", &f.agent, false, false},
	} {
		got, err := s.MessageAsksAnswerer(t.Context(), db.MessageAsksAnswererParams{
			MessageID: m, SessionID: f.session, AgentID: c.agent, Builder: c.builder,
		})
		if err != nil || got != c.want {
			t.Errorf("%s: asked = %v, %v; want %v", c.name, got, err, c.want)
		}
	}
}

// A message from before message_asks asked its answerer when it asked
// anyone then (asks, or a run took it): a channel had one bot, so a retry of
// it after the deploy is the retry it is. One that asked no one, asks no one.
func TestAMessageFromBeforeAskedItsAnswerer(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newStreamFixture(t, s)
	a := createRun(t, s, f.runFixture)
	asked := f.say(t, s, "asked then", true)
	taken := f.say(t, s, "taken then", false)
	if _, err := s.pool.Exec(t.Context(), `UPDATE messages SET consumed_by = $1 WHERE id = $2`, a.ID, taken); err != nil {
		t.Fatal(err)
	}
	quiet := f.say(t, s, "asked no one", false)
	other := insertAgent(t, s, f.team, "auditor")
	for _, c := range []struct {
		name    string
		message uuid.UUID
		agent   *uuid.UUID
		builder bool
		want    bool
	}{
		{name: "asked", message: asked, agent: &f.agent, want: true},
		{name: "taken by a run", message: taken, agent: &f.agent, want: true},
		{name: "asked, of another agent", message: asked, agent: &other, want: true},
		{name: "asked, of the builder", message: asked, builder: true, want: true},
		{name: "asked no one", message: quiet, agent: &f.agent, want: false},
		{name: "not there", message: uuid.New(), agent: &f.agent, want: false},
	} {
		arg := db.MessageAsksAnswererParams{MessageID: c.message, SessionID: f.session, AgentID: c.agent, Builder: c.builder}
		got, err := s.MessageAsksAnswerer(t.Context(), arg)
		if err != nil || got != c.want {
			t.Errorf("%s: asked = %v, %v; want %v", c.name, got, err, c.want)
		}
	}
}
