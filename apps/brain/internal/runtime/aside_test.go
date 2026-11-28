package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// asideRows is a store for side answers: the steers still unread, the tree's
// work, and each steer marked.
type asideRows struct {
	mu        sync.Mutex
	steers    []db.UnreadSteersRow
	work      []db.ListTreeEventsTailRow
	afters    []int64
	annotated map[int64]string
	said      int64
	posted    []db.InsertSaidReplyParams
}

func (s *asideRows) UnreadSteers(_ context.Context, arg db.UnreadSteersParams) ([]db.UnreadSteersRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.afters = append(s.afters, arg.After)
	var out []db.UnreadSteersRow
	for _, st := range s.steers {
		if st.ID > arg.After {
			out = append(out, st)
		}
	}
	return out, nil
}

func (s *asideRows) AnnotateSteer(_ context.Context, arg db.AnnotateSteerParams) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.annotated == nil {
		s.annotated = map[int64]string{}
	}
	s.annotated[arg.ID] = arg.Suffix
	return 1, nil
}

func (s *asideRows) ListTreeEventsTail(context.Context, db.ListTreeEventsTailParams) ([]db.ListTreeEventsTailRow, error) {
	return s.work, nil
}

func (s *asideRows) GetReplyReach(context.Context, uuid.UUID) (db.GetReplyReachRow, error) {
	return db.GetReplyReachRow{}, nil
}

func (s *asideRows) InsertSaidReply(_ context.Context, arg db.InsertSaidReplyParams) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.posted = append(s.posted, arg)
	return 1, nil
}

func (s *asideRows) CountSaidInTree(context.Context, uuid.UUID) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.said, nil
}

type asideFixture struct {
	rows  *asideRows
	model *scripted
	calls *busyCalls
	now   time.Time
	a     *aside
	said  []stream.Said
	spent []agent.UsageEvent
}

// newAside is a root on a channel, busy in a call since the fixture's
// clock began, with one steer unread.
func newAside(t *testing.T, model *scripted) *asideFixture {
	t.Helper()
	f := &asideFixture{
		rows:  &asideRows{steers: []db.UnreadSteersRow{{ID: 7, Text: "Asha: what is the status?"}}},
		model: model,
		now:   time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC),
	}
	f.calls = newBusyCalls(func() time.Time { return f.now })
	f.calls.track(agent.ToolCallEvent{ID: "c1", Name: DelegateToolName})
	f.now = f.now.Add(asideAfter)
	run := db.Run{ID: uuid.New(), AgentName: "hub", Input: "Refund the duplicate charge on order 4411."}
	run.RootRunID = run.ID
	saying := &replying{
		store: f.rows, run: run, toChannel: true,
		note: func(_ context.Context, kind string, p any) (int32, error) {
			if said, ok := p.(stream.Said); ok && kind == "said" {
				f.said = append(f.said, said)
			}
			return int32(len(f.said)), nil
		},
	}
	f.a = &aside{
		store: f.rows, client: model, model: agent.ModelRef{Name: "test/model", MaxTokens: 4096}, run: run,
		saying: saying, calls: f.calls, lines: newSoftLines(maxTokens, 0),
		spend:  func(_ context.Context, u agent.UsageEvent) error { f.spent = append(f.spent, u); return nil },
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)), now: func() time.Time { return f.now },
		busyFor: asideAfter,
	}
	return f
}

