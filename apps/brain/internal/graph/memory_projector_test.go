package graph

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Memories reach the graph as agents and skills do, through the outbox, but
// only an agent's and the team's: a run's search reads the graph, and a
// person's or a conversation's memory is read only by a run for them. Those
// two are embedded into memory_embeddings instead.

type memoryOwners struct {
	team         db.Team
	agent        db.Agent
	person, conv uuid.UUID
}

func (w *world) owners() memoryOwners {
	w.t.Helper()

	o := memoryOwners{team: w.team("acme")}
	o.agent = w.agent(o.team, "deployer", "Ships releases")
	w.must(w.sql.QueryRow(w.t.Context(),
		`INSERT INTO users (issuer, subject) VALUES ('dev', $1) RETURNING id`, uuid.NewString()).Scan(&o.person))
	var ch uuid.UUID
	w.must(w.sql.QueryRow(w.t.Context(),
		`INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'Acme') RETURNING id`, o.team.ID).Scan(&ch))
	w.must(w.sql.QueryRow(w.t.Context(),
		`INSERT INTO sessions (team_id, channel_id, provider_ref, kind) VALUES ($1, $2, 'C1', 'group') RETURNING id`,
		o.team.ID, ch).Scan(&o.conv))
	return o
}

// remember stores one active memory, as the memory package's add does.
func (w *world) remember(name string, p db.InsertMemoryParams) db.Memory {
	w.t.Helper()

	if p.Source == "" {
		p.Source = "person"
	}
	m, err := w.store.InsertMemory(w.t.Context(), p)
	if err != nil {
		w.t.Fatalf("InsertMemory %s: %v", name, err)
	}
	w.names[m.ID] = name
	return m
}

func (o memoryOwners) agentMemory(w *world, name, text string) db.Memory {
	return w.remember(name, db.InsertMemoryParams{TeamID: o.team.ID, Scope: "agent", AgentID: &o.agent.ID, Text: text})
}

// agentMemoryOf and teamMemoryOf make a memory named for a test case.
func (o memoryOwners) agentMemoryOf(w *world) func(string) db.Memory {
	return func(name string) db.Memory { return o.agentMemory(w, name, "The deploy repo is infra-live.") }
}

func (o memoryOwners) teamMemoryOf(w *world) func(string) db.Memory {
	return func(name string) db.Memory { return o.teamMemory(w, name, "Prod is on GCP.") }
}

func (o memoryOwners) teamMemory(w *world, name, text string) db.Memory {
	return w.remember(name, db.InsertMemoryParams{TeamID: o.team.ID, Scope: "team", Text: text})
}

func (o memoryOwners) personMemory(w *world, name, text string) db.Memory {
	return w.remember(name, db.InsertMemoryParams{TeamID: o.team.ID, Scope: "user", UserID: &o.person, Text: text})
}

func (o memoryOwners) convMemory(w *world, name, text string) db.Memory {
	return w.remember(name, db.InsertMemoryParams{TeamID: o.team.ID, Scope: "conversation", SessionID: &o.conv, Text: text})
}

// embedding is a memory's row in memory_embeddings, or found false.
func (w *world) embedding(id uuid.UUID) (model string, vector []float32, found bool) {
	w.t.Helper()

	err := w.sql.QueryRow(w.t.Context(),
		"SELECT model, embedding FROM memory_embeddings WHERE memory_id = $1", id).Scan(&model, &vector)
	if err != nil {
		return "", nil, false
	}
	return model, vector, true
}

func TestAnAgentsAndTheTeamsMemoriesAreNodes(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	o := w.owners()
	repo := o.agentMemory(w, "repo", "The deploy repo is infra-live.")
	until := pgtype.Date{Time: time.Date(2027, 1, 31, 0, 0, 0, 0, time.UTC), Valid: true}
	cloud := w.remember("cloud", db.InsertMemoryParams{
		TeamID: o.team.ID, Scope: "team", Text: "Prod is on GCP.", Always: true, ValidUntil: until,
	})
	w.drained()

	s := w.wantGraph(o.team.ID,
		[]string{"Team:acme", "Agent:deployer", "Memory:repo", "Memory:cloud"},
		[]string{"Team:acme OWNS Agent:deployer", "Agent:deployer REMEMBERS Memory:repo", "Team:acme OWNS Memory:cloud"})

	for id, want := range map[uuid.UUID]map[string]any{
		repo.ID:  {"text": "The deploy repo is infra-live.", "scope": "agent", "always": false, "agent_id": o.agent.ID.String()},
		cloud.ID: {"text": "Prod is on GCP.", "scope": "team", "always": true, "valid_until": "2027-01-31"},
	} {
		got := find(t, s, id).Props
		if len(got) != len(want) {
			t.Errorf("%s has the properties %v, want %v", w.names[id], got, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s.%s = %v, want %v", w.names[id], k, got[k], v)
			}
		}
	}
	// The memory's text alone is embedded: it has no name to add.
	w.wantVector(find(t, s, repo.ID), testModel, "The deploy repo is infra-live.")
	w.wantVector(find(t, s, cloud.ID), testModel, "Prod is on GCP.")
}

