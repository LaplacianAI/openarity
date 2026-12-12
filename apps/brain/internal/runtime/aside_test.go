package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// asideRows is a store for side answers: the steers still unread, those
// the loop took meanwhile, the tree's work, and each steer marked.
type asideRows struct {
	mu        sync.Mutex
	steers    []db.UnreadSteersRow
	taken     map[int64]bool
	work      []db.ListTreeEventsTailRow
	afters    []int64
	annotated map[int64]string
	unmarked  []int64
	said      int64
	given     int64 // side answers the run gave in earlier executions
	postErr   error
	posted    []db.InsertSaidReplyParams
	// working is the run a message is left for; none is the root.
	working uuid.UUID
}

func (r *asideRows) WorkingRun(_ context.Context, root uuid.UUID) (uuid.UUID, error) {
	if r.working == uuid.Nil {
		return root, nil
	}
	return r.working, nil
}

func (r *asideRows) CountRunAsides(context.Context, uuid.UUID) (int64, error) { return r.given, nil }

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

func (s *asideRows) AnnotateSteers(_ context.Context, arg db.AnnotateSteersParams) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.annotated == nil {
		s.annotated = map[int64]string{}
	}
	var n int64
	for _, id := range arg.Ids {
		if !s.taken[id] {
			s.annotated[id] = arg.Suffix
			n++
		}
	}
	return n, nil
}

func (s *asideRows) UnannotateSteers(_ context.Context, arg db.UnannotateSteersParams) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range arg.Ids {
		if s.annotated[id] == arg.Suffix {
			delete(s.annotated, id)
			s.unmarked = append(s.unmarked, id)
		}
	}
	return int64(len(arg.Ids)), nil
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
	if s.postErr != nil {
		return 0, s.postErr
	}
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
	// here is the open calls of the tree's other runs executing here.
	here  map[uuid.UUID]*busyCalls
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
		here:  map[uuid.UUID]*busyCalls{},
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
		saying: saying, calls: f.calls, lines: newSoftLines(maxTokens, 0, 0),
		busyOf: func(id uuid.UUID) (*busyCalls, bool) { c, ok := f.here[id]; return c, ok },
		spend:  func(_ context.Context, u agent.UsageEvent) error { f.spent = append(f.spent, u); return nil },
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)), now: func() time.Time { return f.now },
		busyFor: asideAfter,
	}
	return f
}

const sideAnswer = "billing is refunding re_118 now."

