package runtime

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// fakeMemories are the team's memories and conversations, read as the
// store's queries read them.
type fakeMemories struct {
	rows     []db.Memory
	sessions map[uuid.UUID]db.GetMemorySessionRow
	asked    []db.ListPromptMemoriesParams
	// searched is whose memories a run was asked to have more of.
	searched []db.ListSearchScopesParams
}

func (f *fakeStore) memories() *fakeMemories {
	if f.mem == nil {
		f.mem = &fakeMemories{sessions: map[uuid.UUID]db.GetMemorySessionRow{}}
	}
	return f.mem
}

func (f *fakeStore) GetMemorySession(_ context.Context, p db.GetMemorySessionParams) (db.GetMemorySessionRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.memories().sessions[p.ID]
	if !ok {
		return db.GetMemorySessionRow{}, pgx.ErrNoRows
	}
	return s, nil
}

// ListPromptMemories filters as the query does, so a test sees whose
// memories the run was allowed.
func (f *fakeStore) ListPromptMemories(_ context.Context, p db.ListPromptMemoriesParams) ([]db.ListPromptMemoriesRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.memories()
	m.asked = append(m.asked, p)
	same := func(a, b *uuid.UUID) bool { return a != nil && b != nil && *a == *b }
	var out []db.ListPromptMemoriesRow
	for _, r := range m.rows {
		if r.TeamID != p.TeamID || r.Status != "active" || !r.Always {
			continue
		}
		if r.ValidUntil.Valid && r.ValidUntil.Time.Before(p.Today.Time) {
			continue
		}
		ok := r.Scope == "team" ||
			(r.Scope == "agent" && same(r.AgentID, p.AgentID)) ||
			(r.Scope == "conversation" && same(r.SessionID, p.SessionID)) ||
			(r.Scope == "user" && same(r.UserID, p.UserID))
		if ok {
			out = append(out, db.ListPromptMemoriesRow{ID: r.ID, Scope: r.Scope, Text: r.Text})
		}
	}
	return out, nil
}

// ListSearchScopes filters as the query does.
func (f *fakeStore) ListSearchScopes(_ context.Context, p db.ListSearchScopesParams) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.memories()
	m.searched = append(m.searched, p)
	same := func(a, b *uuid.UUID) bool { return a != nil && b != nil && *a == *b }
	var out []string
	for _, r := range m.rows {
		ok := r.Scope == "team" ||
			(r.Scope == "agent" && same(r.AgentID, p.AgentID)) ||
			(r.Scope == "conversation" && same(r.SessionID, p.SessionID)) ||
			(r.Scope == "user" && same(r.UserID, p.UserID))
		if ok && r.TeamID == p.TeamID && r.Status == "active" && !r.Always && !slices.Contains(out, r.Scope) {
			out = append(out, r.Scope)
		}
	}
	return out, nil
}

type memoryFixture struct {
	*fixture
	person, other uuid.UUID
	direct, group uuid.UUID
}

func newMemoryFixture() *memoryFixture {
	f := &memoryFixture{fixture: newFixture(), person: uuid.New(), other: uuid.New(), direct: uuid.New(), group: uuid.New()}
	m := f.store.memories()
	m.sessions[f.direct] = db.GetMemorySessionRow{ID: f.direct, Kind: "direct", UserID: &f.person}
	m.sessions[f.group] = db.GetMemorySessionRow{ID: f.group, Kind: "group"}
	team, agentID := f.run.TeamID, f.agent.ID
	otherAgent := uuid.New()
	add := func(scope, text string, set func(*db.Memory)) {
		r := db.Memory{ID: uuid.New(), TeamID: team, Scope: scope, Text: text, Always: true, Status: "active"}
		if set != nil {
			set(&r)
		}
		m.rows = append(m.rows, r)
	}
	add("team", "Prod runs on GCP.", nil)
	add("agent", "The deploy repo is infra-live.", func(r *db.Memory) { r.AgentID = &agentID })
	add("agent", "Another agent's fact.", func(r *db.Memory) { r.AgentID = &otherAgent })
	add("user", "Prefers short answers.", func(r *db.Memory) { r.UserID = &f.person })
	add("user", "Someone else's preference.", func(r *db.Memory) { r.UserID = &f.other })
	add("conversation", "This thread is about release 3.2.", func(r *db.Memory) { r.SessionID = &f.group })
	add("team", "Searched for, never in the prompt.", func(r *db.Memory) { r.Always = false })
	add("team", "Dropped.", func(r *db.Memory) { r.Status = "dropped" })
	return f
}

