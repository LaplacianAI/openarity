package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// fakeScheduling hands out the two tools, or why, recording what it was asked.
type fakeScheduling struct {
	why   string
	asked []SchedulingRun
	// yes is what TakeYes says, and yesOf the runs that it was asked of.
	yes    string
	yesErr error
	yesOf  []uuid.UUID
	yesIn  SchedulingRun // the last of them
}

func (f *fakeScheduling) TakeYes(_ context.Context, r SchedulingRun) (string, error) {
	f.yesOf, f.yesIn = append(f.yesOf, r.Run), r
	return f.yes, f.yesErr
}

func (f *fakeScheduling) Tools(_ context.Context, r SchedulingRun) ([]agent.Tool, string, error) {
	f.asked = append(f.asked, r)
	if f.why != "" {
		return nil, f.why, nil
	}
	return f.StandIns(), "", nil
}

func (*fakeScheduling) StandIns() []agent.Tool {
	out := make([]agent.Tool, len(ScheduleToolNames))
	for i, n := range ScheduleToolNames {
		out[i] = agent.Tool{
			Name: n, Schema: json.RawMessage(`{"type":"object"}`),
			Invoke: func(context.Context, json.RawMessage) (string, error) { return "made", nil },
		}
	}
	return out
}

func newSchedulingFixture() (*fixture, *fakeScheduling) {
	f := newFixture()
	f.teamModel()
	user := uuid.New()
	f.run.UserID = &user
	s := &fakeScheduling{}
	f.builder.WithScheduling(s)
	return f, s
}

func scheduleToolsIn(built Built) []string {
	var names []string
	for _, t := range built.Spec.Tools {
		if slices.Contains(ScheduleToolNames, t.Name) {
			names = append(names, t.Name)
		}
	}
	return names
}

// The hub holds the tools; an agent holds them only by its own grant. What
// either makes runs itself, but for the built-in orchestrator, which is no
// agent and has none to run.
func TestTheHubAndAnAgentGrantedItHoldTheScheduleTools(t *testing.T) {
	f, s := newSchedulingFixture()
	f.asOrchestrator()
	if got := scheduleToolsIn(f.build(t)); !slices.Equal(got, ScheduleToolNames) {
		t.Fatalf("the hub holds %v, want %v", got, ScheduleToolNames)
	}
	if r := s.asked[0]; r.Self != nil || r.User != *f.run.UserID || r.Session != f.run.SessionID || r.Run != f.run.ID {
		t.Errorf("asked for %+v: the orchestrator is no agent, and asks as the run's person", r)
	}

	f, s = newSchedulingFixture()
	f.run.Hub = true
	if got := scheduleToolsIn(f.build(t)); !slices.Equal(got, ScheduleToolNames) {
		t.Fatalf("an agent that is the hub holds %v, want %v", got, ScheduleToolNames)
	}
	if r := s.asked[0]; r.Self == nil || *r.Self != f.agent.ID {
		t.Errorf("a hub agent's schedule runs %v, want itself", r.Self)
	}

	f, s = newSchedulingFixture()
	if got := scheduleToolsIn(f.build(t)); len(got) != 0 || len(s.asked) != 0 {
		t.Errorf("an agent without the grant holds %v (asked %d times)", got, len(s.asked))
	}
	f.agent.Schedule = true
	f.store.agents[f.agent.ID] = f.agent
	if got := scheduleToolsIn(f.build(t)); !slices.Equal(got, ScheduleToolNames) {
		t.Fatalf("an agent granted it holds %v", got)
	}
	if r := s.asked[0]; r.Self == nil || *r.Self != f.agent.ID {
		t.Errorf("an agent's schedule runs %v, want itself", r.Self)
	}
}

// A delegated run, the builder's, and a run no person is there for hold
// neither tool, and the rules are not asked.
func TestOnlyATopLevelRunForAPersonHoldsTheScheduleTools(t *testing.T) {
	for name, set := range map[string]func(*fixture){
		"delegated": func(f *fixture) { parent := uuid.New(); f.run.ParentRunID = &parent },
		"no person": func(f *fixture) { f.run.UserID = nil },
	} {
		f, s := newSchedulingFixture()
		f.asOrchestrator()
		set(f)
		if got := scheduleToolsIn(f.build(t)); len(got) != 0 || len(s.asked) != 0 {
			t.Errorf("%s: holds %v (asked %d times)", name, got, len(s.asked))
		}
	}
	f, s := newSchedulingFixture()
	f.asBuilder()
	if got := scheduleToolsIn(f.build(t)); len(got) != 0 || len(s.asked) != 0 {
		t.Errorf("the builder holds %v (asked %d times)", got, len(s.asked))
	}
}

