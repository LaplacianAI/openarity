package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

const openingText = "I'll start by looking up order 4411's charges."

func notHeard() bool { return false }

// The opening is one short request with no tools, from the task and the
// conversation before it, said and posted as reply says it under its own
// call, counted as the run's spend, and noted to the loop as already sent.
func TestTheOpeningIsSaidPostedAndNotedToTheLoop(t *testing.T) {
	f := newAside(t, newScripted(answer(openingText, 40, 12)))
	run := &fakeRun{}
	f.a.lines.hold(run)
	history := []agent.Message{
		userSaid("Find the duplicate charges this week."),
		{Role: agent.RoleAssistant, Content: []agent.Content{{Type: agent.ContentText, Text: "Two: orders 4411 and 4420."}}},
		userSaid(f.a.run.Input),
	}

	if err := f.a.open(t.Context(), history, notHeard); err != nil {
		t.Fatal(err)
	}

	reqs := f.model.requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests, want 1", len(reqs))
	}
	req := reqs[0]
	if len(req.Tools) != 0 || req.Model.MaxTokens != openMaxTokens {
		t.Errorf("tools %d, max tokens %d; want none and %d", len(req.Tools), req.Model.MaxTokens, openMaxTokens)
	}
	prompt := textOf(req.Messages)
	for _, want := range []string{"They: Find the duplicate charges this week.", "You: Two: orders 4411 and 4420.", f.a.run.Input, "I'll start by"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt lacks %q:\n%s", want, prompt)
		}
	}
	if strings.Count(prompt, f.a.run.Input) != 1 {
		t.Errorf("the task is in the prompt %d times, want once", strings.Count(prompt, f.a.run.Input))
	}
	if len(f.said) != 1 || f.said[0].ToolCallID != openCall || f.said[0].Text != openingText {
		t.Errorf("said %+v, want the opening once", f.said)
	}
	if len(f.rows.posted) != 1 || f.rows.posted[0].Text != openingText {
		t.Errorf("posted %+v", f.rows.posted)
	}
	if len(f.spent) != 1 || f.spent[0].Usage.OutputTokens != 12 {
		t.Errorf("spent %+v", f.spent)
	}
	if want := fmt.Sprintf(openSent, openingText); len(run.noted) != 1 || run.noted[0] != want {
		t.Errorf("noted %q, want %q", run.noted, want)
	}
}

// What sends no opening: a person who has heard from the tree already, a
// run wrapping up, one without the budget for it, and a model that fails,
// is cut off or says nothing. None of them says, posts or notes anything.
func TestWhatSendsNoOpening(t *testing.T) {
	for _, tc := range []struct {
		name    string
		turn    turn
		setup   func(f *asideFixture)
		heard   func() bool
		asks    bool
		failing bool
	}{
		{name: "heard already", turn: answer(openingText, 1, 1), heard: func() bool { return true }},
		{name: "the tree has said something", turn: answer(openingText, 1, 1), setup: func(f *asideFixture) { f.rows.said = 1 }},
		{name: "wrapping up", turn: answer(openingText, 1, 1), setup: func(f *asideFixture) { f.a.lines.wrapped.Store(true) }},
		{name: "too little budget", turn: answer(openingText, 1, 1), setup: func(f *asideFixture) { f.a.lines = newSoftLines(openCost-1, 0, 0) }},
		{name: "the model fails", turn: turn{err: errors.New("model down")}, asks: true, failing: true},
		{name: "cut off", turn: turn{resp: agent.Response{
			Message: agent.Message{Role: agent.RoleAssistant, Content: []agent.Content{{Type: agent.ContentText, Text: "I'll start"}}},
			Finish:  agent.FinishLength,
		}}, asks: true, failing: true},
		{name: "says nothing", turn: answer("  ", 1, 1), asks: true, failing: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAside(t, newScripted(tc.turn))
			if tc.setup != nil {
				tc.setup(f)
			}
			run := &fakeRun{}
			f.a.lines.hold(run)
			heard := tc.heard
			if heard == nil {
				heard = notHeard
			}

			err := f.a.open(t.Context(), nil, heard)

			if (err != nil) != tc.failing {
				t.Errorf("err %v, want failing %v", err, tc.failing)
			}
			if asked := len(f.model.requests()) > 0; asked != tc.asks {
				t.Errorf("asked %v, want %v", asked, tc.asks)
			}
			if len(f.said) != 0 || len(f.rows.posted) != 0 || len(run.noted) != 0 {
				t.Errorf("said %+v, posted %+v, noted %q; want nothing", f.said, f.rows.posted, run.noted)
			}
		})
	}
}

