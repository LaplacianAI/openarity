package store

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// runOf starts a top-level run of agent in the fixture's conversation, as
// POST /runs naming it does.
func runOf(t *testing.T, s *Store, f runFixture, agent uuid.UUID) db.Run {
	t.Helper()
	r, err := s.CreateRun(t.Context(), db.CreateRunParams{
		ID: uuid.New(), SessionID: f.session, Input: "look into it", AgentID: agent, TeamID: f.team,
	})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	return r
}

// beside is a top-level run of another agent of the fixture's team: it may
// work in the conversation beside the fixture agent's, as each agent keeps a
// transcript of its own there.
func beside(t *testing.T, s *Store, f runFixture) db.Run {
	t.Helper()
	return runOf(t, s, f, insertAgent(t, s, f.team, "agent-"+uuid.NewString()[:8]))
}

// anotherHub makes a fresh agent the team's hub, so the conversation's next
// channel run is that agent's, beside any the old hub has working.
func anotherHub(t *testing.T, s *Store, c conversation) {
	t.Helper()
	hub := insertAgent(t, s, c.team, "hub-"+uuid.NewString()[:8])
	setHub(t, s, c.team, &hub)
}

func transcriptKey(session uuid.UUID, agent string) string {
	return "session:" + session.String() + ":agent:" + agent
}

func settle(t *testing.T, s *Store, run uuid.UUID) {
	t.Helper()
	if _, err := s.pool.Exec(t.Context(),
		`UPDATE runs SET status = 'succeeded', finished_at = now() WHERE id = $1`, run); err != nil {
		t.Fatal(err)
	}
}

// Two agents in one conversation each keep a transcript of their own, and
// both may work at once: neither reads what the other did, and a message to
// one is not taken by the other.
func TestEachAgentKeepsItsOwnTranscript(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	writer := insertAgent(t, s, f.team, "writer")

	a := runOf(t, s, f, f.agent)
	b := runOf(t, s, f, writer)
	if a.Transcript == nil || *a.Transcript != transcriptKey(f.session, f.agent.String()) {
		t.Errorf("the first agent's transcript is %v; want its own", deref(a.Transcript))
	}
	if b.Transcript == nil || *b.Transcript != transcriptKey(f.session, writer.String()) {
		t.Errorf("the second agent's transcript is %v; want its own", deref(b.Transcript))
	}

	addSteer(t, s, a.ID, "for the first")
	addSteer(t, s, b.ID, "for the second")
	if got := steersAt(t, s, *a.Transcript); len(got) != 1 || got[0] != "for the first" {
		t.Errorf("the first agent's steers are %q; want only its own", got)
	}
	if got := steersAt(t, s, *b.Transcript); len(got) != 1 || got[0] != "for the second" {
		t.Errorf("the second agent's steers are %q; want only its own", got)
	}
}

// An agent's next run in a conversation carries on its transcript.
func TestAnAgentsNextRunContinuesItsTranscript(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")

	first := runOf(t, s, f, f.agent)
	settle(t, s, first.ID)
	next := runOf(t, s, f, f.agent)
	if first.Transcript == nil || next.Transcript == nil || *next.Transcript != *first.Transcript {
		t.Errorf("transcripts %v then %v; want the same one", deref(first.Transcript), deref(next.Transcript))
	}
}

// A conversation from before keeps its transcript with the agent that last
// answered there, so it carries on with all it did; an agent that answered
// earlier, or never, starts one of its own.
func TestAnOldConversationStaysWithItsLastAgent(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	earlier := insertAgent(t, s, f.team, "writer")
	stranger := insertAgent(t, s, f.team, "auditor")
	old := "session:" + f.session.String()
	for _, agent := range []uuid.UUID{earlier, f.agent} {
		if _, err := s.pool.Exec(t.Context(), `
			INSERT INTO runs (id, team_id, session_id, root_run_id, agent_id, agent_name, input, status, finished_at, transcript, created_at)
			SELECT g, $1, $2, g, $3, 'old', 'before', 'succeeded', now(), $4, clock_timestamp()
			FROM gen_random_uuid() g`, f.team, f.session, agent, old); err != nil {
			t.Fatal(err)
		}
	}

	if r := runOf(t, s, f, f.agent); r.Transcript == nil || *r.Transcript != old {
		t.Errorf("the last agent's transcript is %v; want the conversation's, %s", deref(r.Transcript), old)
	}
	if r := runOf(t, s, f, earlier); r.Transcript == nil || *r.Transcript != transcriptKey(f.session, earlier.String()) {
		t.Errorf("an agent that answered earlier got %v; want its own", deref(r.Transcript))
	}
	if r := runOf(t, s, f, stranger); r.Transcript == nil || *r.Transcript != transcriptKey(f.session, stranger.String()) {
		t.Errorf("a new agent got %v; want its own", deref(r.Transcript))
	}
}