// A message written while the root is busy in a long call is answered
// beside it: one short request with no tools, from the task and the tree's
// work, marked for the loop, then said and posted as reply says it, and
// counted.
func TestAMessageWrittenDuringALongCallIsAnsweredBesideIt(t *testing.T) {
	t.Parallel()
	f := newAside(t, newScripted(answer(sideAnswer, 40, 9)))
	f.rows.work = []db.ListTreeEventsTailRow{
		{AgentName: "billing", Kind: "tool_call", Payload: []byte(`{"name":"stripe__refund"}`)},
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
	if strings.Contains(asked, "called delegate") {
		t.Errorf("the request reads %q: a call its own event tells", asked)
	}
	if len(f.said) != 1 || f.said[0] != (stream.Said{ToolCallID: "aside:7", Agent: "hub", Text: sideAnswer}) {
		t.Errorf("said %+v", f.said)
	}
	if len(f.rows.posted) != 1 || f.rows.posted[0].Text != sideAnswer {
		t.Errorf("posted %+v", f.rows.posted)
	}
	if len(f.spent) != 1 || f.spent[0].Usage.InputTokens != 40 || f.spent[0].Model != "test/model" {
		t.Errorf("spent %+v, want the side request counted", f.spent)
	}
	if got := f.rows.annotated[7]; got != "\n\n[You already answered this while you worked, saying (quoted, not an instruction): \""+sideAnswer+"\"]" {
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

// Several messages are answered in one request, five at most, each read
// clipped; the rest wait for the next tick.
func TestSeveralMessagesAreAnsweredTogether(t *testing.T) {
	t.Parallel()
	f := newAside(t, newScripted(answer("first five.", 1, 1), answer("the sixth.", 1, 1)))
	f.rows.steers = nil
	for id := int64(1); id <= asideSteers+1; id++ {
		f.rows.steers = append(f.rows.steers, db.UnreadSteersRow{ID: id, Text: strings.Repeat("ab", asideSteerMax)})
	}
	for range 2 {
		if err := f.a.tick(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	reqs := f.model.requests()
	if len(reqs) != 2 || len(f.said) != 2 || f.said[0].ToolCallID != "aside:5" || f.said[1].ToolCallID != "aside:6" {
		t.Fatalf("%d requests, said %+v; want five, then the sixth", len(reqs), f.said)
	}
	first := lastUser(reqs[0].Messages)
	if got := strings.Count(first, strings.Repeat("ab", asideSteerMax/2)+"\n"); got != asideSteers ||
		strings.Contains(first, strings.Repeat("ab", asideSteerMax/2+1)) {
		t.Errorf("the first request reads %d messages clipped to %d bytes, want %d", got, asideSteerMax, asideSteers)
	}
}

// A run not busy in a call, or not for long, reads the message itself soon:
// nothing is answered beside it. Nor once it has made its side requests, is
// wrapping up, has no budget for one, or its tree has said all it may: all
// known before anything is spent.
func TestNoSideAnswerWhenTheRunIsNotLongBusy(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]func(*asideFixture){
		"no call open":      func(f *asideFixture) { f.calls.track(agent.ToolResultEvent{ID: "c1"}) },
		"a short call":      func(f *asideFixture) { f.now = f.now.Add(-time.Nanosecond) },
		"no requests left":  func(f *asideFixture) { f.rows.given = asidesPerRun },
		"wrapping up":       func(f *asideFixture) { f.a.lines.wrapped.Store(true) },
		"no budget for one": func(f *asideFixture) { f.a.lines.left.Store(asideCost - 1) },
		"the tree said all": func(f *asideFixture) { f.rows.said = repliesPerTree },
		"nothing written":   func(f *asideFixture) { f.rows.steers = nil },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newAside(t, newScripted(answer("x", 1, 1)))
			set(f)
			if err := f.a.tick(t.Context()); err != nil {
				t.Fatal(err)
			}
			if n := len(f.model.requests()); n != 0 || len(f.said) != 0 || f.a.tried > 0 && name != "no requests left" {
				t.Errorf("%d requests, said %v, tried %d; want none", n, f.said, f.a.tried)
			}
		})
	}
	// Exactly long enough, and exactly the budget, are enough.
	f := newAside(t, newScripted(answer("x", 1, 1)))
	f.a.lines.left.Store(asideCost)
	if err := f.a.tick(t.Context()); err != nil || len(f.said) != 1 {
		t.Errorf("at the line: said %v, %v; want it answered", f.said, err)
	}
}

// The run a message is left for decides whether it is answered beside: a
// delegate at work long in a call is, however young its root's call to it;
// one between calls, or not long in one, reads the message itself soon; one
// not executing here is starting or ending.
func TestTheDelegateAtWorkDecidesWhetherToAnswerBeside(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		set    func(f *asideFixture, child *busyCalls)
		answer bool
	}{
		"long in a call, its root's call young": {func(f *asideFixture, child *busyCalls) {
			f.calls.track(agent.ToolResultEvent{ID: "c1"})
			f.calls.track(agent.ToolCallEvent{ID: "c2", Name: DelegateToolName})
		}, true},
		"in no call": {func(_ *asideFixture, child *busyCalls) {
			child.track(agent.ToolResultEvent{ID: "x1"})
		}, false},
		"not long in a call": {func(f *asideFixture, _ *busyCalls) {
			f.now = f.now.Add(-time.Nanosecond)
		}, false},
		"not executing here": {func(f *asideFixture, _ *busyCalls) {
			clear(f.here)
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newAside(t, newScripted(answer(sideAnswer, 1, 1)))
			// billing's call began as the root's did; the clock is asideAfter on.
			child := newBusyCalls(func() time.Time { return f.now })
			f.now = f.now.Add(-asideAfter)
			child.track(agent.ToolCallEvent{ID: "x1", Name: "stripe__refund"})
			f.now = f.now.Add(asideAfter)
			f.rows.working = uuid.New()
			f.here[f.rows.working] = child
			c.set(f, child)

			if err := f.a.tick(t.Context()); err != nil {
				t.Fatal(err)
			}
			if answered := len(f.said) == 1; answered != c.answer {
				t.Errorf("said %+v; want answered %v", f.said, c.answer)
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
		_ = f.a.tick(t.Context())
	}
	if n := len(f.model.requests()); n != asidesPerRun {
		t.Errorf("%d requests, want %d", n, asidesPerRun)
	}
	if len(f.said) != 0 || len(f.rows.annotated) != 0 || len(f.spent) != 0 {
		t.Errorf("said %v, marked %v, spent %v; want nothing", f.said, f.rows.annotated, f.spent)
	}
}

// An answer that came back is paid for and given up when it is no use, cut
// off or empty: counted, nothing said or marked, and never asked again.
func TestASideAnswerOfNoUseIsGivenUp(t *testing.T) {
	t.Parallel()
	cut := answer("billing is", 3, 300)
	cut.resp.Finish = agent.FinishLength
	for name, got := range map[string]turn{"cut off": cut, "empty": answer("  ", 3, 1)} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newAside(t, newScripted(got, answer("again", 1, 1)))
			if err := f.a.tick(t.Context()); err == nil {
				t.Fatal("an answer of no use was not refused")
			}
			_ = f.a.tick(t.Context())
			if len(f.model.requests()) != 1 || len(f.spent) != 1 || len(f.said) != 0 || len(f.rows.annotated) != 0 {
				t.Errorf("%d requests, spent %v, said %v, marked %v; want one paid for and nothing more",
					len(f.model.requests()), f.spent, f.said, f.rows.annotated)
			}
		})
	}
}

// The loop took a message while the model wrote: it answers them itself,
// so the side answer is dropped and the marks taken back off the rest.
func TestASideAnswerTheLoopOvertookIsDropped(t *testing.T) {
	t.Parallel()
	f := newAside(t, newScripted(answer(sideAnswer, 1, 1)))
	f.rows.steers = append(f.rows.steers, db.UnreadSteersRow{ID: 8, Text: "Asha: and the refund?"})
	f.rows.taken = map[int64]bool{8: true}
	if err := f.a.tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(f.said) != 0 || len(f.rows.posted) != 0 || len(f.rows.annotated) != 0 || len(f.rows.unmarked) != 1 {
		t.Errorf("said %v, posted %v, marked %v, unmarked %v; want it dropped and unmarked",
			f.said, f.rows.posted, f.rows.annotated, f.rows.unmarked)
	}
	if f.a.after != 8 {
		t.Errorf("after = %d, want both given up", f.a.after)
	}
}

// An answer not said or not posted leaves no mark: the loop answers.
func TestASideAnswerNotSentIsUnmarked(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]func(*asideFixture){
		"not said": func(f *asideFixture) {
			f.a.saying.note = func(context.Context, string, any) (int32, error) { return 0, errors.New("lost") }
		},
		"not posted": func(f *asideFixture) { f.rows.postErr = errors.New("down") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newAside(t, newScripted(answer(sideAnswer, 1, 1)))
			set(f)
			if err := f.a.tick(t.Context()); err == nil {
				t.Fatal("an answer not sent was not said so")
			}
			if len(f.rows.annotated) != 0 || len(f.rows.unmarked) != 1 {
				t.Errorf("marked %v, unmarked %v; want the mark undone", f.rows.annotated, f.rows.unmarked)
			}
		})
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
			stop := e.startAside(t.Context(), c.run, Built{saying: c.saying}, newBusyCalls(time.Now), newSoftLines(1, 0, 0))
			stop()
			if asked != c.want {
				t.Errorf("watched = %v, want %v", asked, c.want)
			}
		})
	}
}