// A run the rules refuse is told why, for each tool.
func TestARunThatMayNotScheduleSaysWhy(t *testing.T) {
	f, s := newSchedulingFixture()
	f.asOrchestrator()
	s.why = "the team's settings do not let agents schedule"
	built := f.build(t)
	if got := scheduleToolsIn(built); len(got) != 0 {
		t.Fatalf("holds %v", got)
	}
	var said []string
	for _, u := range built.Unavailable {
		if u.Reason == s.why {
			said = append(said, u.Name)
		}
	}
	if !slices.Equal(said, ScheduleToolNames) {
		t.Errorf("unavailable %+v, want both tools saying why", built.Unavailable)
	}
}

// A run that holds no tools, as the team, its person or its agent may not schedule, still looks whether its
// message is a yes: its person is told that it came to nothing. One of nobody, or a replay, does not.
func TestAYesIsLookedForWhereverOneMayBeSaid(t *testing.T) {
	for name, c := range map[string]struct {
		set       func(*fixture, *fakeScheduling)
		looks     bool
		ungranted bool
	}{
		"the hub":                    {func(f *fixture, _ *fakeScheduling) { f.asOrchestrator() }, true, false},
		"where none may schedule":    {func(f *fixture, s *fakeScheduling) { f.asOrchestrator(); s.why = "the team's settings" }, true, false},
		"an agent without the grant": {func(*fixture, *fakeScheduling) {}, true, true},
		"its replay":                 {func(f *fixture, _ *fakeScheduling) { f.builder.replay = true }, false, false},
		"the builder":                {func(f *fixture, _ *fakeScheduling) { f.asBuilder() }, false, false},
		"no person":                  {func(f *fixture, _ *fakeScheduling) { f.run.UserID = nil }, false, false},
		"delegated":                  {func(f *fixture, _ *fakeScheduling) { f.run.ParentRunID = ptr(uuid.New()) }, false, false},
	} {
		f, s := newSchedulingFixture()
		c.set(f, s)
		built := f.build(t)
		if got := built.takeYes != nil; got != c.looks {
			t.Errorf("%s: it looks for a yes: %v, want %v", name, got, c.looks)
			continue
		}
		if !c.looks {
			continue
		}
		if _, err := built.takeYes(t.Context()); err != nil {
			t.Fatal(err)
		}
		if r := s.yesIn; r.Ungranted != c.ungranted || r.Run != f.run.ID || r.User != *f.run.UserID || r.Session != f.run.SessionID || r.Team != f.run.TeamID {
			t.Errorf("%s: it is looked for in %+v", name, r)
		}
	}
}

// A replay holds the tools as stand-ins: named as the run's, never made.
func TestAReplayHoldsTheScheduleToolsAsStandIns(t *testing.T) {
	f, s := newSchedulingFixture()
	f.asOrchestrator()
	f.builder.replay = true
	built := f.build(t)
	if got := scheduleToolsIn(built); !slices.Equal(got, ScheduleToolNames) || len(s.asked) != 0 {
		t.Fatalf("a replay holds %v (asked %d times)", got, len(s.asked))
	}
	for _, tl := range built.Spec.Tools {
		if !slices.Contains(ScheduleToolNames, tl.Name) {
			continue
		}
		r, _, err := tl.Call(t.Context(), json.RawMessage(`{}`))
		if r.Output == "made" || (err == nil && !strings.Contains(r.Output, "Not made")) {
			t.Errorf("%s in a replay answered %q, %v: want it not made", tl.Name, r.Output, err)
		}
	}
}

// A schedule runs the agent talking, or one it may hand work to; another
// agent is refused.
func TestAScheduleNamesOnlyAnAgentTheRunMayHandWorkTo(t *testing.T) {
	f, _ := newSchedulingFixture()
	if id, err := f.builder.schedulable(t.Context(), f.agent, f.run, strings.ToUpper(f.agent.Name)); err != nil || id != f.agent.ID {
		t.Errorf("naming itself where it hands no work = %s, %v", id, err)
	}
	ds, _ := f.withTeam(1)
	other := db.Agent{ID: uuid.New(), TeamID: f.run.TeamID, Name: "billing"}
	ds.agents = append(ds.agents, other)

	f.agent.Delegation = "none"
	if _, err := f.builder.schedulable(t.Context(), f.agent, f.run, "billing"); err == nil {
		t.Error("an agent that hands no work on named another")
	}
	if id, err := f.builder.schedulable(t.Context(), f.agent, f.run, f.agent.Name); err != nil || id != f.agent.ID {
		t.Errorf("naming itself = %s, %v", id, err)
	}
	f.agent.Delegation = "listed"
	ds.delegates[f.agent.ID] = []uuid.UUID{other.ID}
	if id, err := f.builder.schedulable(t.Context(), f.agent, f.run, "billing"); err != nil || id != other.ID {
		t.Errorf("a listed delegate = %s, %v", id, err)
	}
	if _, err := f.builder.schedulable(t.Context(), f.agent, f.run, "nobody"); err == nil || !strings.Contains(err.Error(), "no agent") {
		t.Errorf("an agent not in the team: %v", err)
	}
}