func (f *memoryFixture) runIn(session uuid.UUID, user *uuid.UUID) {
	f.run.SessionID, f.run.UserID = session, user
}

func systemText(b Built) string {
	var parts []string
	for _, c := range b.Spec.System {
		parts = append(parts, c.Text)
	}
	return strings.Join(parts, "\n---\n")
}

// shared is the system prompt every run of the agent is given alike: its
// cacheable blocks.
func shared(b Built) string {
	var parts []string
	for _, c := range b.Spec.System {
		if c.Cacheable {
			parts = append(parts, c.Text)
		}
	}
	return strings.Join(parts, "\n---\n")
}

// own is the person's or the conversation's block: the system prompt's last,
// and not cacheable.
func own(b Built) string {
	if n := len(b.Spec.System); n > 0 && !b.Spec.System[n-1].Cacheable {
		return b.Spec.System[n-1].Text
	}
	return ""
}

func TestADirectRunCarriesItsAgentsTheTeamsAndItsPersonsMemory(t *testing.T) {
	f := newMemoryFixture()
	f.runIn(f.direct, &f.person)

	b := f.build(t)

	sys := shared(b)
	for _, want := range []string{"The deploy repo is infra-live.", "Prod runs on GCP."} {
		if !strings.Contains(sys, want) {
			t.Errorf("system prompt lacks %q:\n%s", want, sys)
		}
	}
	for _, never := range []string{"Another agent's fact.", "Searched for", "Dropped."} {
		if strings.Contains(systemText(b), never) {
			t.Errorf("system prompt holds %q:\n%s", never, systemText(b))
		}
	}
	if strings.Contains(sys, "Prefers short answers.") {
		t.Errorf("the person's memory is in a block every run of the agent shares:\n%s", sys)
	}
	if !strings.Contains(own(b), "Prefers short answers.") || strings.Contains(own(b), "Someone else's") {
		t.Errorf("own memory block = %q, want only the person's own", own(b))
	}
	if len(b.memories) != 3 {
		t.Errorf("memories used = %d, want 3", len(b.memories))
	}
}

// The agent's and the team's memory are one cacheable block: the SDK marks
// the instructions, the skills and discovery already, and a request may mark
// four breakpoints at most.
func TestTheAgentsAndTheTeamsMemoryIsOneCacheableBlock(t *testing.T) {
	f := newMemoryFixture()
	f.agent.Instructions = "You deploy things."
	f.store.agents[f.agent.ID] = f.agent
	f.runIn(f.direct, nil) // nobody's chat: the shared blocks alone

	b := f.build(t)

	if len(b.Spec.System) != 2 {
		t.Fatalf("system blocks = %d, want the instructions then one memory block", len(b.Spec.System))
	}
	if b.Spec.System[0].Text != withRule("You deploy things.") {
		t.Errorf("first block = %q, want the instructions", b.Spec.System[0].Text)
	}
	c := b.Spec.System[1]
	own, team := strings.Index(c.Text, "What you remember about your own work"), strings.Index(c.Text, "What you know about this team")
	if !c.Cacheable || c.Type != agent.ContentText || own != 0 || team <= own {
		t.Errorf("memory block = %+v, want one cacheable text block, the agent's first and then the team's", c)
	}
}

func TestAGroupRunCarriesTheConversationsMemoryAndNoPersons(t *testing.T) {
	f := newMemoryFixture()
	f.runIn(f.group, &f.person)

	b := f.build(t)

	if !strings.Contains(own(b), "release 3.2") {
		t.Errorf("own memory block = %q, want the conversation's", own(b))
	}
	if strings.Contains(own(b), "Prefers short answers.") {
		t.Errorf("a group run was given a person's memory: %q", own(b))
	}
}

