package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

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
	readErr   error
	countErr  error
	held      string // what of the person's holds the work up
	heldErr   error
}

func (r *asideRows) WhatHoldsUp(_ context.Context, root uuid.UUID) (string, error) {
	if r.heldErr != nil || root == uuid.Nil {
		return "", r.heldErr
	}
	if r.held == "" {
		return "", pgx.ErrNoRows
	}
	return r.held, nil
}

func (r *asideRows) CountRunAsides(context.Context, uuid.UUID) (int64, error) { return r.given, nil }

func (s *asideRows) UnreadSteers(_ context.Context, arg db.UnreadSteersParams) ([]db.UnreadSteersRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.afters = append(s.afters, arg.After)
	if s.readErr != nil {
		return nil, s.readErr
	}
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
	return s.said, s.countErr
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

// asideTestMaxTokens is the fixture agent's max_tokens, and asideBigMaxTokens
// a bigger agent's.
const (
	asideTestMaxTokens = 4096
	asideBigMaxTokens  = 32000
)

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
	f.here[run.ID] = f.calls
	f.rows.steers[0].Owner = run.ID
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
		store: f.rows, client: model, model: agent.ModelRef{Name: "test/model", MaxTokens: asideTestMaxTokens}, run: run,
		saying: saying, lines: newSoftLines(maxTokens, 0, 0),
		busyOf: func(id uuid.UUID) (*busyCalls, bool) { c, ok := f.here[id]; return c, ok },
		spend:  func(_ context.Context, u agent.UsageEvent) error { f.spent = append(f.spent, u); return nil },
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)), now: func() time.Time { return f.now },
		busyFor: asideAfter, modelWaitFor: asideModelWaitAfter,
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
	keepsToWhatItKnows(t, req, "Do not say that you have or lack a tool or access unless that record shows it",
		"if it does not, say you cannot tell yet")
	if strings.Contains(req.System[0].Text, "cannot stop") {
		t.Errorf("the model may tell a person who wrote \"stop\" that it cannot:\n%s", req.System[0].Text)
	}
	if len(req.Tools) != 0 || req.Model.MaxTokens != asideTestMaxTokens || !strings.Contains(req.System[0].Text, "You are hub") {
		t.Errorf("request = %+v, want one with no tools as the run's agent, at its own max tokens", req)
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

// A person who asks how it goes, while it waits for them on their computer, is told that and not that it goes
// on. Where nobody can tell whether it does, they are answered a moment later.
func TestASideAnswerKnowsThatItWaitsForThem(t *testing.T) {
	t.Parallel()
	const waits, held = "Right now it stands still and waits for the person", `they use the mouse: it goes on once they are in "Paint"`
	for name, c := range map[string]struct {
		held string
		err  error
		want bool
	}{"it waits": {held: held, want: true}, "it goes on": {}, "nobody can tell": {err: errors.New("gone")}} {
		f := newAside(t, newScripted(answer(sideAnswer, 40, 9)))
		f.rows.held, f.rows.heldErr = c.held, c.err
		if err := f.a.tick(t.Context()); !errors.Is(err, c.err) {
			t.Errorf("%s: %v", name, err)
		}
		reqs := f.model.requests()
		if len(reqs) != 1 && c.err == nil || len(reqs) != 0 && c.err != nil {
			t.Fatalf("%s: %d requests", name, len(reqs))
		}
		if c.err != nil {
			continue
		}
		if asked := lastUser(reqs[0].Messages); strings.Contains(asked, waits) != c.want || strings.Contains(asked, strconv.Quote(held)) != c.want {
			t.Errorf("%s: the request reads %q", name, asked)
		}
	}
}

// Several messages are answered in one request, five at most, each read
// clipped; the rest wait for the next tick.
func TestSeveralMessagesAreAnsweredTogether(t *testing.T) {
	t.Parallel()
	f := newAside(t, newScripted(answer("first five.", 1, 1), answer("the sixth.", 1, 1)))
	f.rows.steers = nil
	for id := int64(1); id <= asideSteers+1; id++ {
		f.rows.steers = append(f.rows.steers, db.UnreadSteersRow{ID: id, Text: strings.Repeat("ab", asideSteerMax), Owner: f.a.run.ID})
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
		"no budget for one": func(f *asideFixture) { f.a.lines.left.Store(f.a.cost() - 1) },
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
	f.a.lines.left.Store(f.a.cost())
	if err := f.a.tick(t.Context()); err != nil || len(f.said) != 1 {
		t.Errorf("at the line: said %v, %v; want it answered", f.said, err)
	}
}

// Each message is answered beside only when the run that reads it, the one
// it was left for or handed up to, has been in one call long enough: the
// root long in its call to a delegate in quick steps still has its own
// message answered; a delegate between steps, or not long in a call, reads
// its own soon; a run not executing here has no loop to wait on.
func TestTheRunThatReadsAMessageDecidesWhetherToAnswerBeside(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		set    func(f *asideFixture, child uuid.UUID, calls *busyCalls)
		answer bool
	}{
		"left for the root, its delegate in quick steps": {func(f *asideFixture, _ uuid.UUID, calls *busyCalls) {
			calls.track(agent.ToolResultEvent{ID: "x1"})
		}, true},
		"left for a delegate between steps": {func(f *asideFixture, child uuid.UUID, calls *busyCalls) {
			f.rows.steers[0].Owner = child
			calls.track(agent.ToolResultEvent{ID: "x1"})
		}, false},
		"left for a delegate not long in its call, its root long in one": {func(f *asideFixture, child uuid.UUID, calls *busyCalls) {
			f.rows.steers[0].Owner = child
			calls.track(agent.ToolResultEvent{ID: "x1"})
			f.callBegan(calls, "x2", asideAfter-time.Nanosecond)
		}, false},
		"left for a delegate long in a call, its root's call young": {func(f *asideFixture, child uuid.UUID, _ *busyCalls) {
			f.rows.steers[0].Owner = child
			f.calls.track(agent.ToolResultEvent{ID: "c1"})
			f.calls.track(agent.ToolCallEvent{ID: "c2", Name: DelegateToolName})
		}, true},
		"left for a run not executing here": {func(f *asideFixture, child uuid.UUID, _ *busyCalls) {
			f.rows.steers[0].Owner = child
			delete(f.here, child)
		}, false},
		"the root in no call": {func(f *asideFixture, child uuid.UUID, _ *busyCalls) {
			f.rows.steers[0].Owner = child
			f.calls.track(agent.ToolResultEvent{ID: "c1"})
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newAside(t, newScripted(answer(sideAnswer, 1, 1)))
			child, calls := f.delegateInACall()
			c.set(f, child, calls)

			if err := f.a.tick(t.Context()); err != nil {
				t.Fatal(err)
			}
			if answered := len(f.said) == 1; answered != c.answer {
				t.Errorf("said %+v; want answered %v", f.said, c.answer)
			}
			if _, marked := f.rows.annotated[7]; marked != c.answer {
				t.Errorf("the steer marked %v; want %v", marked, c.answer)
			}
		})
	}
}

// delegateInACall is a delegate of the fixture's root, executing here, in a
// call that began with the root's, asideAfter ago.
func (f *asideFixture) delegateInACall() (uuid.UUID, *busyCalls) {
	child := uuid.New()
	calls := newBusyCalls(func() time.Time { return f.now })
	f.callBegan(calls, "x1", asideAfter)
	f.here[child] = calls
	return child, calls
}

// callBegan opens call id in calls as begun ago, by the fixture's clock.
func (f *asideFixture) callBegan(calls *busyCalls, id string, ago time.Duration) {
	now := f.now
	f.now = now.Add(-ago)
	calls.track(agent.ToolCallEvent{ID: id, Name: "stripe__refund"})
	f.now = now
}

// A message whose run reads it soon holds up none behind it: a later one
// for a run long busy is answered, and the first is answered once its run
// is long busy too, never the second again.
func TestAMessageForARunThatReadsSoonHoldsUpNone(t *testing.T) {
	t.Parallel()
	f := newAside(t, newScripted(answer("the root's.", 1, 1), answer("billing's.", 1, 1)))
	child, calls := f.delegateInACall()
	calls.track(agent.ToolResultEvent{ID: "x1"})
	f.rows.steers = []db.UnreadSteersRow{
		{ID: 7, Text: "Asha: billing, which charge?", Owner: child},
		{ID: 8, Text: "Asha: what is the status?", Owner: f.a.run.ID},
	}

	if err := f.a.tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(f.said) != 1 || f.said[0].ToolCallID != "aside:8" {
		t.Fatalf("said %+v, want only the root's message answered", f.said)
	}

	calls.track(agent.ToolCallEvent{ID: "x2", Name: "stripe__refund"})
	f.now = f.now.Add(asideAfter)
	for range 2 {
		if err := f.a.tick(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.said) != 2 || f.said[1].ToolCallID != "aside:7" || len(f.model.requests()) != 2 {
		t.Fatalf("said %+v in %d requests, want billing's answered next, and nothing again", f.said, len(f.model.requests()))
	}
	if got := lastUser(f.model.requests()[1].Messages); strings.Contains(got, "what is the status?") {
		t.Errorf("the second request reads the answered message again:\n%s", got)
	}
	if f.a.after != 8 || len(f.a.handled) != 0 {
		t.Errorf("after %d, handled %v; want past both", f.a.after, f.a.handled)
	}
}

// A message a side answer marked before a resume is not answered again by
// the side answers after it, which never saw it: the mark says so.
func TestAMessageAnsweredBeforeAResumeIsNotAnsweredAgain(t *testing.T) {
	t.Parallel()
	f := newAside(t, newScripted(answer(sideAnswer, 1, 1)))
	f.rows.steers[0].Text += fmt.Sprintf(asideAnswered, "billing is on it.")
	f.rows.steers = append(f.rows.steers, db.UnreadSteersRow{ID: 8, Text: "Asha: and the refund?", Owner: f.a.run.ID})

	for range 2 {
		if err := f.a.tick(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.said) != 1 || f.said[0].ToolCallID != "aside:8" || len(f.model.requests()) != 1 {
		t.Fatalf("said %+v in %d requests, want only the new message answered", f.said, len(f.model.requests()))
	}
	if asked := lastUser(f.model.requests()[0].Messages); strings.Contains(asked, "what is the status?") {
		t.Errorf("the request reads the message answered before:\n%s", asked)
	}
	if f.a.after != 8 || len(f.a.handled) != 0 {
		t.Errorf("after %d, handled %v; want past both", f.a.after, f.a.handled)
	}
}

// The handled ids past after are kept only while they are still read: one
// its loop took is forgotten, and after moves past the rest once each is.
func TestHandledIdsAreForgottenOnceTakenOrPassed(t *testing.T) {
	t.Parallel()
	rows := func(ids ...int64) []db.UnreadSteersRow {
		out := make([]db.UnreadSteersRow, len(ids))
		for i, id := range ids {
			out[i] = db.UnreadSteersRow{ID: id}
		}
		return out
	}
	a := &aside{}
	a.handle(rows(7, 8, 9), []int64{9})
	if a.after != 0 || !maps.Equal(a.handled, map[int64]bool{9: true}) {
		t.Fatalf("after %d, handled %v; want 9 kept, after not moved", a.after, a.handled)
	}
	// The loop took 9.
	a.handle(rows(7, 8), nil)
	if len(a.handled) != 0 {
		t.Errorf("handled %v; want 9 forgotten once taken", a.handled)
	}
	a.handle(rows(7, 8), []int64{7, 8})
	if a.after != 8 || len(a.handled) != 0 {
		t.Errorf("after %d, handled %v; want past both", a.after, a.handled)
	}

	// 7 and 9 wait with 9 handled, and the loop takes 8 between them: 9 is
	// kept while 7 waits, and after passes both once 7 is handled.
	b := &aside{}
	b.handle(rows(7, 8, 9), []int64{9})
	b.handle(rows(7, 9), nil)
	if b.after != 0 || !maps.Equal(b.handled, map[int64]bool{9: true}) {
		t.Fatalf("after %d, handled %v; want 9 kept while 7 waits", b.after, b.handled)
	}
	b.handle(rows(7, 9), []int64{7})
	if b.after != 9 || len(b.handled) != 0 {
		t.Errorf("after %d, handled %v; want past both", b.after, b.handled)
	}
}

// Only a message ending in a side answer's mark is taken as answered: one
// quoting the marker mid-text, or a mark cut off, is not.
func TestOnlyTheMarkAtTheEndSaysAMessageWasAnswered(t *testing.T) {
	t.Parallel()
	marked := "Asha: status?" + fmt.Sprintf(asideAnswered, `billing is "on it".`)
	for text, want := range map[string]bool{
		marked:                                    true,
		marked + " and the refund?":               false,
		"Asha: status?" + asideMark + "x":         false,
		"Asha: what does " + asideMark + " mean?": false,
		"Asha: status?":                           false,
		"Asha: status?" + fmt.Sprintf(asideAnswered, "a\nb ü ] \"q\" \x00"): true,
		"Asha: status?" + asideMark + "'x']":                                false,
		"Asha: status?" + asideMark + `"a\q"]`:                              false,
		"Asha: status?" + asideMark + "`x`]":                                false,
	} {
		if got := markedAnswered(text); got != want {
			t.Errorf("markedAnswered(%q) = %v, want %v", text, got, want)
		}
	}
}

// A tick that cannot read the messages says so, and answers nothing.
func TestASideAnswerThatCannotReadTheMessagesAnswersNothing(t *testing.T) {
	t.Parallel()
	f := newAside(t, newScripted(answer(sideAnswer, 1, 1)))
	f.rows.readErr = errors.New("connection reset")
	if err := f.a.tick(t.Context()); err == nil || !strings.Contains(err.Error(), "connection reset") {
		t.Errorf("tick = %v, want the read's error", err)
	}
	if len(f.model.requests()) != 0 || len(f.said) != 0 || len(f.rows.annotated) != 0 {
		t.Errorf("asked %d, said %v, marked %v; want nothing", len(f.model.requests()), f.said, f.rows.annotated)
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
	f.rows.steers = append(f.rows.steers, db.UnreadSteersRow{ID: 8, Text: "Asha: and the refund?", Owner: f.a.run.ID})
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
			e.startAside(t.Context(), c.run, Built{saying: c.saying}, newSoftLines(1, 0, 0)).end()
			if asked != c.want {
				t.Errorf("watched = %v, want %v", asked, c.want)
			}
		})
	}
}

// heldTool gives the fixture's agents an MCP tool named name whose calls
// answer only once release is called, or the test ends.
func (f *execFixture) heldTool(t *testing.T, name string) (release func()) {
	t.Helper()
	server := serve(t, name)
	held := make(chan struct{})
	server.held.Store(&held)
	release = sync.OnceFunc(func() { close(held) })
	t.Cleanup(release)
	var id uuid.UUID
	f.mustScan(t, `INSERT INTO mcp_servers (team_id, name, url, bare) VALUES ($1, 'ledger', $2, true) RETURNING id`,
		[]any{f.team, server.url}, &id)
	f.mustExec(t, `INSERT INTO mcp_tools (mcp_server_id, team_id, name) VALUES ($1, $2, $3)`, id, f.team, name)
	f.mustExec(t, `INSERT INTO agent_mcp_servers (agent_id, mcp_server_id, team_id)
		SELECT a.id, $1, $2 FROM agents a WHERE a.team_id = $2`, id, f.team)
	return release
}

// releaseOnceSaid calls release once the root has said something under a
// call starting with prefix (asideCall's, or openCall), or
// after ten seconds, when the test then fails on what it finds. It ends
// with the test.
func (f *execFixture) releaseOnceSaid(t *testing.T, prefix string, release func()) {
	t.Helper()
	done := make(chan struct{})
	t.Cleanup(func() { <-done })
	go func() {
		defer close(done)
		defer release()
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for range 1000 {
			var n int
			if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM run_events WHERE run_id = $1 AND kind = 'said'
				AND starts_with(payload->>'tool_call_id', $2)`, f.run, prefix).Scan(&n); err == nil && n > 0 {
				return
			}
			select {
			case <-t.Context().Done():
				return
			case <-tick.C:
			}
		}
	}()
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
// The returned channel is closed once it is written, or given up: it fails
// the test, or the test ended first. It ends with the test.
func (f *execFixture) writesInACall(t *testing.T, text string) <-chan struct{} {
	t.Helper()
	written, done := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { <-done })
	go func() {
		defer close(done)
		defer close(written)
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for range 400 {
			var n int
			_ = f.pool.QueryRow(t.Context(), `SELECT count(*) FROM run_events e JOIN runs r ON r.id = e.run_id
				WHERE r.parent_run_id = $1 AND e.kind = 'tool_call'`, f.run).Scan(&n)
			if n > 0 {
				if _, err := f.store.SteerTree(t.Context(), db.SteerTreeParams{RootID: f.run, Text: text}); err != nil && t.Context().Err() == nil {
					t.Errorf("SteerTree: %v", err)
				}
				return
			}
			select {
			case <-t.Context().Done():
				return
			case <-tick.C:
			}
		}
	}()
	return written
}

// sideAnswered is the root's one side answer, besides its opening.
func (f *execFixture) sideAnswered(t *testing.T, want string) {
	t.Helper()
	var payload []byte
	f.mustScan(t, `SELECT payload FROM run_events WHERE run_id = $1 AND kind = 'said'
		AND payload->>'tool_call_id' <> $2`, []any{f.run, openCall}, &payload)
	var said stream.Said
	if err := json.Unmarshal(payload, &said); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(said.ToolCallID, "aside:") || said.Text != want {
		t.Errorf("said %+v, want the side answer", said)
	}
	var posted string
	f.mustScan(t, `SELECT text FROM replies WHERE run_id = $1 AND kind = 'event' AND text <> $2`, []any{f.run, openingText}, &posted)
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
	f.releaseOnceSaid(t, asidePrefix, f.heldTool(t, "ledger_lookup"))
	f.model = newScripted(callTool("c1", DelegateToolName, delegateArgs), callTool("x1", "ledger_lookup", "{}"),
		answer("re_118", 1, 1), answer("Refunded: re_118.", 10, 5))
	// The opening first, as the hub starts; then the side answer.
	side := newScripted(answer(openingText, 30, 8), answer("billing is refunding the charge now.", 30, 8))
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
	if input != 10+10+30+30 {
		t.Errorf("the hub's input tokens = %d, want its two requests, its opening and the side answer", input)
	}
}

// A message written while a resume's catch-up carries a delegate on is
// answered beside it: side answers start before the catch-up, which counts
// as the root's call, and the delegate busy in its call decides.
func TestAMessageDuringAResumesCatchUpIsAnsweredBesideIt(t *testing.T) {
	f := newExecFixture(t, nil)
	billing := f.teamLead(t)
	f.releaseOnceSaid(t, asidePrefix, f.heldTool(t, "ledger_lookup"))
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
	// One writer through the catch-up: the root's events are numbered
	// without a gap or a clash, the side answer's among them, said once.
	var said, events, last int
	f.mustScan(t, `SELECT count(*) FILTER (WHERE kind = 'said'), count(*), max(seq) FROM run_events WHERE run_id = $1`,
		[]any{f.run}, &said, &events, &last)
	if said != 1 || events != last {
		t.Errorf("the root said %d time(s), and has %d events numbered to %d; want once, numbered 1 to %d", said, events, last, events)
	}
}

// A catch-up shorter than asideAfter is no long call: a message written
// during it is read by the delegate itself, unmarked, and nothing is
// answered beside it.
func TestAShortCatchUpAnswersNothingBeside(t *testing.T) {
	f := newExecFixture(t, nil)
	billing := f.teamLead(t)
	release := f.heldTool(t, "ledger_lookup")
	f.model = newScripted(callTool("x1", "ledger_lookup", "{}"), answer("re_118", 1, 1), answer("Refunded: re_118.", 10, 5))
	side := newScripted(answer("billing is refunding the charge now.", 30, 8))
	f.onAChannel(t, side)
	f.exec.asideAfter = time.Hour
	f.resumes(t, []agent.Message{userSaid(runInput), delegated("c1")})
	f.orphan(t, f.run, billing, "c1", 120, userSaid("Refund the duplicate charge on order 4411."))
	written := f.writesInACall(t, "Asha: what is the status?")
	// Held for several of the side answers' ticks, far under asideAfter.
	hold, held := 6*f.exec.asideEvery, make(chan struct{})
	t.Cleanup(func() { <-held })
	go func() {
		defer close(held)
		defer release()
		select {
		case <-written:
			select {
			case <-time.After(hold):
			case <-t.Context().Done():
			}
		case <-time.After(10 * time.Second):
		case <-t.Context().Done():
		}
	}()

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	if n := len(side.requests()); n != 0 {
		t.Errorf("asked for %d side answer(s) during a short catch-up", n)
	}
	var said int
	f.mustScan(t, `SELECT count(*) FROM run_events WHERE run_id = $1 AND kind = 'said'`, []any{f.run}, &said)
	reqs := f.model.requests()
	if len(reqs) != 3 {
		t.Fatalf("%d model requests, said %d; want 3 and nothing said", len(reqs), said)
	}
	if got := textOf(reqs[1].Messages); said != 0 || !strings.Contains(got, "Asha: what is the status?") ||
		strings.Contains(got, asideMark) {
		t.Errorf("said %d; billing's request after its call reads %q; want the message, unmarked, and nothing said", said, got)
	}
}

// A resumed run keeps the side answers it gave: one that gave them all
// answers no more, as a resume is no fresh allowance.
func TestAResumedRunThatGaveItsSideAnswersGivesNoMore(t *testing.T) {
	f := newExecFixture(t, nil)
	f.teamLead(t)
	// Long enough for a side answer it might give: it must give none.
	time.AfterFunc(time.Second, f.heldTool(t, "ledger_lookup"))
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

// putWaitingOnModel has calls waiting on their model since ago, by the
// fixture's clock, and in no call.
func (f *asideFixture) putWaitingOnModel(calls *busyCalls, ago time.Duration) {
	for _, id := range calls.openIDs() {
		calls.track(agent.ToolResultEvent{ID: id})
	}
	now := f.now
	f.now = now.Add(-ago)
	calls.track(agent.StepEvent{Step: 1})
	f.now = now
}

// openIDs is the ids of the calls still open.
func (o *busyCalls) openIDs() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	ids := make([]string, 0, len(o.began))
	for id := range o.began {
		ids = append(ids, id)
	}
	return ids
}

// A run waits on its model from its step's start until its response's
// calls are held, and again from its last call's result: each usage starts
// the wait again, as a request may follow in the same step (a cut-off
// answer carried on, or the step's own request after a compaction's
// summary). A script's inner calls, a result for no open call, and one
// given twice change nothing.
func TestARunWaitsOnItsModelOutsideItsCalls(t *testing.T) {
	t.Parallel()
	clock := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	calls := newBusyCalls(func() time.Time { return clock })
	if _, waiting := calls.waitingOnModel(); waiting {
		t.Fatal("waiting before any step")
	}
	const (
		fromNow    = "since now"
		asBefore   = "since as before"
		notWaiting = "not waiting"
	)
	inner := func(id string) agent.ToolCallEvent {
		return agent.ToolCallEvent{ID: id, Name: "Read", ParentID: "c1"}
	}
	for i, c := range []struct {
		e    agent.Event
		want string
	}{
		{agent.StepEvent{Step: 1}, fromNow},
		{inner("s0"), asBefore},
		{agent.ToolResultEvent{ID: "s0"}, asBefore},
		{agent.ToolResultEvent{ID: "nope"}, asBefore},
		{agent.UsageEvent{Model: "m", Summary: true}, fromNow},
		{agent.UsageEvent{Model: "m"}, fromNow},
		{agent.ToolCallEvent{ID: "c1", Name: "run_code"}, notWaiting},
		{inner("s1"), notWaiting},
		{agent.ToolResultEvent{ID: "s1"}, notWaiting},
		{agent.ToolCallEvent{ID: "c2", Name: "graph"}, notWaiting},
		{agent.ToolResultEvent{ID: "c1"}, notWaiting},
		{agent.ToolResultEvent{ID: "c1"}, notWaiting},
		{agent.ToolResultEvent{ID: "c2"}, fromNow},
		{agent.ToolResultEvent{ID: "c2"}, asBefore},
		{agent.UsageEvent{Model: "m"}, fromNow},
	} {
		before, _ := calls.waitingOnModel()
		clock = clock.Add(time.Minute)
		calls.track(c.e)
		at, waiting := calls.waitingOnModel()
		got := notWaiting
		switch {
		case waiting && at.Equal(clock):
			got = fromNow
		case waiting && at.Equal(before):
			got = asBefore
		case waiting:
			got = "since " + at.String()
		}
		if got != c.want {
			t.Errorf("event %d, %+v: %s, want %s", i, c.e, got, c.want)
		}
	}
	var no *busyCalls
	if _, waiting := no.waitingOnModel(); waiting {
		t.Error("no calls at all is waiting")
	}
	if _, inCall := no.oldest(); inCall {
		t.Error("no calls at all is in a call")
	}
	no.hold()()
}

// A message whose run has been waiting on its model for asideModelWaitAfter
// is answered beside it, as one long in a call is: the root's own, or a
// delegate's while its root waits on it. A shorter request, or a request
// whose usage has come back, reads the message itself soon.
func TestAMessageDuringALongRequestIsAnsweredBesideIt(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		set    func(f *asideFixture)
		answer bool
	}{
		"the root long waiting on its model": {
			func(f *asideFixture) { f.putWaitingOnModel(f.calls, asideModelWaitAfter) }, true,
		},
		"the root not long waiting": {func(f *asideFixture) {
			f.putWaitingOnModel(f.calls, asideModelWaitAfter-time.Nanosecond)
		}, false},
		"the root's request back, another just sent": {func(f *asideFixture) {
			f.putWaitingOnModel(f.calls, asideModelWaitAfter)
			f.calls.track(agent.UsageEvent{Model: "m"})
		}, false},
		"the root's response calling a tool": {func(f *asideFixture) {
			f.putWaitingOnModel(f.calls, asideModelWaitAfter)
			f.calls.track(agent.ToolCallEvent{ID: "c9", Name: "graph"})
		}, false},
		"a delegate long waiting on its model": {func(f *asideFixture) {
			child, calls := f.delegateInACall()
			f.rows.steers[0].Owner = child
			f.putWaitingOnModel(calls, asideModelWaitAfter)
		}, true},
		"a delegate waiting as long as a long call": {func(f *asideFixture) {
			child, calls := f.delegateInACall()
			f.rows.steers[0].Owner = child
			f.putWaitingOnModel(calls, asideAfter)
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newAside(t, newScripted(answer(sideAnswer, 40, 9)))
			c.set(f)
			if err := f.a.tick(t.Context()); err != nil {
				t.Fatal(err)
			}
			if answered := len(f.said) == 1; answered != c.answer {
				t.Errorf("said %+v, want answered %v", f.said, c.answer)
			}
		})
	}
}

// A root in a short request reads nothing meanwhile: not even the store is
// asked.
func TestARootInAShortRequestReadsNothing(t *testing.T) {
	t.Parallel()
	f := newAside(t, newScripted(answer(sideAnswer, 1, 1)))
	f.putWaitingOnModel(f.calls, time.Second)
	if err := f.a.tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(f.rows.afters) != 0 || len(f.model.requests()) != 0 {
		t.Errorf("read the steers %d times, asked %d; want neither", len(f.rows.afters), len(f.model.requests()))
	}
}

// End to end: the person writes while the root's model request is held
// long, and is answered beside it; the root's next request reads the
// message marked answered.
func TestAMessageDuringALongModelRequestIsAnsweredEndToEnd(t *testing.T) {
	f := newExecFixture(t, nil)
	held := make(chan struct{})
	f.releaseOnceSaid(t, asidePrefix, sync.OnceFunc(func() { close(held) }))
	first := callTool("g1", GraphToolName, `{"query":"refunds"}`)
	first.release = held
	f.model = newScripted(first, answer("Refunded: re_118.", 10, 5))
	// The opening first, as the run starts; then the side answer.
	side := newScripted(answer(openingText, 30, 8), answer("billing is refunding the charge now.", 30, 8))
	f.onAChannel(t, side)
	f.exec.asideModelWaitAfter = 300 * time.Millisecond
	f.writesWhileAsking(t, "Asha: what is the status?")

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	f.sideAnswered(t, "billing is refunding the charge now.")
	reqs := f.model.requests()
	if len(reqs) != 2 || !strings.Contains(textOf(reqs[1].Messages), asideMarked) {
		t.Errorf("the request after the held one reads %q, want the message marked answered",
			textOf(reqs[len(reqs)-1].Messages))
	}
}

// writesWhileAsking sends the person's message to the tree once the root's
// model is first called: its request is out. It ends with the test.
func (f *execFixture) writesWhileAsking(t *testing.T, text string) {
	t.Helper()
	done := make(chan struct{})
	t.Cleanup(func() { <-done })
	go func() {
		defer close(done)
		if !f.model.waitForACall(t.Context()) {
			if t.Context().Err() == nil {
				t.Error("the root never asked its model")
			}
			return
		}
		steer := db.SteerTreeParams{RootID: f.run, Text: text}
		if _, err := f.store.SteerTree(t.Context(), steer); err != nil && t.Context().Err() == nil {
			t.Errorf("SteerTree: %v", err)
		}
	}()
}

// A side request asks only with room for its agent's max_tokens: a bigger
// model needs more left before it answers beside, and is asked for that
// much.
func TestASideAnswerAsksOnlyWithRoomForItsAgentsMaxTokens(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		left int64
		want int
	}{
		{"one short", asideRead + asideBigMaxTokens - 1, 0},
		{"exactly enough", asideRead + asideBigMaxTokens, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newAside(t, newScripted(answer(sideAnswer, 1, 1)))
			f.a.model.MaxTokens = asideBigMaxTokens
			f.a.lines.left.Store(c.left)
			if err := f.a.tick(t.Context()); err != nil {
				t.Fatal(err)
			}
			reqs := f.model.requests()
			if len(reqs) != c.want {
				t.Fatalf("%d requests, want %d", len(reqs), c.want)
			}
			if c.want == 1 && reqs[0].Model.MaxTokens != asideBigMaxTokens {
				t.Errorf("asked for %d tokens, want the agent's %d", reqs[0].Model.MaxTokens, asideBigMaxTokens)
			}
		})
	}
}

// The gate holds back the run's own reserve too: a run whose budget, past
// that reserve, is one short of a side request's cost answers in its loop.
func TestASideAnswerLeavesTheRunsReserve(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		short int64
		want  int
	}{
		{"one short", 1, 0},
		{"exactly enough", 0, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newAside(t, newScripted(answer(sideAnswer, 1, 1)))
			f.a.model.MaxTokens = asideBigMaxTokens
			reserve := newSoftLines(0, 0, asideBigMaxTokens).reserve()
			if reserve == 0 {
				t.Fatal("the reserve is 0: the case tests nothing")
			}
			f.a.lines = newSoftLines(reserve+asideRead+asideBigMaxTokens-c.short, 0, asideBigMaxTokens)
			if err := f.a.tick(t.Context()); err != nil {
				t.Fatal(err)
			}
			if n := len(f.model.requests()); n != c.want {
				t.Fatalf("%d requests, want %d", n, c.want)
			}
		})
	}
}

// A side request that outlasts its timeout is given up, as one cut off is:
// asked once, the message handled, nothing said, marked or counted.
func TestASideAnswerThatTimesOutIsGivenUpNotRetried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newAside(t, newScripted(turn{block: true}))
		err := f.a.tick(t.Context())
		if err == nil || !strings.Contains(err.Error(), "timed out after 30s and was given up") {
			t.Fatalf("tick: %v, want an error that says it timed out and was given up", err)
		}
		for range asidesPerRun {
			if err := f.a.tick(t.Context()); err != nil {
				t.Fatalf("a later tick: %v", err)
			}
		}
		if n := len(f.model.requests()); n != 1 || f.a.after != 7 || len(f.said) != 0 || len(f.rows.annotated) != 0 || len(f.spent) != 0 {
			t.Errorf("%d requests, after %d, said %v, marked %v, spent %v; want one, given up, nothing else",
				n, f.a.after, f.said, f.rows.annotated, f.spent)
		}
	})
}

// A side request the run's own deadline cut short, before the request's
// timeout, is not given up either.
func TestASideAnswerPastItsRunsDeadlineIsNotGivenUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newAside(t, newScripted(turn{block: true}))
		ctx, cancel := context.WithTimeout(t.Context(), asideTimeout/3)
		defer cancel()
		err := f.a.tick(ctx)
		if err == nil || strings.Contains(err.Error(), "given up") {
			t.Fatalf("tick: %v, want an error that does not say it was given up", err)
		}
		if f.a.after != 0 || len(f.model.requests()) != 1 || len(f.spent) != 0 {
			t.Errorf("after %d, %d requests, spent %v; want the message left for the run after, one request, nothing counted",
				f.a.after, len(f.model.requests()), f.spent)
		}
	})
}

// A side request the run's own end cut short is not given up: the run
// after it answers the message.
func TestASideAnswerEndedByItsRunIsNotGivenUp(t *testing.T) {
	t.Parallel()
	f := newAside(t, newScripted(turn{block: true}))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- f.a.tick(ctx) }()
	select {
	case <-f.model.called:
	case <-time.After(callWait):
		t.Fatal("the side request was never made")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil || strings.Contains(err.Error(), "given up") {
			t.Fatalf("tick: %v, want an error that does not say it was given up", err)
		}
	case <-time.After(callWait):
		t.Fatal("the side request did not end with its run")
	}
	if f.a.after != 0 || len(f.model.requests()) != 1 || len(f.spent) != 0 {
		t.Errorf("after %d, %d requests, spent %v; want the message left for the run after, one request, nothing counted",
			f.a.after, len(f.model.requests()), f.spent)
	}
}