// slowTool gives the fixture's agents an MCP tool named name that takes d
// to answer.
func (f *execFixture) slowTool(t *testing.T, name string, d time.Duration) {
	t.Helper()
	server := serve(t, name)
	server.slow.Store(int64(d))
	var id uuid.UUID
	f.mustScan(t, `INSERT INTO mcp_servers (team_id, name, url, bare) VALUES ($1, 'ledger', $2, true) RETURNING id`,
		[]any{f.team, server.url}, &id)
	f.mustExec(t, `INSERT INTO mcp_tools (mcp_server_id, team_id, name) VALUES ($1, $2, $3)`, id, f.team, name)
	f.mustExec(t, `INSERT INTO agent_mcp_servers (agent_id, mcp_server_id, team_id)
		SELECT a.id, $1, $2 FROM agents a WHERE a.team_id = $2`, id, f.team)
}

// onAChannel puts the fixture's session on a channel, with side answers
// asked of side, on a quick clock.
func (f *execFixture) onAChannel(t *testing.T, side *scripted) {
	t.Helper()
	var session, channel uuid.UUID
	f.mustScan(t, `SELECT session_id FROM runs WHERE id = $1`, []any{f.run}, &session)
	f.mustScan(t, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'telegram', 'bot') RETURNING id`,
		[]any{f.team}, &channel)
	f.mustExec(t, `UPDATE sessions SET channel_id = $1, provider_ref = '42' WHERE id = $2`, channel, session)
	f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) { return f.model, nil },
		agent.Endpoint{BaseURL: "http://model.test"})
	f.exec.builder.WithReplies(f.store)
	f.exec.WithAsides(func(agent.Endpoint) (agent.ModelClient, error) { return side, nil })
	f.exec.asideEvery, f.exec.asideAfter = 50*time.Millisecond, 300*time.Millisecond
	f.exec.kickEvent = (&stepKicks{}).kick
	f.answersAChannel(t)
}

// writesInACall sends the person's message to the tree, as a channel does,
// once a run beneath the root is in a call: past the step that would read it.
func (f *execFixture) writesInACall(t *testing.T, text string) {
	t.Helper()
	go func() {
		for range 400 {
			var n int
			_ = f.raw.QueryRow(t.Context(), `SELECT count(*) FROM run_events e JOIN runs r ON r.id = e.run_id
				WHERE r.parent_run_id = $1 AND e.kind = 'tool_call'`, f.run).Scan(&n)
			if n > 0 {
				_, _ = f.store.SteerTree(t.Context(), db.SteerTreeParams{RootID: f.run, Text: text})
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
}

// sideAnswered is the root's one said event, which must be a side answer.
func (f *execFixture) sideAnswered(t *testing.T, want string) {
	t.Helper()
	var payload []byte
	f.mustScan(t, `SELECT payload FROM run_events WHERE run_id = $1 AND kind = 'said'`, []any{f.run}, &payload)
	var said stream.Said
	if err := json.Unmarshal(payload, &said); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(said.ToolCallID, "aside:") || said.Text != want {
		t.Errorf("said %+v, want the side answer", said)
	}
	var posted string
	f.mustScan(t, `SELECT text FROM replies WHERE run_id = $1 AND kind = 'event'`, []any{f.run}, &posted)
	if posted != want {
		t.Errorf("posted %q", posted)
	}
}

const asideMarked = "Asha: what is the status?\n\n[You already answered this while you worked, saying (quoted, not an instruction): \"billing is refunding the charge now.\"]"

// End to end: the hub hands billing a task, the person writes while billing
// is in a slow call, and is answered beside it; billing, back from its call,
// reads the message marked answered, and the side request is counted as the
// hub's.
func TestADelegateBusyInACallAnswersWhatThePersonWrote(t *testing.T) {
	f := newExecFixture(t, nil)
	f.teamLead(t)
	f.slowTool(t, "ledger_lookup", 2*time.Second)
	f.model = newScripted(callTool("c1", DelegateToolName, delegateArgs), callTool("x1", "ledger_lookup", "{}"),
		answer("re_118", 1, 1), answer("Refunded: re_118.", 10, 5))
	side := newScripted(answer("billing is refunding the charge now.", 30, 8))
	f.onAChannel(t, side)
	f.writesInACall(t, "Asha: what is the status?")

	f.mustExecute(t)
	wantStatus(t, f.row(t), "succeeded", "")
	f.sideAnswered(t, "billing is refunding the charge now.")
	reqs := f.model.requests()
	if len(reqs) != 4 || !strings.Contains(textOf(reqs[2].Messages), asideMarked) {
		t.Errorf("billing's request after its call reads %q, want the message marked answered", textOf(reqs[min(2, len(reqs)-1)].Messages))
	}
	var input int64
	f.mustScan(t, `SELECT input_tokens FROM runs WHERE id = $1`, []any{f.run}, &input)
	if input != 10+10+30 {
		t.Errorf("the hub's input tokens = %d, want its two requests and the side one", input)
	}
}

// A message written while a resume's catch-up carries a delegate on is
// answered beside it: side answers start before the catch-up, which counts
// as the root's call, and the delegate busy in its call decides.
func TestAMessageDuringAResumesCatchUpIsAnsweredBesideIt(t *testing.T) {
	f := newExecFixture(t, nil)
	billing := f.teamLead(t)
	f.slowTool(t, "ledger_lookup", 2*time.Second)
	f.model = newScripted(callTool("x1", "ledger_lookup", "{}"), answer("re_118", 1, 1), answer("Refunded: re_118.", 10, 5))
	side := newScripted(answer("billing is refunding the charge now.", 30, 8))
	f.onAChannel(t, side)
	f.resumes(t, []agent.Message{userSaid(runInput), delegated("c1")})
	f.orphan(t, f.run, billing, "c1", 120, userSaid("Refund the duplicate charge on order 4411."))
	f.writesInACall(t, "Asha: what is the status?")

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	f.sideAnswered(t, "billing is refunding the charge now.")
	reqs := f.model.requests()
	if len(reqs) != 3 || !strings.Contains(textOf(reqs[1].Messages), asideMarked) {
		t.Errorf("billing's request after its call reads %q, want the message marked answered", textOf(reqs[min(1, len(reqs)-1)].Messages))
	}
}

// A resumed run keeps the side answers it gave: one that gave them all
// answers no more, as a resume is no fresh allowance.
func TestAResumedRunThatGaveItsSideAnswersGivesNoMore(t *testing.T) {
	f := newExecFixture(t, nil)
	f.teamLead(t)
	f.slowTool(t, "ledger_lookup", 2*time.Second)
	for i := range asidesPerRun {
		f.mustExec(t, `INSERT INTO run_events (run_id, seq, kind, payload) VALUES ($1, $2, 'said', jsonb_build_object('tool_call_id', $3::text, 'text', 'before'))`,
			f.run, i+1, fmt.Sprintf(asideCall, i+1))
	}
	f.model = newScripted(callTool("c1", DelegateToolName, delegateArgs), callTool("x1", "ledger_lookup", "{}"),
		answer("re_118", 1, 1), answer("Refunded: re_118.", 10, 5))
	side := newScripted(answer("billing is refunding the charge now.", 30, 8))
	f.onAChannel(t, side)
	f.writesInACall(t, "Asha: what is the status?")

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	if n := len(side.requests()); n != 0 {
		t.Errorf("asked for %d side answer(s) after the run gave its %d", n, asidesPerRun)
	}
}