func TestOnlyThePersonWhoseDirectChatItIsGetsTheirMemory(t *testing.T) {
	f := newMemoryFixture()
	f.runIn(f.direct, &f.other) // another person's run in this person's chat

	b := f.build(t)

	if own(b) != "" {
		t.Errorf("own memory block = %q, want none", own(b))
	}
}

func TestTheHubAtTheTopOfADirectChatGetsThePersonsMemory(t *testing.T) {
	f := newMemoryFixture()
	f.runIn(f.direct, &f.person)
	f.run.Hub, f.run.AgentID = true, nil
	s := defaultTeamSettings()
	model, maxTokens := "claude-sonnet", int32(4096)
	s.TeamID, s.ModelName, s.ModelMaxTokens = f.run.TeamID, &model, &maxTokens
	f.store.settings = &s

	b := f.build(t)

	if !strings.Contains(own(b), "Prefers short answers.") {
		t.Errorf("the hub's own memory block = %q, want the person's", own(b))
	}
}

func TestADelegateGetsNoPersonsOrConversationsMemory(t *testing.T) {
	for name, session := range map[string]func(*memoryFixture) uuid.UUID{
		"direct": func(f *memoryFixture) uuid.UUID { return f.direct },
		"group":  func(f *memoryFixture) uuid.UUID { return f.group },
	} {
		t.Run(name, func(t *testing.T) {
			f := newMemoryFixture()
			f.runIn(session(f), &f.person)
			parent := uuid.New()
			f.run.ParentRunID = &parent

			b := f.build(t)

			if own(b) != "" {
				t.Errorf("a delegate's own memory block = %q, want none", own(b))
			}
			if !strings.Contains(systemText(b), "infra-live") {
				t.Errorf("a delegate lost its own agent's memory")
			}
			for _, p := range f.store.memories().asked {
				if p.UserID != nil || p.SessionID != nil {
					t.Errorf("a delegate asked for %+v", p)
				}
			}
		})
	}
}

// searchable adds a memory found by search, never in the prompt.
func (f *memoryFixture) searchable(scope string, set func(*db.Memory)) {
	r := db.Memory{ID: uuid.New(), TeamID: f.run.TeamID, Scope: scope, Text: "Found by search.", Status: "active"}
	set(&r)
	m := f.store.memories()
	m.rows = append(m.rows, r)
}

const remembersMore = "You remember more facts about"

// A run that can search for more than its prompt shows is told so, in the
// block it is about: the team's in the one every run shares, the person's or
// the conversation's in its own.
func TestARunIsToldItRemembersMoreThanItIsShown(t *testing.T) {
	persons := func(f *memoryFixture) {
		f.searchable("user", func(r *db.Memory) { r.UserID = &f.person })
	}
	conversations := func(f *memoryFixture) {
		f.searchable("conversation", func(r *db.Memory) { r.SessionID = &f.group })
	}
	someoneElses := func(f *memoryFixture) {
		f.searchable("user", func(r *db.Memory) { r.UserID = &f.other })
	}
	for name, tc := range map[string]struct {
		add    func(*memoryFixture)
		group  bool
		own    string
		leaves func(*memoryFixture)
		// unless is what keeps the run from the person's memory.
		unless func(*memoryFixture)
	}{
		"the person's":                       {add: persons, own: "about this person than are shown here."},
		"the conversation's":                 {add: conversations, group: true, own: "about this conversation than are shown here."},
		"someone else's":                     {add: someoneElses},
		"the person's, in a group":           {add: persons, group: true},
		"the person's, with none always had": {add: persons, own: "about this person than are shown here.", leaves: onlySearched},
		"the person's, for a delegate":       {add: persons, unless: asDelegate},
		"the person's, with theirs off":      {add: persons, unless: peoplesMemoryOff},
	} {
		t.Run(name, func(t *testing.T) {
			f := newMemoryFixture()
			f.runIn(f.direct, &f.person)
			if tc.group {
				f.runIn(f.group, &f.person)
			}
			tc.add(f)
			if tc.leaves != nil {
				tc.leaves(f)
			}
			if tc.unless != nil {
				tc.unless(f)
			}

			b := f.build(t)

			if n := strings.Count(shared(b), remembersMore+" this team and your own work than are shown here."); n != 1 {
				t.Errorf("the shared blocks say there is more of the team's %d times, want once:\n%s", n, shared(b))
			}
			if n := strings.Count(shared(b), remembersMore); n != 1 {
				t.Errorf("a block every run shares says there is more of this run's own:\n%s", shared(b))
			}
			if tc.own == "" {
				if strings.Contains(own(b), remembersMore) {
					t.Errorf("own block = %q, want nothing of more", own(b))
				}
			} else if !strings.Contains(own(b), remembersMore+" "+strings.TrimPrefix(tc.own, "about ")) {
				t.Errorf("own block = %q, want it to say there is more %s", own(b), tc.own)
			}
			if strings.Contains(systemText(b), "Found by search.") {
				t.Errorf("a memory to be searched for is in the prompt:\n%s", systemText(b))
			}
		})
	}
}

