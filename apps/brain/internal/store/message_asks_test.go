package store

import (
	"slices"
	"strings"
	"testing"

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