func TestAPersonsAndAConversationsMemoriesNeverReachTheGraph(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	o := w.owners()
	ist := o.personMemory(w, "ist", "Works in IST.")
	english := o.convMemory(w, "english", "Post summaries in English.")
	w.drained()

	s := w.snapshot(o.team.ID)
	for _, n := range s.Nodes {
		if n.Label == LabelMemory {
			t.Errorf("the graph holds the memory %s, which only its own runs may read", w.names[n.ID])
		}
	}
	for id, text := range map[uuid.UUID]string{ist.ID: "Works in IST.", english.ID: "Post summaries in English."} {
		model, vector, found := w.embedding(id)
		if !found || model != testModel || !slices.Equal(vector, vectorOf(testModel, text)) {
			t.Errorf("%s is embedded as %q %v (found %v), want the vector of %q", w.names[id], model, vector, found, text)
		}
	}
}

func TestAMemoryNoLongerActiveLeavesBoth(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	o := w.owners()
	old := o.agentMemory(w, "old", "The deploy repo is infra.")
	dropped := o.teamMemory(w, "dropped", "Standup is at 10.")
	ist := o.personMemory(w, "ist", "Works in IST.")
	w.drained()

	// An edit: the old row is replaced, a new one replaces it.
	w.exec("UPDATE memories SET status = 'replaced' WHERE id = $1", old.ID)
	w.remember("fresh", db.InsertMemoryParams{
		TeamID: o.team.ID, Scope: "agent", AgentID: &o.agent.ID, Text: "The deploy repo is infra-live.", Replaces: &old.ID,
	})
	w.exec("UPDATE memories SET status = 'dropped' WHERE id = ANY($1)", []uuid.UUID{dropped.ID, ist.ID})
	w.drained()

	w.wantGraph(o.team.ID,
		[]string{"Team:acme", "Agent:deployer", "Memory:fresh"},
		[]string{"Team:acme OWNS Agent:deployer", "Agent:deployer REMEMBERS Memory:fresh"})
	if _, _, found := w.embedding(ist.ID); found {
		t.Error("a dropped person's memory keeps its embedding")
	}
}

func TestADeletedAgentsMemoriesLeaveTheGraph(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	o := w.owners()
	o.agentMemory(w, "repo", "The deploy repo is infra-live.")
	o.teamMemory(w, "cloud", "Prod is on GCP.")
	w.drained()

	w.exec("DELETE FROM agents WHERE id = $1", o.agent.ID)
	w.drained()

	w.wantGraph(o.team.ID,
		[]string{"Team:acme", "Memory:cloud"},
		[]string{"Team:acme OWNS Memory:cloud"})
}

// A prompt touches used_at on every run, and a moved sender carries user_id;
// neither changes a node or a vector, so neither is drained.
func TestTouchingOrCarryingAMemoryNamesNothing(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	o := w.owners()
	repo := o.agentMemory(w, "repo", "The deploy repo is infra-live.")
	ist := o.personMemory(w, "ist", "Works in IST.")
	w.drained()

	var to uuid.UUID
	w.must(w.sql.QueryRow(t.Context(),
		`INSERT INTO users (issuer, subject) VALUES ('dev', $1) RETURNING id`, uuid.NewString()).Scan(&to))
	w.exec("UPDATE memories SET used_at = now() WHERE id = ANY($1)", []uuid.UUID{repo.ID, ist.ID})
	w.exec("UPDATE memories SET user_id = $1, changed_by = $1 WHERE id = $2", to, ist.ID)
	if n := w.outstanding(); n != 0 {
		t.Errorf("touching and carrying named %d memories in the outbox, want none", n)
	}
}

// Every column the projector reads names the memory when it alone changes. A
// fresh memory each case, so one case's change is never another's start.
func TestChangingWhatIsProjectedNamesTheMemory(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	o := w.owners()
	reviewer := w.agent(o.team, "reviewer", "Reviews pull requests")

	for _, c := range []struct {
		name      string
		newMemory func(name string) db.Memory
		set       string
		arg       any
	}{
		{"text", o.agentMemoryOf(w), "text = $2", "The deploy repo is infra-prod."},
		{"always", o.agentMemoryOf(w), "always = $2", true},
		{"valid_until", o.agentMemoryOf(w), "valid_until = $2", "2027-01-31"},
		{"status", o.agentMemoryOf(w), "status = $2", "dropped"},
		// From the team's to a person's: user_id is not watched, so scope
		// alone names it.
		{"scope", o.teamMemoryOf(w), "scope = 'user', user_id = $2", o.person},
		{"agent_id", o.agentMemoryOf(w), "agent_id = $2", reviewer.ID},
	} {
		// Not parallel: the cases share one world and its outbox.
		t.Run(c.name, func(t *testing.T) {
			m := c.newMemory(c.name)
			w.exec("DELETE FROM graph_outbox")
			w.exec("UPDATE memories SET "+c.set+" WHERE id = $1", m.ID, c.arg)
			if n := w.outstanding(); n != 1 {
				t.Errorf("changing %s named %d rows, want the memory once", c.name, n)
			}
		})
	}
}