// A team that changes its hub agent hands the conversation's next hub run to
// the new agent's own transcript, not the old agent's; the built-in
// orchestrator is named orchestrator.
func TestAHubChangeStartsTheNewAgentsOwnTranscript(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")

	builtIn := hubRun(t, s, f)
	if builtIn.Transcript == nil || *builtIn.Transcript != transcriptKey(f.session, "orchestrator") {
		t.Errorf("the orchestrator's transcript is %v; want its own, named orchestrator", deref(builtIn.Transcript))
	}
	settle(t, s, builtIn.ID)
	setHub(t, s, f.team, &f.agent)
	chosen := hubRun(t, s, f)
	if chosen.Transcript == nil || *chosen.Transcript != transcriptKey(f.session, f.agent.String()) {
		t.Errorf("the new hub agent's transcript is %v; want its own", deref(chosen.Transcript))
	}
	settle(t, s, chosen.ID)
	// The same agent named directly is the same transcript as by the hub.
	if named := runOf(t, s, f, f.agent); named.Transcript == nil || *named.Transcript != *chosen.Transcript {
		t.Errorf("named directly it got %v; want the hub's run's %v", deref(named.Transcript), deref(chosen.Transcript))
	}
}

// A transcript has one writer: a second working run on it is refused by the
// database, whichever path makes it.
func TestASecondWorkingRunOnATranscriptIsRefused(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	runOf(t, s, f, f.agent)

	_, err := s.CreateRun(t.Context(), db.CreateRunParams{
		ID: uuid.New(), SessionID: f.session, Input: "again", AgentID: f.agent, TeamID: f.team,
	})
	wantPGCode(t, err, uniqueViolation, "a second working run on one transcript")
}

// ActiveAgentRun is the working run of the agent asked for, the hub's when
// none is named, and never another agent's.
func TestActiveAgentRunIsThatAgentsOwn(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	writer := insertAgent(t, s, f.team, "writer")
	setHub(t, s, f.team, &f.agent)
	r := runOf(t, s, f, f.agent)

	active := func(agent *uuid.UUID) (uuid.UUID, error) {
		return s.ActiveAgentRun(t.Context(), db.ActiveAgentRunParams{SessionID: f.session, AgentID: agent, TeamID: f.team})
	}
	if got, err := active(&f.agent); err != nil || got != r.ID {
		t.Errorf("ActiveAgentRun(its agent) = %s, %v; want %s", got, err, r.ID)
	}
	if got, err := active(nil); err != nil || got != r.ID {
		t.Errorf("ActiveAgentRun(the hub, which is that agent) = %s, %v; want %s", got, err, r.ID)
	}
	if got, err := active(&writer); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("ActiveAgentRun(another agent) = %s, %v; want no row", got, err)
	}
}