// Calling any tool but the two and plan marks the run as having read, found
// tools too; the schedule tools are told so.
func TestACallMarksTheRunAsHavingRead(t *testing.T) {
	tool := func(name string) agent.Tool {
		return agent.Tool{Name: name, Invoke: func(context.Context, json.RawMessage) (string, error) { return "", nil }}
	}
	found := agent.Tool{Name: "github__search", Result: func(context.Context, json.RawMessage) (agent.ToolResult, error) {
		return agent.ToolResult{}, nil
	}}
	built := Built{outside: &atomic.Bool{}}
	built.Spec.Tools = []agent.Tool{tool("schedule"), tool("watch"), tool(PlanToolName), tool("web_fetch")}
	built.Spec.Discovery = &agent.Discovery{Tools: []agent.Tool{found}}
	built.noteReads()

	call := func(tl agent.Tool) {
		t.Helper()
		if _, _, err := tl.Call(t.Context(), json.RawMessage(`{}`)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tl := range built.Spec.Tools[:3] {
		call(tl)
	}
	if built.outside.Load() {
		t.Fatal("the schedule tools or plan marked the run as having read")
	}
	call(built.Spec.Tools[3])
	if !built.outside.Load() {
		t.Error("web_fetch did not mark the run")
	}
	built.outside.Store(false)
	call(built.Spec.Discovery.Tools[0])
	if !built.outside.Load() {
		t.Error("a found tool did not mark the run")
	}
}

// What the schedule tools are told is the flag a build of the run sets.
func TestTheScheduleToolsReadTheRunsFlag(t *testing.T) {
	f, s := newSchedulingFixture()
	f.asOrchestrator()
	built := f.build(t)
	read := s.asked[0].ReadOutside
	if read() {
		t.Fatal("a new run has read")
	}
	for _, tl := range built.Spec.Tools {
		if tl.Name == GraphToolName {
			_, _, _ = tl.Call(t.Context(), json.RawMessage(`{"query":"x"}`))
		}
	}
	if !read() {
		t.Error("a call to graph is not seen by the schedule tools")
	}

	// A list, which the tools mark themselves, is seen too.
	f.build(t)
	r := s.asked[len(s.asked)-1]
	if r.ReadOutside() {
		t.Fatal("a new run has read")
	}
	r.NoteRead()
	if !r.ReadOutside() {
		t.Error("a list the tools noted is not seen by them")
	}
}

// A yes is taken before the agent is asked, which reads with its person's words what came of it. One
// that could not be taken stops no run: the agent still has the tool.
func TestAnAgentIsToldOfAYesThatWasTaken(t *testing.T) {
	for name, c := range map[string]struct {
		yes  string
		err  error
		want bool
	}{
		"taken":     {"[Confirmed the daily summary.]", nil, true},
		"not a yes": {"", nil, false},
		"failed":    {"", errors.New("the database is down"), false},
	} {
		t.Run(name, func(t *testing.T) {
			model := newScripted(answer("It runs from tomorrow.", 1, 1))
			f := newExecFixture(t, model)
			f.channelRun(t)
			f.mustExec(t, `UPDATE runs SET user_id = (SELECT user_id FROM messages WHERE id = runs.message_id) WHERE id = $1`, f.run)
			f.mustExec(t, `UPDATE agents SET schedule = true WHERE id = $1`, f.agent)
			s := &fakeScheduling{yes: c.yes, yesErr: c.err}
			f.exec.builder.WithScheduling(s)

			f.mustExecute(t)
			f.wantAnswer(t, "It runs from tomorrow.")
			if len(s.yesOf) != 1 || s.yesOf[0] != f.run {
				t.Errorf("it was asked of %v, want once of %s", s.yesOf, f.run)
			}
			if got := strings.Contains(textOf(model.requests()[0].Messages), "Confirmed the daily summary"); got != c.want {
				t.Errorf("the agent is told of it: %v, want %v", got, c.want)
			}
		})
	}
}