// A memory whose scope or agent changed leaves where it was: a person's text
// never stays in the team's graph, and a node keeps one owner.
func TestAMovedMemoryLeavesWhereItWas(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	o := w.owners()
	reviewer := w.agent(o.team, "reviewer", "Reviews pull requests")
	toPerson := o.agentMemory(w, "to-person", "Works in IST.")
	toAgent := o.personMemory(w, "to-agent", "The deploy repo is infra-live.")
	toTeam := o.agentMemory(w, "to-team", "Prod is on GCP.")
	toReviewer := o.agentMemory(w, "to-reviewer", "Review within a day.")
	teamToAgent := o.teamMemory(w, "team-to-agent", "Tag every release.")
	teamToPerson := o.teamMemory(w, "team-to-person", "Prefers short answers.")
	w.drained()

	w.exec("UPDATE memories SET scope = 'user', agent_id = NULL, user_id = $2 WHERE id = $1", toPerson.ID, o.person)
	w.exec("UPDATE memories SET scope = 'agent', user_id = NULL, agent_id = $2 WHERE id = $1", toAgent.ID, o.agent.ID)
	w.exec("UPDATE memories SET scope = 'team', agent_id = NULL WHERE id = $1", toTeam.ID)
	w.exec("UPDATE memories SET agent_id = $2 WHERE id = $1", toReviewer.ID, reviewer.ID)
	w.exec("UPDATE memories SET scope = 'agent', agent_id = $2 WHERE id = $1", teamToAgent.ID, o.agent.ID)
	w.exec("UPDATE memories SET scope = 'user', user_id = $2 WHERE id = $1", teamToPerson.ID, o.person)
	w.drained()

	w.wantGraph(o.team.ID,
		[]string{
			"Team:acme", "Agent:deployer", "Agent:reviewer",
			"Memory:to-agent", "Memory:to-team", "Memory:to-reviewer", "Memory:team-to-agent",
		},
		[]string{
			"Team:acme OWNS Agent:deployer", "Team:acme OWNS Agent:reviewer",
			"Agent:deployer REMEMBERS Memory:to-agent", "Team:acme OWNS Memory:to-team",
			"Agent:reviewer REMEMBERS Memory:to-reviewer", "Agent:deployer REMEMBERS Memory:team-to-agent",
		})
	for _, m := range []db.Memory{toPerson, teamToPerson} {
		if _, _, found := w.embedding(m.ID); !found {
			t.Errorf("%s, moved to a person, is not embedded", w.names[m.ID])
		}
	}
	if _, _, found := w.embedding(toAgent.ID); found {
		t.Error("the memory moved to an agent keeps its row in memory_embeddings")
	}
}

// A memory moved and then dropped before one drain is drained once, as it
// ends: dropped, so it leaves both stores, wherever it was last projected.
func TestAMemoryMovedThenDroppedLeavesBoth(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	o := w.owners()
	repo := o.agentMemory(w, "repo", "The deploy repo is infra-live.")
	ist := o.personMemory(w, "ist", "Works in IST.")
	w.drained()

	w.exec("UPDATE memories SET scope = 'user', agent_id = NULL, user_id = $2 WHERE id = $1", repo.ID, o.person)
	w.exec("UPDATE memories SET scope = 'team', user_id = NULL WHERE id = $1", ist.ID)
	w.exec("UPDATE memories SET status = 'dropped' WHERE id = ANY($1)", []uuid.UUID{repo.ID, ist.ID})
	w.drained()

	w.wantGraph(o.team.ID,
		[]string{"Team:acme", "Agent:deployer"},
		[]string{"Team:acme OWNS Agent:deployer"})
	for _, m := range []db.Memory{repo, ist} {
		if _, _, found := w.embedding(m.ID); found {
			t.Errorf("%s, moved then dropped, keeps its row in memory_embeddings", w.names[m.ID])
		}
	}
}

// The outbox is trusted, but a row naming another team's memory still
// touches only its own team.
func TestAnotherTeamsMemoryIsLeftAlone(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	o := w.owners()
	other := w.team("globex")
	theirs := w.remember("theirs", db.InsertMemoryParams{TeamID: other.ID, Scope: "user", UserID: &o.person, Text: "Works in CET."})
	w.drained()

	w.enqueue(o.team.ID, "memory", theirs.ID)
	w.drained()
	if _, _, found := w.embedding(theirs.ID); !found {
		t.Error("a row under one team deleted another team's embedding")
	}
}

