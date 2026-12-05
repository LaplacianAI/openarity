package runtime

import (
	"context"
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

func TestADirectRunCarriesItsAgentsTheTeamsAndItsPersonsMemory(t *testing.T) {
	f := newMemoryFixture()
	f.runIn(f.direct, &f.person)

	b := f.build(t)

	sys := systemText(b)
	for _, want := range []string{"The deploy repo is infra-live.", "Prod runs on GCP."} {
		if !strings.Contains(sys, want) {
			t.Errorf("system prompt lacks %q:\n%s", want, sys)
		}
	}
	for _, never := range []string{"Another agent's fact.", "Prefers short answers.", "Searched for", "Dropped."} {
		if strings.Contains(sys, never) {
			t.Errorf("system prompt holds %q:\n%s", never, sys)
		}
	}
	if !strings.Contains(b.memory, "Prefers short answers.") || strings.Contains(b.memory, "Someone else's") {
		t.Errorf("first message's memory = %q, want only the person's own", b.memory)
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
	f.runIn(f.direct, &f.person)

	b := f.build(t)

	if len(b.Spec.System) != 2 {
		t.Fatalf("system blocks = %d, want the instructions then one memory block", len(b.Spec.System))
	}
	if b.Spec.System[0].Text != "You deploy things." {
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

	if !strings.Contains(b.memory, "release 3.2") {
		t.Errorf("first message's memory = %q, want the conversation's", b.memory)
	}
	if strings.Contains(b.memory, "Prefers short answers.") {
		t.Errorf("a group run was given a person's memory: %q", b.memory)
	}
}

func TestOnlyThePersonWhoseDirectChatItIsGetsTheirMemory(t *testing.T) {
	f := newMemoryFixture()
	f.runIn(f.direct, &f.other) // another person's run in this person's chat

	b := f.build(t)

	if b.memory != "" {
		t.Errorf("first message's memory = %q, want none", b.memory)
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

	if !strings.Contains(b.memory, "Prefers short answers.") {
		t.Errorf("the hub's first message memory = %q, want the person's", b.memory)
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

			if b.memory != "" {
				t.Errorf("a delegate's first message memory = %q, want none", b.memory)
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

func TestTheBuilderRemembersNothing(t *testing.T) {
	f := newMemoryFixture()
	f.runIn(f.direct, &f.person)
	f.run.Builder = true
	var b Built

	if err := f.builder.remember(t.Context(), f.run, f.agent, defaultTeamSettings(), &b); err != nil {
		t.Fatalf("remember: %v", err)
	}

	if b.memory != "" || len(b.Spec.System) != 0 {
		t.Errorf("the builder was given memory: %q / %q", b.memory, systemText(b))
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

	if b.memory != "" || strings.Contains(systemText(b), "GCP") {
		t.Errorf("memory off still gave %q / %q", b.memory, systemText(b))
	}
}

func TestPeoplesMemoryOffLeavesOnlyThePersonsOut(t *testing.T) {
	f := newMemoryFixture()
	f.runIn(f.direct, &f.person)
	s := defaultTeamSettings()
	s.TeamID, s.MemoryUser = f.run.TeamID, false
	f.store.settings = &s

	b := f.build(t)

	if b.memory != "" {
		t.Errorf("people's memory off still gave %q", b.memory)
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

func TestTheFirstMessageCarriesThePersonsMemoryBetweenTheDateAndTheInput(t *testing.T) {
	e := &Executor{now: func() time.Time { return time.Date(2026, 12, 5, 10, 12, 0, 0, time.UTC) }}

	msg, err := e.firstMessage(t.Context(), db.Run{ID: uuid.New(), Input: "deploy it"}, "What you know about the person…\n- Works in IST.")
	if err != nil {
		t.Fatalf("firstMessage: %v", err)
	}
	want := "Now: Saturday, 5 December 2026, 10:12 UTC.\n\nWhat you know about the person…\n- Works in IST.\n\ndeploy it"
	if msg.Text() != want || !msg.Pinned {
		t.Errorf("first message = %q, pinned %v; want %q, pinned", msg.Text(), msg.Pinned, want)
	}
}
