package runtime

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/graph"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

type fakeGraphMemories struct {
	asked []graph.MemorySearch
	hits  []graph.MemoryHit
	err   error
}

func (f *fakeGraphMemories) SearchMemories(_ context.Context, _ uuid.UUID, s graph.MemorySearch) ([]graph.MemoryHit, error) {
	f.asked = append(f.asked, s)
	return f.hits, f.err
}

type fakeOwnMemories struct {
	asked    []db.ListOwnSearchMemoriesParams
	rows     []db.ListOwnSearchMemoriesRow
	err      error
	touched  [][]uuid.UUID
	touchErr error
	// here is what is known of those in the chat asked for, and chats each.
	here    []db.ListChatSearchMemoriesRow
	hereErr error
	chats   []db.ListChatSearchMemoriesParams
}

func (f *fakeOwnMemories) ListChatSearchMemories(_ context.Context, p db.ListChatSearchMemoriesParams) ([]db.ListChatSearchMemoriesRow, error) {
	f.chats = append(f.chats, p)
	return f.here, f.hereErr
}

func (f *fakeOwnMemories) ListOwnSearchMemories(_ context.Context, p db.ListOwnSearchMemoriesParams) ([]db.ListOwnSearchMemoriesRow, error) {
	f.asked = append(f.asked, p)
	return f.rows, f.err
}

func (f *fakeOwnMemories) TouchMemories(_ context.Context, ids []uuid.UUID) error {
	f.touched = append(f.touched, ids)
	return f.touchErr
}

// personsGraphFixture is a run for a person, with an agent of its own.
func personsGraphFixture() (*graphFixture, uuid.UUID) {
	f := newGraphFixture()
	person := uuid.New()
	f.owners = memoryOwners{on: true, agent: &f.agent, person: &person}
	return f, person
}