// A message written while the root is busy in a long call is answered
// beside it: one short request with no tools, from the task and the tree's
// work, said and posted as reply says it, counted, and marked for the loop.
func TestAMessageWrittenDuringALongCallIsAnsweredBesideIt(t *testing.T) {
	t.Parallel()
	f := newAside(t, newScripted(answer("billing is refunding re_118 now.", 40, 9)))
	f.rows.work = []db.ListTreeEventsTailRow{
		{AgentName: "billing", Delegated: true, Kind: "tool_call", Payload: []byte(`{"name":"stripe__refund","arguments":"{\"secret\":1}"}`)},
		{AgentName: "hub", Kind: "delegated", Payload: []byte(`{"agent":"billing"}`)},
		{AgentName: "hub", Kind: "tool_call", Payload: []byte(`{"name":"delegate"}`)},
	}

	if err := f.a.tick(t.Context()); err != nil {
		t.Fatal(err)
	}

	reqs := f.model.requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests, want 1", len(reqs))
	}
	req := reqs[0]
	asked := lastUser(req.Messages)
	if len(req.Tools) != 0 || req.Model.MaxTokens != asideMaxTokens || !strings.Contains(req.System[0].Text, "You are hub") {
		t.Errorf("request = %+v, want a short one with no tools as the run's agent", req)
	}
	for _, want := range []string{"Refund the duplicate charge", "- hub handed a task to billing\n- billing called stripe__refund", "Asha: what is the status?"} {
		if !strings.Contains(asked, want) {
			t.Errorf("the request reads %q, want %q in it", asked, want)
		}
	}
	if strings.Contains(asked, "secret") || strings.Contains(asked, "called delegate") {
		t.Errorf("the request reads %q: a call's arguments, or a call its own event tells", asked)
	}
	if len(f.said) != 1 || f.said[0] != (stream.Said{ToolCallID: "aside:7", Agent: "hub", Text: "billing is refunding re_118 now."}) {
		t.Errorf("said %+v", f.said)
	}
	if len(f.rows.posted) != 1 || f.rows.posted[0].Text != "billing is refunding re_118 now." {
		t.Errorf("posted %+v", f.rows.posted)
	}
	if len(f.spent) != 1 || f.spent[0].Usage.InputTokens != 40 || f.spent[0].Model != "test/model" {
		t.Errorf("spent %+v, want the side request counted", f.spent)
	}
	if got := f.rows.annotated[7]; got != "\n\n[You already answered this while you worked: billing is refunding re_118 now.]" {
		t.Errorf("the steer is marked %q", got)
	}

	// Answered once: the next tick asks for what came after it.
	if err := f.a.tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(f.model.requests()) != 1 || f.rows.afters[len(f.rows.afters)-1] != 7 {
		t.Errorf("the steer was answered again; read after %v", f.rows.afters)
	}
}

// A run not busy in a call, or not for long, reads the message itself soon:
// nothing is answered beside it. Nor once it has made its side requests,
// nor once it is wrapping up.
func TestNoSideAnswerWhenTheRunIsNotLongBusy(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]func(*asideFixture){
		"no call open":     func(f *asideFixture) { f.calls.track(agent.ToolResultEvent{ID: "c1"}) },
		"a short call":     func(f *asideFixture) { f.now = f.now.Add(-time.Second) },
		"no requests left": func(f *asideFixture) { f.a.tried = asidesPerRun },
		"wrapping up":      func(f *asideFixture) { f.a.lines.wrapped.Store(true) },
		"nothing written":  func(f *asideFixture) { f.rows.steers = nil },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newAside(t, newScripted(answer("x", 1, 1)))
			set(f)
			if err := f.a.tick(t.Context()); err != nil {
				t.Fatal(err)
			}
			if n := len(f.model.requests()); n != 0 || len(f.said) != 0 {
				t.Errorf("%d requests, said %v; want none", n, f.said)
			}
		})
	}
}

// A side request that fails is dropped: nothing said or marked, so the loop
// answers the message as it would have; it counts, so a model that keeps
// failing is asked at most asidesPerRun times.
func TestASideAnswerThatFailsIsDropped(t *testing.T) {
	t.Parallel()
	turns := make([]turn, asidesPerRun+1)
	for i := range turns {
		turns[i] = turn{err: errors.New("model down")}
	}
	f := newAside(t, newScripted(turns...))
	for range asidesPerRun + 1 {
		if err := f.a.tick(t.Context()); err == nil {
			// The last tick has no requests left and asks nothing.
			continue
		}
	}
	if n := len(f.model.requests()); n != asidesPerRun {
		t.Errorf("%d requests, want %d", n, asidesPerRun)
	}
	if len(f.said) != 0 || len(f.rows.annotated) != 0 || len(f.spent) != 0 {
		t.Errorf("said %v, marked %v, spent %v; want nothing", f.said, f.rows.annotated, f.spent)
	}
}

// The tree has told its person all it may: the side answer is not said, and
// the steer is left for the loop, unmarked.
func TestASideAnswerKeepsTheTreesLimit(t *testing.T) {
	t.Parallel()
	f := newAside(t, newScripted(answer("billing is on it.", 1, 1)))
	f.rows.said = repliesPerTree
	if err := f.a.tick(t.Context()); err == nil {
		t.Fatal("a tree past its limit was told more")
	}
	if len(f.said) != 0 || len(f.rows.annotated) != 0 {
		t.Errorf("said %v, marked %v", f.said, f.rows.annotated)
	}
}