// A channel run is told what was said since its own transcript's previous
// run, not since another agent's: what the conversation said while another
// agent was the hub is in that agent's transcript, not in this one.
func TestAnotherAgentsRunDoesNotCutTheHistoryShort(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	c := newConversation(t, s, "hub-away")

	first := c.says(t, s, "m-1", "@bot is the export done?")
	r1, err := c.startRun(t, s.Queries, &first, "@bot is the export done?")
	if err != nil {
		t.Fatalf("CreateChannelRun: %v", err)
	}
	settle(t, s, r1.ID)
	c.says(t, s, "m-2", "the export is late again")

	away := insertAgent(t, s, c.team, "away")
	setHub(t, s, c.team, &away)
	other := c.says(t, s, "m-3", "@bot who owns the cron?")
	r2, err := c.startRun(t, s.Queries, &other, "@bot who owns the cron?")
	if err != nil {
		t.Fatalf("CreateChannelRun: %v", err)
	}
	settle(t, s, r2.ID)
	c.says(t, s, "m-4", "it was the cron")

	setHub(t, s, c.team, nil)
	own := c.says(t, s, "m-5", "@bot why?")
	r3, err := c.startRun(t, s.Queries, &own, "@bot why?")
	if err != nil {
		t.Fatalf("CreateChannelRun: %v", err)
	}
	if r3.Transcript == nil || r1.Transcript == nil || *r3.Transcript != *r1.Transcript {
		t.Fatalf("the hub's runs are on %v and %v; want one transcript", deref(r1.Transcript), deref(r3.Transcript))
	}

	var before time.Time
	if err := s.pool.QueryRow(t.Context(), `SELECT clock_timestamp()`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	said, err := s.ListMessagesSinceLastRun(t.Context(), db.ListMessagesSinceLastRunParams{
		SessionID: c.session.ID, Before: before, OwnMessage: &own, RunID: r3.ID, Turns: 10,
	})
	if err != nil {
		t.Fatalf("ListMessagesSinceLastRun: %v", err)
	}
	var got []string
	for _, m := range said {
		got = append(got, m.Text)
	}
	want := []string{"it was the cron", "@bot who owns the cron?", "the export is late again"}
	if !slices.Equal(got, want) {
		t.Errorf("said = %q, want %q: since this transcript's last run, through the other agent's", got, want)
	}
}

// The builder answers a builder conversation under a transcript of its own,
// named for it, never for the hub agent the conversation would otherwise
// have.
func TestTheBuilderKeepsItsOwnTranscript(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	c := newConversation(t, s, "build")
	hub := insertAgent(t, s, c.team, "lead")
	setHub(t, s, c.team, &hub)
	if _, err := s.pool.Exec(t.Context(), `UPDATE sessions SET builder = true WHERE id = $1`, c.session.ID); err != nil {
		t.Fatal(err)
	}
	m := c.says(t, s, "b-1", "make me an agent")
	r, err := c.startRun(t, s.Queries, &m, "make me an agent")
	if err != nil {
		t.Fatalf("CreateChannelRun: %v", err)
	}
	if want := transcriptKey(c.session.ID, "builder"); r.Transcript == nil || *r.Transcript != want {
		t.Errorf("the builder's transcript is %v; want %s", deref(r.Transcript), want)
	}
}

// A delegate keeps no transcript of its own, so it works beside its parent,
// and beside another delegate of it, without the one-writer rule refusing it.
func TestDelegatesWorkBesideTheirParent(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	parent := runOf(t, s, f, f.agent)
	claim(t, s, parent.ID, "w1")
	for _, call := range []string{"c1", "c2"} {
		if c := mustStartChild(t, s, parent, f.agent, call); c.Transcript != nil {
			t.Errorf("delegate %s has transcript %s; want none of its own", call, *c.Transcript)
		}
	}
}

// legacyRun is a finished top-level run on the conversation's old shared key,
// as every run had before each agent kept its own.
func legacyRun(t *testing.T, s *Store, f runFixture, agent *uuid.UUID, name string, hub bool) {
	t.Helper()
	if _, err := s.pool.Exec(t.Context(), `
		INSERT INTO runs (id, team_id, session_id, root_run_id, agent_id, agent_name, hub, input, status, finished_at, transcript)
		SELECT g, $1, $2, g, $3, $4, $5, 'before', 'succeeded', now(), 'session:' || $2::uuid::text
		FROM gen_random_uuid() g`, f.team, f.session, agent, name, hub); err != nil {
		t.Fatal(err)
	}
}

// An old key whose agent was deleted is kept by nobody, whatever the deleted
// agent was named: an agent named for a built-in does not hand its history to
// that built-in. A deleted hub agent's is the orchestrator's, the hub after it.
func TestAnOldKeyWhoseAgentIsGone(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	old := func(f runFixture) string { return "session:" + f.session.String() }

	named := newRunFixture(t, s, "named")
	legacyRun(t, s, named, nil, "orchestrator", false)
	if r := hubRun(t, s, named); r.Transcript == nil || *r.Transcript != transcriptKey(named.session, "orchestrator") {
		t.Errorf("the orchestrator took %v; want its own, not a deleted agent's named like it", deref(r.Transcript))
	}
	if r := runOf(t, s, named, named.agent); r.Transcript == nil || *r.Transcript == old(named) {
		t.Errorf("another agent took the old key %v; want nobody to", deref(r.Transcript))
	}

	hubGone := newRunFixture(t, s, "hub-gone")
	legacyRun(t, s, hubGone, nil, "lead", true)
	if r := hubRun(t, s, hubGone); r.Transcript == nil || *r.Transcript != old(hubGone) {
		t.Errorf("the orchestrator got %v; want the deleted hub's %s, as the hub after it", deref(r.Transcript), old(hubGone))
	}
}