// A person told something while the opening was asked for, by the model
// opening on its own, is not told the opening as well.
func TestAnOpeningOvertakenByAReplyIsDropped(t *testing.T) {
	f := newAside(t, newScripted(answer(openingText, 1, 1)))
	looks := 0
	heard := func() bool { looks++; return looks > 1 }

	if err := f.a.open(t.Context(), nil, heard); err != nil {
		t.Fatal(err)
	}
	if len(f.model.requests()) != 1 || len(f.said) != 0 || len(f.rows.posted) != 0 {
		t.Errorf("asked %d, said %+v, posted %+v; want asked once and nothing sent", len(f.model.requests()), f.said, f.rows.posted)
	}
}

// The opening tells the quiet book the person heard: the 3-minute nudge
// counts from it, and heard says so.
func TestTheOpeningStartsTheQuietStretch(t *testing.T) {
	n, c, _ := quietTree(t, 0)
	n.isRoot = true
	if n.heard() {
		t.Fatal("heard before anything was said")
	}
	c.pass(2 * time.Minute)
	n.book.markHeard(n.root) // as told does, once the opening is posted
	if !n.heard() {
		t.Error("not heard after the opening")
	}
	c.pass(2 * time.Minute)
	if isDue(t, n) {
		t.Error("nudged two minutes after the opening")
	}
	c.pass(time.Minute + time.Second)
	if !isDue(t, n) {
		t.Error("not nudged three minutes after the opening")
	}
}

// The prompt keeps the conversation's last messages, oldest first, each
// clipped, and the task once.
func TestTheOpeningsPromptKeepsTheLastMessages(t *testing.T) {
	var history []agent.Message
	for i := range openHistory + 3 {
		history = append(history, userSaid(fmt.Sprintf("message %d %s", i, strings.Repeat("x", openHistoryMax))))
	}
	got := openPrompt("carry on", history)
	if strings.Contains(got, "message 2 ") || !strings.Contains(got, "message 3 ") || !strings.Contains(got, fmt.Sprintf("message %d ", openHistory+2)) {
		t.Errorf("want the last %d messages:\n%s", openHistory, got)
	}
	if strings.Index(got, "message 3 ") > strings.Index(got, "message 8 ") {
		t.Error("not oldest first")
	}
	if strings.Contains(got, strings.Repeat("x", openHistoryMax)) {
		t.Error("a message was not clipped")
	}
	if !strings.HasSuffix(got, "They ask you now:\ncarry on\n\n"+openAsk) {
		t.Errorf("the task does not end it:\n%s", got)
	}
	if got := openPrompt("hi", nil); strings.Contains(got, "Earlier") {
		t.Errorf("no history, yet %q", got)
	}
}

// openingTree is quietTree for a root that opens.
func openingTree(t *testing.T) *nudging {
	t.Helper()
	n, _, _ := quietTree(t, 0)
	n.isRoot = true
	return n
}

// The opening line goes to the root that opens and to no other run, as a
// block of its own after the cached ones, without writing to the System it
// was given.
func TestWithOpeningLine(t *testing.T) {
	n := openingTree(t)
	delegate := *n
	delegate.isRoot = false
	for _, tc := range []struct {
		name string
		n    *nudging
		want bool
	}{{"no nudge", nil, false}, {"a delegate", &delegate, false}, {"the root", n, true}} {
		t.Run(tc.name, func(t *testing.T) {
			sys := make([]agent.Content, 1, 4)
			sys[0] = agent.Content{Type: agent.ContentText, Text: "instructions", Cacheable: true}
			got := withOpeningLine(agent.Spec{System: sys}, tc.n)
			lines := 0
			for _, c := range got.System {
				if c.Text == openingLine {
					lines++
					if c.Cacheable {
						t.Error("the opening line is a cache breakpoint of its own")
					}
				}
			}
			if (lines == 1) != tc.want || lines > 1 {
				t.Errorf("the opening line is in it %d times, want it %v", lines, tc.want)
			}
			if spare := sys[:2]; spare[1].Text != "" {
				t.Errorf("the given System's array was written: %q", spare[1].Text)
			}
		})
	}
}