// What is known of those in the run's chat is found with the rest, each with
// whom it is about; it is read for that chat alone, and not at all in none.
func TestWhatIsKnownOfThoseHereIsFound(t *testing.T) {
	f, _ := personsGraphFixture()
	id, channel := uuid.New(), uuid.New()
	d := &decider{channel: channel, chat: "C1"}
	f.takers = takerSource{hand: d, run: uuid.New()}
	f.own.here = []db.ListChatSearchMemoriesRow{{ID: id, Name: "you", Text: "approves payouts", Embedding: []float32{1, 0}}}
	got, err := f.invoke(t, `{"query":"who approves payouts","kinds":["memories"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `"name":"you (a person)"`) || !strings.Contains(got, `"text":"approves payouts","scope":"about"`) {
		t.Errorf("found %s, want what is known, and of whom", got)
	}
	if len(f.own.chats) != 1 || f.own.chats[0].Chat != "C1" || f.own.chats[0].ChannelID != channel || f.own.chats[0].TeamID != f.team {
		t.Errorf("read %+v, want this chat's", f.own.chats)
	}
	if len(f.own.touched) != 1 || f.own.touched[0][0] != id {
		t.Errorf("touched %v, want what was found", f.own.touched)
	}

	f.own.chats, f.takers = nil, orchestrating(d)
	if got, err := f.invoke(t, `{"query":"who approves payouts","kinds":["memories"]}`); err != nil || !strings.Contains(got, `"text":"approves payouts"`) {
		t.Errorf("the orchestrator found %s, %v; want what is known of those in its chat", got, err)
	}

	f.own.chats, d.chat = nil, ""
	if _, err := f.invoke(t, `{"query":"x","kinds":["memories"]}`); err != nil || len(f.own.chats) != 0 {
		t.Errorf("in no chat: %v, read %+v; want nothing read", err, f.own.chats)
	}
	d.chatErr = errors.New("gone")
	if _, err := f.invoke(t, `{"query":"x","kinds":["memories"]}`); err == nil {
		t.Error("the chat unread was no failure")
	}
	d.chat, d.chatErr, f.own.hereErr = "C1", nil, errors.New("gone")
	if _, err := f.invoke(t, `{"query":"x","kinds":["memories"]}`); err == nil {
		t.Error("what is known unread was no failure")
	}
}

func TestMemoriesAreNotADefaultKind(t *testing.T) {
	f, _ := personsGraphFixture()
	if _, err := f.invoke(t, `{"query":"deploy"}`); err != nil {
		t.Fatal(err)
	}
	if len(f.memories.asked) != 0 || len(f.own.asked) != 0 || len(f.own.touched) != 0 {
		t.Errorf("a search with no kinds read memories: graph %d, own %d, touched %d",
			len(f.memories.asked), len(f.own.asked), len(f.own.touched))
	}
	if kinds := f.search.asked[0].Kinds; slices.Contains(kinds, graph.KindMemory) {
		t.Errorf("the graph was asked for %v", kinds)
	}
}

// The builder, and every run of a team with memory off, keeps none, so the
// kind is refused before anything is embedded or read.
func TestMemoriesAreRefusedToARunThatKeepsNone(t *testing.T) {
	f := newGraphFixture()
	_, err := f.invoke(t, `{"query":"deploy","kinds":["agents","memories"]}`)
	if err == nil || !strings.Contains(err.Error(), "keeps no memory") {
		t.Errorf("err = %v, want memories refused", err)
	}
	if len(f.embed.texts) != 0 || f.search.calls() != 0 || len(f.memories.asked) != 0 || len(f.own.asked) != 0 {
		t.Error("a refused kind embedded or searched")
	}
}

// The graph is asked for the team's and the run's agent's, the store for its
// person's, both with the embedder's model and today; nothing else is read.
func TestMemoriesSearchTheRunsOwnersInBothStores(t *testing.T) {
	f, person := personsGraphFixture()
	if _, err := f.invoke(t, `{"query":"deploy","kinds":["memories"]}`); err != nil {
		t.Fatal(err)
	}
	today := time.Now().UTC().Format(time.DateOnly)

	if len(f.memories.asked) != 1 {
		t.Fatalf("the graph was asked %d times, want once", len(f.memories.asked))
	}
	s := f.memories.asked[0]
	if s.Agent == nil || *s.Agent != f.agent || s.Model != "embed-model" || s.Today != today || s.Limit != graphResults ||
		!slices.Equal(s.Vector, []float32{0.25, 0.75}) {
		t.Errorf("the graph was asked %+v", s)
	}
	if len(f.own.asked) != 1 {
		t.Fatalf("the store was asked %d times, want once", len(f.own.asked))
	}
	p := f.own.asked[0]
	if p.UserID == nil || *p.UserID != person || p.SessionID != nil || p.TeamID != f.team || p.Model != "embed-model" ||
		p.Today.Time.Format(time.DateOnly) != today {
		t.Errorf("the store was asked %+v", p)
	}
	if f.search.calls() != 0 || len(f.reach.toolsOf) != 0 {
		t.Errorf("memories alone searched the graph's kinds %d times and read the reach", f.search.calls())
	}
}

// Agents, the team's memories and the person's are merged by score: the best
// ten of all of them, and only the memories among those are touched.
func TestMemoriesAreMergedWithTheRestByScore(t *testing.T) {
	f, _ := personsGraphFixture()
	f.search.hits = []graph.Hit{
		{Kind: graph.KindAgent, ID: uuid.New(), Name: "deployer", Score: 0.9, Path: []graph.Step{{Kind: graph.KindAgent, Name: "deployer"}}},
	}
	shared := make([]uuid.UUID, 11)
	for i := range shared {
		shared[i] = uuid.New()
		f.memories.hits = append(f.memories.hits, graph.MemoryHit{
			ID: shared[i], Scope: "team", Text: fmt.Sprintf("team fact %02d", i), Score: 0.8 - float64(i)*0.01,
		})
	}
	own := uuid.New()
	// The query's own direction scores 1.
	f.own.rows = []db.ListOwnSearchMemoriesRow{{ID: own, Scope: "user", Text: "Works in IST.", Embedding: []float32{0.25, 0.75}}}

	out, err := f.invoke(t, `{"query":"deploy","kinds":["agents","memories"]}`)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Results []struct {
			Kind, Name, Text string
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, r := range got.Results {
		order = append(order, r.Name+r.Text)
	}
	want := []string{"Works in IST.", "deployer"}
	for i := range 8 {
		want = append(want, fmt.Sprintf("team fact %02d", i))
	}
	if !slices.Equal(order, want) {
		t.Errorf("results = %q, want the best ten of all, best first: %q", order, want)
	}

	if len(f.own.touched) != 1 {
		t.Fatalf("touched %d times, want once", len(f.own.touched))
	}
	if touched := append([]uuid.UUID{own}, shared[:8]...); !slices.Equal(f.own.touched[0], touched) {
		t.Errorf("touched %v, want the nine memories returned", f.own.touched[0])
	}
}

func TestAMemoryResultIsItsTextScopeAndScore(t *testing.T) {
	f, _ := personsGraphFixture()
	f.memories.hits = []graph.MemoryHit{{ID: uuid.New(), Scope: "team", Text: "Prod is on GCP.", Score: 0.80004}}
	out, err := f.invoke(t, `{"query":"cloud","kinds":["memories"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"results":[{"kind":"memory","text":"Prod is on GCP.","scope":"team","score":0.8}]}`; out != want {
		t.Errorf("output = %s, want %s", out, want)
	}
}

func TestAMemorySearchThatFailsIsAToolError(t *testing.T) {
	for name, set := range map[string]func(*graphFixture){
		"graph": func(f *graphFixture) { f.memories.err = errors.New("graph: connection refused") },
		"store": func(f *graphFixture) { f.own.err = errors.New("conn closed") },
	} {
		t.Run(name, func(t *testing.T) {
			f, _ := personsGraphFixture()
			f.memories.hits = []graph.MemoryHit{{ID: uuid.New(), Scope: "team", Text: "Prod is on GCP.", Score: 0.8}}
			set(f)
			if out, err := f.invoke(t, `{"query":"cloud","kinds":["memories"]}`); err == nil {
				t.Errorf("output %q and no error, want the failure reported", out)
			}
		})
	}
}

// Recording a memory's use is bookkeeping, as it is for a prompt: a failure
// is logged and the search still answers.
func TestAFailedTouchIsLoggedAndTheSearchStands(t *testing.T) {
	f, _ := personsGraphFixture()
	f.memories.hits = []graph.MemoryHit{{ID: uuid.New(), Scope: "team", Text: "Prod is on GCP.", Score: 0.8}}
	f.own.touchErr = errors.New("conn closed")

	out, err := f.invoke(t, `{"query":"cloud","kinds":["memories"]}`)
	if err != nil || !strings.Contains(out, "Prod is on GCP.") {
		t.Errorf("output %q, err %v; want the memory found", out, err)
	}
	if logs := f.logs.String(); !strings.Contains(logs, "memories' use not recorded") || !strings.Contains(logs, "conn closed") {
		t.Errorf("logs = %q, want the failure said", logs)
	}
}

// A brain whose graph deps were built without memory search refuses the
// kind, rather than failing midway; either store missing is enough.
func TestMemoriesAreRefusedWhereTheyAreNotWired(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(*GraphDeps)
	}{
		{"no graph search", func(d *GraphDeps) { d.Memories = nil }},
		{"no store", func(d *GraphDeps) { d.Own = nil }},
		{"neither", func(d *GraphDeps) { d.Memories, d.Own = nil, nil }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, _ := personsGraphFixture()
			deps := *f.deps()
			c.set(&deps)
			tool := GraphTool(deps, f.team, agentReach(f.reach, f.team, f.agent), f.owners, f.held, f.takers)
			_, err := tool.Invoke(t.Context(), json.RawMessage(`{"query":"cloud","kinds":["memories"]}`))
			if err == nil || !strings.Contains(err.Error(), "cannot be searched on this brain") {
				t.Errorf("err = %v, want the kind refused", err)
			}
			if len(f.embed.texts) != 0 {
				t.Error("a refused kind embedded the query")
			}
		})
	}
}

// A server narrows tools alone: memories asked beside them are all searched,
// and a server the agent does not hold is refused even when only memories
// are asked for.
func TestAServerDoesNotNarrowMemories(t *testing.T) {
	t.Run("beside tools", func(t *testing.T) {
		f, person := personsGraphFixture()
		github := f.reach.tools[0]
		f.held = catalogue{byServer: map[string][]uuid.UUID{"github": {github}, "linear": {uuid.New()}}}
		if _, err := f.invoke(t, `{"query":"issues","kinds":["tools","memories"],"server":"github"}`); err != nil {
			t.Fatal(err)
		}
		if tools := f.search.asked[0].Reach.Tools; !slices.Equal(tools, []uuid.UUID{github}) {
			t.Errorf("tools searched = %v, want github's", tools)
		}
		if len(f.memories.asked) != 1 || len(f.own.asked) != 1 {
			t.Fatalf("memories asked: graph %d, store %d; want both once", len(f.memories.asked), len(f.own.asked))
		}
		if p := f.own.asked[0].UserID; p == nil || *p != person {
			t.Errorf("the store was asked for %v, want the person's", p)
		}
	})
	t.Run("memories alone, from a server it holds", func(t *testing.T) {
		f, _ := personsGraphFixture()
		f.held = catalogue{byServer: map[string][]uuid.UUID{"github": {uuid.New()}}}
		if _, err := f.invoke(t, `{"query":"issues","kinds":["memories"],"server":"github"}`); err != nil {
			t.Fatal(err)
		}
		if len(f.memories.asked) != 1 || len(f.own.asked) != 1 {
			t.Errorf("memories asked: graph %d, store %d; want both once", len(f.memories.asked), len(f.own.asked))
		}
		if f.search.calls() != 0 || len(f.reach.toolsOf) != 0 {
			t.Errorf("memories alone searched the graph's kinds %d times and read the reach", f.search.calls())
		}
	})
	t.Run("a server it does not hold", func(t *testing.T) {
		f, _ := personsGraphFixture()
		f.held = catalogue{byServer: map[string][]uuid.UUID{"github": {uuid.New()}}}
		_, err := f.invoke(t, `{"query":"issues","kinds":["memories","tools"],"server":"slack"}`)
		if err == nil || !strings.Contains(err.Error(), `no MCP server named "slack"; it holds github`) {
			t.Errorf("err = %v, want the server refused", err)
		}
		if len(f.embed.texts) != 0 || len(f.memories.asked) != 0 || len(f.own.asked) != 0 {
			t.Error("a refused server embedded or searched")
		}
	})
	// The same refusal for kinds no server narrows, which a call once
	// answered as if no server were named.
	for _, kind := range []string{"agents", "skills"} {
		t.Run(kind+" alone, from a server it does not hold", func(t *testing.T) {
			f, _ := personsGraphFixture()
			f.held = catalogue{byServer: map[string][]uuid.UUID{"github": {uuid.New()}}}
			_, err := f.invoke(t, `{"query":"issues","kinds":["`+kind+`"],"server":"slack"}`)
			if err == nil || !strings.Contains(err.Error(), `no MCP server named "slack"`) {
				t.Errorf("err = %v, want the server refused", err)
			}
			if len(f.embed.texts) != 0 || f.search.calls() != 0 {
				t.Error("a refused server embedded or searched")
			}
		})
	}
}

// Deps built without a logger still answer when the touch fails, and say so
// to the default logger.
func TestAFailedTouchWithNoLoggerStillAnswers(t *testing.T) {
	// slog's default is the process's, so this test cannot run in parallel.
	var logs bytes.Buffer
	was := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(was) })

	f, _ := personsGraphFixture()
	f.memories.hits = []graph.MemoryHit{{ID: uuid.New(), Scope: "team", Text: "Prod is on GCP.", Score: 0.8}}
	f.own.touchErr = errors.New("conn closed")
	deps := *f.deps()
	deps.Logger = nil

	tool := GraphTool(deps, f.team, agentReach(f.reach, f.team, f.agent), f.owners, f.held, f.takers)
	out, err := tool.Invoke(t.Context(), json.RawMessage(`{"query":"cloud","kinds":["memories"]}`))
	if err != nil || !strings.Contains(out, "Prod is on GCP.") {
		t.Errorf("output %q, err %v; want the memory found", out, err)
	}
	if !strings.Contains(logs.String(), "memories' use not recorded") {
		t.Errorf("default logs = %q, want the failure said", logs.String())
	}
}

// Whose memories a run reads, in its prompt and by search.
func TestARunsMemoryOwners(t *testing.T) {
	agentID, person, other := uuid.New(), uuid.New(), uuid.New()
	on := db.TeamSetting{Memory: true, MemoryUser: true}
	a := db.Agent{ID: agentID}
	direct := &db.GetMemorySessionRow{ID: uuid.New(), Kind: "direct", UserID: &person}
	group := &db.GetMemorySessionRow{ID: uuid.New(), Kind: "group"}

	for _, c := range []struct {
		name     string
		run      db.Run
		a        db.Agent
		sess     *db.GetMemorySessionRow
		settings db.TeamSetting
		want     memoryOwners
	}{
		{"the builder", db.Run{Builder: true, UserID: &person}, db.Agent{}, direct, on, memoryOwners{}},
		{"memory off", db.Run{UserID: &person}, a, direct, db.TeamSetting{}, memoryOwners{}},
		{"the built-in hub in a group", db.Run{UserID: &person}, db.Agent{}, group, on, memoryOwners{on: true, session: &group.ID}},
		{"an agent in the person's direct chat", db.Run{UserID: &person}, a, direct, on, memoryOwners{on: true, agent: &agentID, person: &person}},
		{"another person in that chat", db.Run{UserID: &other}, a, direct, on, memoryOwners{on: true, agent: &agentID}},
		{"a person's memory off", db.Run{UserID: &person}, a, direct, db.TeamSetting{Memory: true}, memoryOwners{on: true, agent: &agentID}},
		// memorySession reads no conversation for a delegate.
		{"a delegate", db.Run{UserID: &person}, a, nil, on, memoryOwners{on: true, agent: &agentID}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := memoryOwnersOf(c.run, c.a, c.sess, c.settings)
			if got.on != c.want.on || !sameID(got.agent, c.want.agent) || !sameID(got.session, c.want.session) ||
				!sameID(got.person, c.want.person) {
				t.Errorf("owners = %s, want %s", ownersString(got), ownersString(c.want))
			}
		})
	}
}

func sameID(a, b *uuid.UUID) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func ownersString(o memoryOwners) string {
	id := func(p *uuid.UUID) string {
		if p == nil {
			return "-"
		}
		return p.String()[:8]
	}
	return fmt.Sprintf("{on %v agent %s session %s person %s}", o.on, id(o.agent), id(o.session), id(o.person))
}

// Build hands the graph tool the owners its prompt reads: the person's in
// their own direct chat, never a delegate's. The builder and a team with
// memory off are TestARunsMemoryOwners'.
func TestBuildSearchesTheMemoriesItsPromptReads(t *testing.T) {
	search := func(t *testing.T, f *memoryFixture) (*fakeOwnMemories, error) {
		t.Helper()
		g := graphTools(f.build(t))
		if len(g) != 1 {
			t.Fatalf("graph tools = %d, want one", len(g))
		}
		_, err := g[0].Invoke(t.Context(), json.RawMessage(`{"query":"x","kinds":["memories"]}`))
		return f.graph.own, err
	}

	t.Run("the person's direct chat", func(t *testing.T) {
		f := newMemoryFixture()
		f.runIn(f.direct, &f.person)
		own, err := search(t, f)
		if err != nil {
			t.Fatal(err)
		}
		if p := own.asked[0]; p.UserID == nil || *p.UserID != f.person || p.SessionID != nil {
			t.Errorf("the store was asked %+v, want the person's", p)
		}
		if a := f.graph.memories.asked[0].Agent; a == nil || *a != f.agent.ID {
			t.Errorf("the graph was asked for agent %v, want the run's", a)
		}
	})
	t.Run("a delegate", func(t *testing.T) {
		f := newMemoryFixture()
		f.runIn(f.direct, &f.person)
		parent := uuid.New()
		f.run.ParentRunID = &parent
		own, err := search(t, f)
		if err != nil {
			t.Fatal(err)
		}
		if len(own.asked) != 0 {
			t.Errorf("a delegate's search asked the store %+v, want no person's or conversation's memory", own.asked)
		}
	})
}

// A run that keeps no memory is told so before anything about the server it
// named: the first mistake the call made is the one it hears.
func TestNoMemoryIsSaidBeforeAServerItDoesNotHold(t *testing.T) {
	f := newGraphFixture()
	f.held = catalogue{byServer: map[string][]uuid.UUID{"github": {uuid.New()}}}

	_, err := f.invoke(t, `{"query":"issues","kinds":["memories"],"server":"slack"}`)
	if err == nil || !strings.Contains(err.Error(), "this run keeps no memory") {
		t.Errorf("err = %v, want the memory refusal first", err)
	}
}

// One order across both searches, best first, and a tie between a graph hit
// and a memory keeps the graph's hit first.
func TestGraphHitsAndMemoriesAreOrderedTogether(t *testing.T) {
	f, _ := personsGraphFixture()
	f.search.hits = []graph.Hit{
		{Kind: graph.KindAgent, ID: uuid.New(), Name: "deployer", Score: 0.9},
		{Kind: graph.KindTool, ID: uuid.New(), Name: "list_issues", Score: 0.5},
	}
	f.memories.hits = []graph.MemoryHit{
		{ID: uuid.New(), Scope: "team", Text: "Deploys go through CI.", Score: 0.9},
		{ID: uuid.New(), Scope: "team", Text: "Prod is on GCP.", Score: 0.3},
	}
	// The query's own direction scores 1.
	f.own.rows = []db.ListOwnSearchMemoriesRow{{ID: uuid.New(), Scope: "user", Text: "Works in IST.", Embedding: []float32{0.25, 0.75}}}

	got := searchOrder(t, f, `{"query":"deploy","kinds":["agents","tools","memories"]}`)
	want := []string{
		"memory:Works in IST.", "agent:deployer", "memory:Deploys go through CI.",
		"tool:list_issues", "memory:Prod is on GCP.",
	}
	if !slices.Equal(got, want) {
		t.Errorf("results = %q, want %q", got, want)
	}
}

// Ties keep each search's own order, the graph's hits first. This guards
// against SortStableFunc becoming SortFunc: that sort keeps ties in order
// below thirteen items, or when the scores are already sorted, so here there
// are sixteen with scores that alternate.
func TestManyTiesKeepTheGraphsHitsFirst(t *testing.T) {
	f, _ := personsGraphFixture()
	score := func(i int) float64 { return 0.5 - float64(i%2)/10 }
	for i := range 8 {
		f.search.hits = append(f.search.hits, graph.Hit{Kind: graph.KindAgent, ID: uuid.New(), Name: fmt.Sprintf("agent%d", i), Score: score(i)})
		f.memories.hits = append(f.memories.hits, graph.MemoryHit{ID: uuid.New(), Scope: "team", Text: fmt.Sprintf("fact %d", i), Score: score(i)})
	}

	got := searchOrder(t, f, `{"query":"deploy","kinds":["agents","memories"]}`)
	want := []string{
		"agent:agent0", "agent:agent2", "agent:agent4", "agent:agent6",
		"memory:fact 0", "memory:fact 2", "memory:fact 4", "memory:fact 6",
		"agent:agent1", "agent:agent3",
	}
	if !slices.Equal(got, want) {
		t.Errorf("results = %q, want %q", got, want)
	}
}

// searchOrder is what a search returned, each as kind:name or kind:text.
func searchOrder(t *testing.T, f *graphFixture, args string) []string {
	t.Helper()
	out, err := f.invoke(t, args)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Results []struct{ Kind, Name, Text string } `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	order := make([]string, 0, len(got.Results))
	for _, r := range got.Results {
		order = append(order, r.Kind+":"+cmp.Or(r.Name, r.Text))
	}
	return order
}