func asDelegate(f *memoryFixture) { f.run.ParentRunID = new(uuid.New()) }

func peoplesMemoryOff(f *memoryFixture) {
	s := defaultTeamSettings()
	s.TeamID, s.MemoryUser = f.run.TeamID, false
	f.store.settings = &s
}

// onlySearched takes every always memory away.
func onlySearched(f *memoryFixture) {
	m := f.store.memories()
	m.rows = slices.DeleteFunc(m.rows, func(r db.Memory) bool { return r.Always })
}

// What the line tells a run to call is a tool it holds, with a kind that
// tool takes.
func TestWhatFindsMoreIsAToolTheRunHolds(t *testing.T) {
	f := newMemoryFixture()
	f.runIn(f.direct, &f.person)

	b := f.build(t)

	if want := "with " + GraphToolName + `, kinds ["memories"]`; !strings.Contains(shared(b), want) {
		t.Errorf("the shared blocks do not say to search %q:\n%s", want, shared(b))
	}
	if len(graphTools(b)) != 1 || kindOf["memories"] == "" {
		t.Error("the run is told of a tool, or a kind, there is not")
	}
}

func TestARunWithNothingMoreToFindIsNotToldOfIt(t *testing.T) {
	f := newMemoryFixture()
	f.runIn(f.direct, &f.person)
	m := f.store.memories()
	m.rows = slices.DeleteFunc(m.rows, func(r db.Memory) bool { return !r.Always })

	if b := f.build(t); strings.Contains(systemText(b), remembersMore) {
		t.Errorf("the prompt says there is more to find:\n%s", systemText(b))
	}
}

// With no embedding model there is no graph tool, so nothing to find more
// with, and the store is not asked.
func TestARunThatCannotSearchIsNotToldOfMore(t *testing.T) {
	for name, without := range map[string]func(*memoryFixture){
		"no graph":              func(f *memoryFixture) { f.builder.graph = nil },
		"no search of memories": func(f *memoryFixture) { f.builder.graph.Memories = nil },
		"no search of its own":  func(f *memoryFixture) { f.builder.graph.Own = nil },
	} {
		t.Run(name, func(t *testing.T) {
			f := newMemoryFixture()
			f.runIn(f.direct, &f.person)
			without(f)

			b := f.build(t)

			if strings.Contains(systemText(b), remembersMore) || len(f.store.memories().searched) != 0 {
				t.Errorf("told of more with nothing to find it with (asked %d times):\n%s", len(f.store.memories().searched), systemText(b))
			}
			if !strings.Contains(shared(b), "Prod runs on GCP.") {
				t.Errorf("its always memories went too:\n%s", shared(b))
			}
		})
	}
}

// The line's being there, not a count, so what is remembered as a
// conversation goes on does not change the prompt before it each time.
func TestOneMoreMemoryToFindChangesNoPrompt(t *testing.T) {
	f := newMemoryFixture()
	f.runIn(f.direct, &f.person)
	add := func() { f.searchable("user", func(r *db.Memory) { r.UserID = &f.person }) }
	add()
	before := systemText(f.build(t))
	add()

	if after := systemText(f.build(t)); after != before {
		t.Errorf("the prompt changed with a second memory:\n%s\n\nwas:\n%s", after, before)
	}
}