// A dashboard run's side answer is its said event alone: nothing posted.
func TestOnTheDashboardASideAnswerIsAnEvent(t *testing.T) {
	t.Parallel()
	f := newAside(t, newScripted(answer("billing is on it.", 1, 1)))
	f.a.saying.toChannel = false
	if err := f.a.tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(f.said) != 1 || len(f.rows.posted) != 0 {
		t.Errorf("said %v, posted %v; want the event alone", f.said, f.rows.posted)
	}
}

// Only a root that answers a person, with a client to ask with, answers
// beside its loop: never a delegate, nor a run answering nobody.
func TestOnlyARootThatAnswersAPersonAnswersBeside(t *testing.T) {
	t.Parallel()
	root := db.Run{ID: uuid.New()}
	parent := uuid.New()
	for name, c := range map[string]struct {
		run    db.Run
		saying *replying
		want   bool
	}{
		"a root answering a person": {root, &replying{}, true},
		"a delegate":                {db.Run{ID: uuid.New(), ParentRunID: &parent}, &replying{}, false},
		"a run answering nobody":    {root, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			asked := false
			e := &Executor{
				logger: slog.New(slog.NewTextHandler(io.Discard, nil)), asideEvery: time.Hour,
				asides: func(agent.Endpoint) (agent.ModelClient, error) { asked = true; return newScripted(), nil },
			}
			stop := e.startAside(t.Context(), c.run, Built{saying: c.saying}, newBusyCalls(time.Now), newSoftLines(1, 0))
			stop()
			if asked != c.want {
				t.Errorf("watched = %v, want %v", asked, c.want)
			}
		})
	}
}

// End to end: the hub hands billing a slow task, the person writes while it
// works, and is answered beside it; the hub, back from its call, reads the
// message marked answered, and the side request is counted as the run's.
func TestARootBusyInADelegateAnswersWhatThePersonWrote(t *testing.T) {
	f := newExecFixture(t, nil)
	f.teamLead(t)
	var session, channel uuid.UUID
	f.mustScan(t, `SELECT session_id FROM runs WHERE id = $1`, []any{f.run}, &session)
	f.mustScan(t, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'telegram', 'bot') RETURNING id`,
		[]any{f.team}, &channel)
	f.mustExec(t, `UPDATE sessions SET channel_id = $1, provider_ref = '42' WHERE id = $2`, channel, session)
	slow := answer("re_118", 1, 1)
	slow.delay = 2 * time.Second
	f.model = newScripted(callTool("c1", DelegateToolName, delegateArgs), slow, answer("Refunded: re_118.", 10, 5))
	f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) { return f.model, nil },
		agent.Endpoint{BaseURL: "http://model.test"})
	f.exec.builder.WithReplies(f.store)
	side := newScripted(answer("billing is refunding the charge now.", 30, 8))
	f.exec.WithAsides(func(agent.Endpoint) (agent.ModelClient, error) { return side, nil })
	f.exec.asideEvery, f.exec.asideAfter = 50*time.Millisecond, 300*time.Millisecond
	f.exec.kickEvent = (&stepKicks{}).kick
	f.answersAChannel(t)

	// Written once billing works, as a person's message steers the hub.
	go func() {
		for range 200 {
			var n int
			_ = f.raw.QueryRow(t.Context(), `SELECT count(*) FROM runs WHERE parent_run_id = $1`, f.run).Scan(&n)
			if n > 0 {
				_ = f.store.AddSteer(t.Context(), db.AddSteerParams{RunID: f.run, Text: "Asha: what is the status?"})
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	var payload []byte
	f.mustScan(t, `SELECT payload FROM run_events WHERE run_id = $1 AND kind = 'said'`, []any{f.run}, &payload)
	var said stream.Said
	if err := json.Unmarshal(payload, &said); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(said.ToolCallID, "aside:") || said.Text != "billing is refunding the charge now." {
		t.Errorf("said %+v, want the side answer", said)
	}
	var posted string
	f.mustScan(t, `SELECT text FROM replies WHERE run_id = $1 AND kind = 'event'`, []any{f.run}, &posted)
	if posted != "billing is refunding the charge now." {
		t.Errorf("posted %q", posted)
	}
	reqs := f.model.requests()
	back := reqs[len(reqs)-1]
	if !strings.Contains(textOf(back.Messages), "Asha: what is the status?\n\n[You already answered this while you worked: billing is refunding the charge now.]") {
		t.Errorf("the hub's request after its call reads %q, want the message marked answered", textOf(back.Messages))
	}
	var input int64
	f.mustScan(t, `SELECT input_tokens FROM runs WHERE id = $1`, []any{f.run}, &input)
	if input != 10+10+30 {
		t.Errorf("the hub's input tokens = %d, want its two requests and the side one", input)
	}
}
