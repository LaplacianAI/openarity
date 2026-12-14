package store

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func catchUpOf(t *testing.T, s *Store, run uuid.UUID) ([]string, int64) {
	t.Helper()
	rows, err := s.CatchUp(t.Context(), run)
	if err != nil {
		t.Fatalf("CatchUp: %v", err)
	}
	var got []string
	var total int64
	for _, r := range rows {
		mark := ""
		if r.Mine {
			mark = " (mine)"
		}
		got = append(got, r.Who+mark+": "+r.Text)
		total = r.Total
	}
	return got, total
}

// A run is caught up on what was said since its agent last worked in the
// conversation: other people's messages and other agents' posts after the
// last event of its agent's previous run there, never what that run already
// saw. An agent new to the conversation reads it from the start.
func TestACatchUpIsWhatWasSaidSinceTheAgentLastWorkedHere(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	f.sayAs(t, s, "Priya", "", "compare A and B")
	first := createRun(t, s, f.runFixture)
	claim(t, s, first.ID, "w1")
	posted(t, s, first, "w1", "said", "looking")
	f.ended(t, s, first, "w1", "succeeded", "A is cheaper")
	f.sayAs(t, s, "Raj", "", "over a year?")
	other := beside(t, s, f.runFixture)
	claim(t, s, other.ID, "w2")
	f.ended(t, s, other, "w2", "succeeded", "B over a year")
	f.sayAs(t, s, "Priya", "", "so which?")

	next := createRun(t, s, f.runFixture)
	got, total := catchUpOf(t, s, next.ID)
	want := []string{"Priya: so which?", other.AgentName + ": B over a year", "Raj: over a year?"}
	if !slices.Equal(got, want) || total != 3 {
		t.Errorf("catch-up = %q (total %d), want %q: since the agent's last run, newest first", got, total, want)
	}

	stranger := runOf(t, s, f.runFixture, insertAgent(t, s, f.team, "auditor"))
	got, total = catchUpOf(t, s, stranger.ID)
	if total != 6 || len(got) != 6 || got[5] != "Priya: compare A and B" {
		t.Errorf("a new agent's catch-up = %q (total %d); want the whole conversation", got, total)
	}
}

// A run's own message, and the messages it took as its input, are its input
// and not its catch-up; a message after the run was made reaches it as a
// steer, so it is left out too.
func TestACatchUpLeavesOutTheRunsOwnInput(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	f.sayAs(t, s, "Priya", "", "earlier")
	own := f.say(t, s, "the question", true)
	taken := f.say(t, s, "and this too", true)
	r, err := s.CreateChannelRun(t.Context(), db.CreateChannelRunParams{
		ID: uuid.New(), TeamID: f.team, SessionID: f.session, Input: "the question", MessageID: &own,
	})
	if err != nil {
		t.Fatalf("CreateChannelRun: %v", err)
	}
	if _, err := s.ConsumeMessages(t.Context(), db.ConsumeMessagesParams{RunID: r.ID, Only: &taken}); err != nil {
		t.Fatal(err)
	}
	f.sayAs(t, s, "Raj", "", "a steer, later")

	if got, total := catchUpOf(t, s, r.ID); !slices.Equal(got, []string{"Priya: earlier"}) || total != 1 {
		t.Errorf("catch-up = %q (total %d), want only what came before and was not its input", got, total)
	}
}

// What the run's own agent posted, as a delegate in another agent's run, is
// marked its own.
func TestACatchUpMarksTheAgentsOwnPosts(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	root := beside(t, s, f.runFixture)
	claim(t, s, root.ID, "w1")
	child := mustStartChild(t, s, root, f.agent, "c1")
	posted(t, s, child, "w1", "said", "from me, delegated")
	posted(t, s, root, "w1", "said", "from the other")

	got, _ := catchUpOf(t, s, createRun(t, s, f.runFixture).ID)
	want := []string{root.AgentName + ": from the other", child.AgentName + " (mine): from me, delegated"}
	if !slices.Equal(got, want) {
		t.Errorf("catch-up = %q, want %q", got, want)
	}
}

// Who is here: the people who wrote and the agents that posted, newest
// first, at most as many of each as asked with how many there are, and the
// run's own agent marked, the built-in orchestrator by what it is rather
// than by its name.
func TestParticipantsAreWhoWroteAndPosted(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newStreamFixture(t, s)
	for _, name := range []string{"Asha", "Priya", "Raj"} {
		f.sayAs(t, s, name, "", "hello from "+name)
	}
	hub := hubRun(t, s, f.runFixture)
	claim(t, s, hub.ID, "w1")
	posted(t, s, hub, "w1", "said", "on it")
	f.ended(t, s, hub, "w1", "succeeded", "done")
	named := insertAgent(t, s, f.team, "orchestrator")
	impostor := runOf(t, s, f.runFixture, named)
	claim(t, s, impostor.ID, "w2")
	f.ended(t, s, impostor, "w2", "succeeded", "me too")

	next := hubRun(t, s, f.runFixture)
	rows, err := s.Participants(t.Context(), db.ParticipantsParams{RunID: next.ID, PerKind: 2})
	if err != nil {
		t.Fatalf("Participants: %v", err)
	}
	var got []string
	for _, r := range rows {
		mark := ""
		if r.Mine {
			mark = "*"
		}
		got = append(got, r.Kind+":"+r.Name+mark+":"+string(rune('0'+r.Total)))
	}
	want := []string{"person:Raj:3", "person:Priya:3", "agent:orchestrator:2", "agent:orchestrator*:2"}
	if !slices.Equal(got, want) {
		t.Errorf("participants = %q, want %q: newest first, two of each, the built-in marked and the namesake not", got, want)
	}
}
