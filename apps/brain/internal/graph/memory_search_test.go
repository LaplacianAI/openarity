package graph

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func (w *world) searchMemories(team uuid.UUID, agent *uuid.UUID, model, query string, limit int) []string {
	w.t.Helper()
	hits, err := w.graph.SearchMemories(w.t.Context(), team, MemorySearch{
		Vector: vectorOf(testModel, query), Model: model, Agent: agent,
		Today: time.Now().UTC().Format(time.DateOnly), Limit: limit,
	})
	if err != nil {
		w.t.Fatalf("SearchMemories: %v", err)
	}
	names := make([]string, len(hits))
	for i, h := range hits {
		names[i] = w.names[h.ID]
		if i == 0 && (h.Text == "" || h.Scope == "") {
			w.t.Errorf("the best hit %+v has no text or scope", h)
		}
	}
	return names
}

// A run finds the team's memories and its own agent's, best first: not
// another agent's, not an always memory (in its prompt already), not one past
// its end date. One with no agent of its own, the built-in hub, finds the
// team's alone.
func TestAMemorySearchFindsTheTeamsAndItsOwnAgents(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	o := w.owners()
	reviewer := w.agent(o.team, "reviewer", "Reviews pull requests")
	o.agentMemory(w, "repo", "The deploy repo is infra-live.")
	o.teamMemory(w, "cloud", "Prod is on GCP.")
	w.remember("theirs", db.InsertMemoryParams{TeamID: o.team.ID, Scope: "agent", AgentID: &reviewer.ID, Text: "Review within a day."})
	w.remember("always", db.InsertMemoryParams{TeamID: o.team.ID, Scope: "team", Text: "Sign off as Acme.", Always: true})
	past := pgtype.Date{Time: time.Now().UTC().AddDate(0, 0, -1), Valid: true}
	w.remember("ended", db.InsertMemoryParams{TeamID: o.team.ID, Scope: "team", Text: "Deploys are frozen.", ValidUntil: past})
	today := pgtype.Date{Time: time.Now().UTC(), Valid: true}
	w.remember("today", db.InsertMemoryParams{TeamID: o.team.ID, Scope: "team", Text: "Standup is late today.", ValidUntil: today})
	o.personMemory(w, "ist", "Works in IST.")
	w.drained()

	got := w.searchMemories(o.team.ID, &o.agent.ID, testModel, "The deploy repo is infra-live.", 10)
	if got[0] != "repo" {
		t.Errorf("the best match is %s, want the memory searched for", got[0])
	}
	if slices.Sort(got); !slices.Equal(got, []string{"cloud", "repo", "today"}) {
		t.Errorf("found %v, want the team's and the agent's searchable memories", got)
	}
	if got := w.searchMemories(o.team.ID, nil, testModel, "Prod is on GCP.", 10); !slices.Equal(slices.Sorted(slices.Values(got)), []string{"cloud", "today"}) {
		t.Errorf("a run with no agent found %v, want the team's alone", got)
	}
	if got := w.searchMemories(o.team.ID, &o.agent.ID, testModel, "Prod is on GCP.", 1); !slices.Equal(got, []string{"cloud"}) {
		t.Errorf("a limit of 1 found %v, want the best", got)
	}
	if got := w.searchMemories(o.team.ID, &o.agent.ID, "another-model", "Prod is on GCP.", 10); len(got) != 0 {
		t.Errorf("another model's query found %v, whose vectors cannot be compared", got)
	}
}

func TestAMemorySearchOfAnotherTeamFindsNothingOfThisOne(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	o := w.owners()
	o.teamMemory(w, "cloud", "Prod is on GCP.")
	other := w.team("globex")
	w.drained()

	if got := w.searchMemories(other.ID, nil, testModel, "Prod is on GCP.", 10); len(got) != 0 {
		t.Errorf("another team's search found %v", got)
	}
}