// End to end: a channel run a message started says its opening while its
// first step's tool is still running, and the loop's next request carries
// it as sent. A side request that fails sends nothing, and the run goes
// on. A run resumed from its transcript has been heard from, and a channel
// that shows its person every step is neither told to open nor opened for.
func TestAChannelRunOpensUnlessItWasResumedOrShowsEachStep(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mode     string
		resumed  bool
		side     turn
		wantLine bool
		opens    bool
	}{
		{"started by a message", "final", false, answer(openingText, 30, 8), true, true},
		{"its side request fails", "final", false, turn{err: errors.New("model down")}, true, false},
		{"resumed", "final", true, answer(openingText, 30, 8), true, false},
		{"showing each step", "events", false, answer(openingText, 30, 8), false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newExecFixture(t, nil)
			if tc.resumed {
				f.resumes(t, []agent.Message{userSaid(runInput)})
			}
			release := f.heldTool(t, "ledger_lookup")
			if tc.opens {
				f.releaseOnceSaid(t, openCall, release)
			} else {
				time.AfterFunc(500*time.Millisecond, release)
			}
			f.model = newScripted(callTool("x1", "ledger_lookup", "{}"), answer("Done.", 1, 1))
			side := newScripted(tc.side)
			f.onAChannel(t, side)
			f.mustExec(t, `UPDATE channels SET reply_mode = $1 WHERE team_id = $2`, tc.mode, f.team)

			f.mustExecute(t)

			wantStatus(t, f.row(t), "succeeded", "")
			reqs := f.model.requests()
			if len(reqs) != 2 {
				t.Fatalf("%d requests, want 2", len(reqs))
			}
			lines := strings.Count(fmt.Sprint(reqs[0].System), openingLine)
			if got := lines == 1; got != tc.wantLine {
				t.Errorf("the system prompt holds the opening line %d times, want it %v", lines, tc.wantLine)
			}
			sent := fmt.Sprintf(openSent, openingText)
			if got := strings.Count(textOf(reqs[1].Messages), sent); (got == 1) != tc.opens || got > 1 {
				t.Errorf("the request after the tool holds the opening %d times, want it %v", got, tc.opens)
			}
			if strings.Contains(textOf(reqs[1].Messages), "The user sent this while you were working:\n"+sent) {
				t.Error("the opening reached the model as the person's words")
			}
			if !tc.opens {
				var said int
				f.mustScan(t, `SELECT count(*) FROM run_events WHERE run_id = $1 AND kind = 'said'`, []any{f.run}, &said)
				if said != 0 {
					t.Errorf("said %d, want nothing", said)
				}
				return
			}
			// Said before the first step's tool came back, and posted.
			var payload []byte
			var saidAt, resultAt int32
			f.mustScan(t, `SELECT payload, seq FROM run_events WHERE run_id = $1 AND kind = 'said'`, []any{f.run}, &payload, &saidAt)
			f.mustScan(t, `SELECT seq FROM run_events WHERE run_id = $1 AND kind = 'tool_result'`, []any{f.run}, &resultAt)
			var said stream.Said
			if err := json.Unmarshal(payload, &said); err != nil {
				t.Fatal(err)
			}
			if said.ToolCallID != openCall || said.Text != openingText || saidAt > resultAt {
				t.Errorf("said %+v at %d, the tool's result at %d; want the opening before it", said, saidAt, resultAt)
			}
			var posted string
			f.mustScan(t, `SELECT text FROM replies WHERE run_id = $1 AND kind = 'event'`, []any{f.run}, &posted)
			if posted != openingText {
				t.Errorf("posted %q", posted)
			}
		})
	}
}