func TestTheBuilderRemembersNothing(t *testing.T) {
	f := newMemoryFixture()
	f.runIn(f.direct, &f.person)
	f.run.Builder = true
	var b Built

	sess, err := f.builder.memorySession(t.Context(), f.run, defaultTeamSettings())
	if err != nil || sess != nil {
		t.Fatalf("the builder's conversation = %+v, %v; want none read", sess, err)
	}
	if err := f.builder.remember(t.Context(), f.run, memoryOwnersOf(f.run, f.agent, sess, defaultTeamSettings()), &b); err != nil {
		t.Fatalf("remember: %v", err)
	}

	if own(b) != "" || len(b.Spec.System) != 0 {
		t.Errorf("the builder was given memory: %q / %q", own(b), systemText(b))
	}
	if n := len(f.store.memories().asked); n != 0 {
		t.Errorf("the builder read memories %d times", n)
	}
}

func TestMemoryOffLeavesEveryBlockOut(t *testing.T) {
	f := newMemoryFixture()
	f.runIn(f.direct, &f.person)
	s := defaultTeamSettings()
	s.TeamID, s.Memory = f.run.TeamID, false
	f.store.settings = &s

	b := f.build(t)

	if own(b) != "" || strings.Contains(systemText(b), "GCP") {
		t.Errorf("memory off still gave %q / %q", own(b), systemText(b))
	}
}

func TestPeoplesMemoryOffLeavesOnlyThePersonsOut(t *testing.T) {
	f := newMemoryFixture()
	f.runIn(f.direct, &f.person)
	peoplesMemoryOff(f)

	b := f.build(t)

	if own(b) != "" {
		t.Errorf("people's memory off still gave %q", own(b))
	}
	if !strings.Contains(systemText(b), "GCP") {
		t.Errorf("people's memory off took the team's out too")
	}
}

func TestAnEndedMemoryIsLeftOut(t *testing.T) {
	f := newMemoryFixture()
	f.runIn(f.direct, &f.person)
	m := f.store.memories()
	for i := range m.rows {
		if m.rows[i].Text == "Prod runs on GCP." {
			m.rows[i].ValidUntil.Time = time.Now().AddDate(0, 0, -1)
			m.rows[i].ValidUntil.Valid = true
		}
	}

	b := f.build(t)

	if strings.Contains(systemText(b), "GCP") {
		t.Errorf("an ended memory is still in the prompt")
	}
}

// The person's block is the system prompt's last, after the blocks every run
// of the agent shares, and not marked for the cache: it differs from one
// conversation to the next.
func TestThePersonsMemoryIsTheLastSystemBlockAndNotCached(t *testing.T) {
	f := newMemoryFixture()
	f.agent.Instructions = "You deploy things."
	f.store.agents[f.agent.ID] = f.agent
	f.runIn(f.direct, &f.person)

	b := f.build(t)

	if len(b.Spec.System) != 3 {
		t.Fatalf("system blocks = %d, want the instructions, the shared memory, then the person's", len(b.Spec.System))
	}
	last := b.Spec.System[2]
	if last.Cacheable || !strings.HasPrefix(last.Text, "What you know about the person") || !strings.Contains(last.Text, "Prefers short answers.") {
		t.Errorf("last block = %+v, want the person's memory, not cacheable", last)
	}
}

// The system prompt is built for every turn and never kept, so a memory
// deleted between two turns is in the second no more.
func TestAMemoryDeletedIsInTheNextTurnNoMore(t *testing.T) {
	f := newMemoryFixture()
	f.runIn(f.direct, &f.person)
	if !strings.Contains(own(f.build(t)), "Prefers short answers.") {
		t.Fatal("the first turn lacks the person's memory")
	}
	m := f.store.memories()
	kept := m.rows[:0]
	for _, r := range m.rows {
		if r.Text != "Prefers short answers." {
			kept = append(kept, r)
		}
	}
	m.rows = kept

	b := f.build(t)

	if strings.Contains(systemText(b), "Prefers short answers.") {
		t.Errorf("a deleted memory is still in the next turn's prompt:\n%s", systemText(b))
	}
}