// A vector made for another EMBEDDING_DIMENSIONS is made again, even when the
// model's name and the text are the same.
func TestAnEmbeddingOfAnotherWidthIsMadeAgain(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	o := w.owners()
	ist := o.personMemory(w, "ist", "Works in IST.")
	w.drained()

	w.exec("UPDATE memory_embeddings SET embedding = embedding[1:1] WHERE memory_id = $1", ist.ID)
	w.enqueue(o.team.ID, "memory", ist.ID)
	w.drained()
	if _, vector, _ := w.embedding(ist.ID); !slices.Equal(vector, vectorOf(testModel, "Works in IST.")) {
		t.Errorf("the embedding is %v, want the full vector made again", vector)
	}
}

func TestAMemoryIsEmbeddedAgainOnlyWhenItsTextChanges(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	o := w.owners()
	repo := o.agentMemory(w, "repo", "The deploy repo is infra-live.")
	ist := o.personMemory(w, "ist", "Works in IST.")
	w.drained()
	before := len(w.embedded())

	w.exec("UPDATE memories SET always = true WHERE id = $1", repo.ID)
	w.enqueue(o.team.ID, "memory", ist.ID)
	w.drained()
	if got := w.embedded()[before:]; len(got) != 0 {
		t.Errorf("an unchanged text was embedded again: %q", got)
	}
	if got := find(t, w.snapshot(o.team.ID), repo.ID).Props["always"]; got != true {
		t.Errorf("always is %v after the change, want true", got)
	}

	w.exec("UPDATE memories SET text = 'Works in CET.' WHERE id = $1", ist.ID)
	w.drained()
	if got := w.embedded()[before:]; !slices.Equal(got, []string{"Works in CET."}) {
		t.Errorf("after the edit the router embedded %q, want the new text once", got)
	}
	if _, vector, _ := w.embedding(ist.ID); !slices.Equal(vector, vectorOf(testModel, "Works in CET.")) {
		t.Error("the embedding row still holds the old text's vector")
	}
}

func TestAnEndDateTakenAwayLeavesTheNode(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	o := w.owners()
	until := pgtype.Date{Time: time.Date(2027, 1, 31, 0, 0, 0, 0, time.UTC), Valid: true}
	m := w.remember("freeze", db.InsertMemoryParams{TeamID: o.team.ID, Scope: "team", Text: "Deploys are frozen.", ValidUntil: until})
	w.drained()

	w.exec("UPDATE memories SET valid_until = NULL WHERE id = $1", m.ID)
	w.drained()
	if got, ok := find(t, w.snapshot(o.team.ID), m.ID).Props["valid_until"]; ok {
		t.Errorf("valid_until is %v after it was taken away, want no property", got)
	}
}

func TestARebuildProjectsActiveMemories(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	o := w.owners()
	o.agentMemory(w, "repo", "The deploy repo is infra-live.")
	gone := o.teamMemory(w, "gone", "Standup is at 10.")
	ist := o.personMemory(w, "ist", "Works in IST.")
	w.exec("UPDATE memories SET status = 'dropped' WHERE id = $1", gone.ID)
	w.exec("DELETE FROM graph_outbox")

	if _, err := w.p.Rebuild(t.Context(), o.team.ID); err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	w.wantGraph(o.team.ID,
		[]string{"Team:acme", "Agent:deployer", "Memory:repo"},
		[]string{"Team:acme OWNS Agent:deployer", "Agent:deployer REMEMBERS Memory:repo"})
	if _, _, found := w.embedding(ist.ID); !found {
		t.Error("a rebuild left a person's memory unembedded")
	}
}

// The team's map in the dashboard draws what a team has built; its memory is
// read in Build > Memory.
func TestTheTeamsMapLeavesMemoriesOut(t *testing.T) {
	t.Parallel()

	w := newWorld(t)
	o := w.owners()
	o.agentMemory(w, "repo", "The deploy repo is infra-live.")
	o.teamMemory(w, "cloud", "Prod is on GCP.")
	w.drained()

	view, _, err := w.graph.View(t.Context(), o.team.ID, 100)
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	for _, n := range view.Nodes {
		if n.Label == LabelMemory {
			t.Errorf("the map draws the memory %s", w.names[n.ID])
		}
	}
	for _, e := range view.Edges {
		if e.Type == EdgeRemembers || e.To.Label == LabelMemory {
			t.Errorf("the map draws an edge to a memory: %+v", e)
		}
	}
	if len(view.Nodes) != 2 {
		t.Errorf("the map has %d nodes, want the team and its agent", len(view.Nodes))
	}
}
