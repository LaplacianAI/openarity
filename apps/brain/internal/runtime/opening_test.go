package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

const openingText = "I'll start by looking up order 4411's charges."

func notHeard() bool { return false }

// noTools is a prompt telling its model that it has no tools, in the usual words.
var noTools = regexp.MustCompile(`(?i)(no|without|not have|lack any) (any )?tools`)

// keepsToWhatItKnows fails when a request beside the loop tells its model it
// has no tools, or lacks one of rules or besidePlain: the person reads the
// answer as the run's, which has tools this request cannot see.
func keepsToWhatItKnows(t *testing.T, req agent.Request, rules ...string) {
	t.Helper()
	system := req.System[0].Text
	if said := noTools.FindString(system); said != "" {
		t.Errorf("the model is told %q:\n%s", said, system)
	}
	for _, rule := range append(rules, besidePlain) {
		if !strings.Contains(system, rule) {
			t.Errorf("the model is not told %q:\n%s", rule, system)
		}
	}
}

// What the budget counts for a side request's system and framing covers them.
func TestRequestTokensCoverThePromptsBesideTheLoop(t *testing.T) {
	t.Parallel()

	for name, framing := range map[string]string{
		"opening":     openSystem + openPrompt("", nil),
		"side answer": asideSystem + asidePrompt("", nil, "x", nil),
	} {
		if got := len(framing) / bytesPerToken; got > requestTokens {
			t.Errorf("the %s's system and framing are %d tokens, over the %d counted", name, got, requestTokens)
		}
	}
}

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
	}

	if err := f.a.open(t.Context(), openPrompt(f.a.run.Input, history), notHeard); err != nil {
		t.Fatal(err)
	}

	reqs := f.model.requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests, want 1", len(reqs))
	}
	req := reqs[0]
	if len(req.Tools) != 0 || req.Model.MaxTokens != f.a.model.MaxTokens {
		t.Errorf("tools %d, max tokens %d; want none and %d", len(req.Tools), req.Model.MaxTokens, f.a.model.MaxTokens)
	}
	keepsToWhatItKnows(t, req, "Say nothing about which tools or access you have or lack",
		"name no action you cannot be sure you can take")
	prompt := textOf(req.Messages)
	for _, want := range []string{"They: Find the duplicate charges this week.", "You: Two: orders 4411 and 4420.", f.a.run.Input, "I'll start by"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt lacks %q:\n%s", want, prompt)
		}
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

// An opening that outlasts openTimeout is given up: nothing said, posted
// or counted, and the error says so for the warning it is logged as.
func TestAnOpeningThatTimesOutIsGivenUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newAside(t, newScripted(turn{block: true}))
		err := f.a.open(t.Context(), openPrompt(f.a.run.Input, nil), notHeard)
		if err == nil || !strings.Contains(err.Error(), "opening timed out after 15s and was given up") {
			t.Fatalf("open: %v, want an error that says it timed out and was given up", err)
		}
		if len(f.model.requests()) != 1 || len(f.said) != 0 || len(f.rows.posted) != 0 || len(f.spent) != 0 {
			t.Errorf("%d requests, said %v, posted %v, spent %v; want one request and nothing else",
				len(f.model.requests()), f.said, f.rows.posted, f.spent)
		}
	})
}

// A line the model writes long, or over several lines, is sent as one line
// of openLineMax at most, with no joiner left dangling at the cut.
func TestTheOpeningIsOneLine(t *testing.T) {
	long := "I'll start by\nreading " + strings.Repeat("the ledger ", 40) + "now."
	f := newAside(t, newScripted(answer(long, 1, 1)))
	if err := f.a.open(t.Context(), "task", notHeard); err != nil {
		t.Fatal(err)
	}
	if len(f.said) != 1 {
		t.Fatalf("said %+v", f.said)
	}
	got := f.said[0].Text
	if strings.Contains(got, "\n") || len(got) > openLineMax || !strings.HasPrefix(got, "I'll start by reading the ledger") {
		t.Errorf("said %q (%d bytes), want one line of at most %d", got, len(got), openLineMax)
	}
	if got := strings.TrimRightFunc(clipTo("ok "+strings.Repeat("a", openLineMax-5)+"\u2764\ufe0f", openLineMax), isJoiner); strings.HasSuffix(got, "\ufe0f") {
		t.Errorf("a variation selector was left at the cut: %q", got)
	}
}

// What sends no opening: a person who has heard from the tree already, a
// tree with something said in the store, a run wrapping up, one without the
// budget for it, and a model that fails, is cut off or says nothing. None
// of them says, posts or notes anything, or leaves a reply to bounce.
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
		{name: "too little budget", turn: answer(openingText, 1, 1), setup: func(f *asideFixture) { f.a.lines = newSoftLines(f.a.openCost()-1, 0, 0) }},
		{name: "the model fails", turn: turn{err: errors.New("model down")}, asks: true, failing: true},
		{name: "cut off", turn: turn{resp: agent.Response{
			Message: agent.Message{Role: agent.RoleAssistant, Content: []agent.Content{{Type: agent.ContentText, Text: "I'll start"}}},
			Finish:  agent.FinishLength,
		}}, asks: true, failing: true},
		{name: "says nothing", turn: answer("  ", 1, 1), asks: true, failing: true},
		{name: "its tokens cannot be counted", turn: answer(openingText, 1, 1), asks: true, failing: true, setup: func(f *asideFixture) {
			f.a.spend = func(context.Context, agent.UsageEvent) error { return errors.New("store down") }
		}},
		{name: "what the tree said cannot be read", turn: answer(openingText, 1, 1), failing: true, setup: func(f *asideFixture) {
			f.rows.countErr = errors.New("store down")
		}},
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

			err := f.a.open(t.Context(), "task", heard)

			if (err != nil) != tc.failing {
				t.Errorf("err %v, want failing %v", err, tc.failing)
			}
			if asked := len(f.model.requests()) > 0; asked != tc.asks {
				t.Errorf("asked %v, want %v", asked, tc.asks)
			}
			if len(f.said) != 0 || len(f.rows.posted) != 0 || len(run.noted) != 0 || f.a.saying.opened.Load() != nil {
				t.Errorf("said %+v, posted %+v, noted %q; want nothing", f.said, f.rows.posted, run.noted)
			}
		})
	}
}

// Exactly openCost left is enough to open.
func TestAnOpeningNeedsOpenCostLeft(t *testing.T) {
	f := newAside(t, newScripted(answer(openingText, 1, 1)))
	if f.a.openCost() != openRead+int64(f.a.model.MaxTokens) {
		t.Fatalf("it is counted as %d, without all it may write", f.a.openCost())
	}
	f.a.lines = newSoftLines(f.a.openCost(), 0, 0)
	if left := f.a.lines.left.Load(); left != f.a.openCost() {
		t.Fatalf("left %d, want %d", left, f.a.openCost())
	}
	if err := f.a.open(t.Context(), "task", notHeard); err != nil || len(f.said) != 1 {
		t.Errorf("err %v, said %+v; want it opened", err, f.said)
	}
}

// A person told something while the opening was asked for, by the model
// opening on its own here or by the tree in the store, is not told the
// opening as well.
func TestAnOpeningOvertakenByAReplyIsDropped(t *testing.T) {
	for name, overtake := range map[string]func(f *asideFixture) func() bool{
		"heard here": func(f *asideFixture) func() bool {
			return func() bool { return len(f.model.requests()) > 0 }
		},
		"said in the store": func(f *asideFixture) func() bool {
			f.model.onCall = func() { f.rows.mu.Lock(); f.rows.said = 1; f.rows.mu.Unlock() }
			return notHeard
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAside(t, newScripted(answer(openingText, 1, 1)))
			heard := overtake(f)
			if err := f.a.open(t.Context(), "task", heard); err != nil {
				t.Fatal(err)
			}
			if len(f.model.requests()) != 1 || len(f.said) != 0 || len(f.rows.posted) != 0 {
				t.Errorf("asked %d, said %+v, posted %+v; want asked once and nothing sent", len(f.model.requests()), f.said, f.rows.posted)
			}
		})
	}
}

// The model that opens as its system prompt asks, before it has read that
// the brain opened for it, is told its reply was not sent, once: it is not
// said or counted. A reply after that, or one past the first step, is sent.
// A post that failed leaves nothing to bounce.
func TestAReplyAfterTheOpeningIsNotSentTwice(t *testing.T) {
	ctx := agent.WithToolCallID(t.Context(), "c1")
	invoke := func(f *asideFixture) (string, error) {
		return f.a.saying.invoke(ctx, []byte(`{"text":"I'll start by checking the ledger."}`))
	}
	t.Run("first reply in the first step", func(t *testing.T) {
		f := newAside(t, newScripted(answer(openingText, 1, 1)))
		if err := f.a.open(t.Context(), "task", notHeard); err != nil {
			t.Fatal(err)
		}
		out, err := invoke(f)
		if err != nil || out != fmt.Sprintf(openNotSent, openingText) {
			t.Errorf("reply = %q, %v; want it not sent", out, err)
		}
		if len(f.said) != 1 || len(f.rows.posted) != 1 {
			t.Errorf("said %+v, posted %+v; want the opening only", f.said, f.rows.posted)
		}
		if out, err := invoke(f); err != nil || !strings.HasPrefix(out, "Sent.") || len(f.said) != 2 {
			t.Errorf("the second reply = %q, %v, said %d; want it sent", out, err, len(f.said))
		}
	})
	t.Run("one that calls on someone", func(t *testing.T) {
		for hand, sent := range map[string]bool{`["Raj"]`: true, `[]`: false, `[" "]`: false} {
			f := newAside(t, newScripted(answer(openingText, 1, 1)))
			if err := f.a.open(t.Context(), "task", notHeard); err != nil {
				t.Fatal(err)
			}
			out, err := f.a.saying.invoke(ctx, []byte(`{"text":"@Raj ok?","hand_to":`+hand+`}`))
			if err != nil || strings.HasPrefix(out, "Sent.") != sent {
				t.Errorf("hand_to %s: reply = %q, %v; want sent %t", hand, out, err, sent)
			}
			if !sent {
				continue
			}
			if out, err := invoke(f); err != nil || !strings.HasPrefix(out, "Sent.") {
				t.Errorf("the reply after it = %q, %v; want it sent, the opening met once", out, err)
			}
		}
	})
	t.Run("a step after the one it was posted in", func(t *testing.T) {
		f := newAside(t, newScripted(answer(openingText, 1, 1)))
		if err := f.a.open(t.Context(), "task", notHeard); err != nil {
			t.Fatal(err)
		}
		f.a.lines.stepped(1)
		if out, err := invoke(f); err != nil || !strings.HasPrefix(out, "Sent.") || len(f.said) != 2 {
			t.Errorf("reply = %q, %v, said %d; want it sent", out, err, len(f.said))
		}
	})
	t.Run("posted late, in the second step", func(t *testing.T) {
		f := newAside(t, newScripted(answer(openingText, 1, 1)))
		f.a.lines.stepped(1)
		f.a.lines.stepped(2)
		if err := f.a.open(t.Context(), "task", notHeard); err != nil {
			t.Fatal(err)
		}
		if out, _ := invoke(f); out != fmt.Sprintf(openNotSent, openingText) {
			t.Errorf("a reply in the step it was posted in = %q, want it not sent", out)
		}
	})
	t.Run("on the dashboard", func(t *testing.T) {
		f := newAside(t, newScripted(answer(openingText, 1, 1)))
		f.a.saying.toChannel = false
		if err := f.a.open(t.Context(), "task", notHeard); err != nil {
			t.Fatal(err)
		}
		if len(f.said) != 1 || len(f.rows.posted) != 0 {
			t.Errorf("said %+v, posted %+v; want the event alone", f.said, f.rows.posted)
		}
		if out, _ := invoke(f); out != fmt.Sprintf(openNotSent, openingText) {
			t.Errorf("reply = %q, want it not sent", out)
		}
	})
	t.Run("a reply sent first", func(t *testing.T) {
		f := newAside(t, newScripted(answer(openingText, 1, 1)))
		f.model.onCall = func() {
			if out, err := invoke(f); err != nil || !strings.HasPrefix(out, "Sent.") {
				t.Errorf("the model's own opening = %q, %v; want it sent", out, err)
			}
			f.rows.mu.Lock()
			f.rows.said = int64(len(f.said))
			f.rows.mu.Unlock()
		}
		if err := f.a.open(t.Context(), "task", notHeard); err != nil {
			t.Fatal(err)
		}
		if len(f.said) != 1 || f.said[0].ToolCallID == openCall {
			t.Errorf("said %+v; want the model's own opening alone", f.said)
		}
	})
	t.Run("the opening's post failed", func(t *testing.T) {
		f := newAside(t, newScripted(answer(openingText, 1, 1)))
		f.rows.postErr = errors.New("slack down")
		if err := f.a.open(t.Context(), "task", notHeard); err == nil {
			t.Fatal("a failed post was not an error")
		}
		if f.a.saying.opened.Load() != nil {
			t.Error("a reply would be bounced for an opening that did not reach the person")
		}
	})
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

// The prompt reads what the person and the agent said, not a tool's result,
// a summary or a clearing mark.
func TestTheOpeningsPromptReadsOnlyWhatWasSaid(t *testing.T) {
	history := []agent.Message{
		userSaid("the person's words"),
		{Role: agent.RoleTool, Content: []agent.Content{{Type: agent.ContentText, Text: "a tool's result"}}},
		{Role: agent.RoleUser, Content: []agent.Content{{Type: agent.ContentText, Text: "a summary"}}, Compaction: &agent.CompactionSummary{}},
		{Role: agent.RoleUser, Content: []agent.Content{{Type: agent.ContentText, Text: "a clearing"}}, Clearing: &agent.ClearingMark{}},
	}
	got := openPrompt("task", history)
	if !strings.Contains(got, "They: the person's words") {
		t.Errorf("the person's words are missing:\n%s", got)
	}
	for _, not := range []string{"a tool's result", "a summary", "a clearing"} {
		if strings.Contains(got, not) {
			t.Errorf("the prompt reads %q:\n%s", not, got)
		}
	}
}

// The prompt keeps the conversation's last messages, oldest first, each
// clipped, and then the task.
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
// first step's tool is still running, posts it, and the loop's next request
// carries it as sent. It is no side answer.
func TestAChannelRunOpensWhileItsFirstToolRuns(t *testing.T) {
	f := newExecFixture(t, nil)
	f.releaseOnceSaid(t, openCall, f.heldTool(t, "ledger_lookup"))
	f.model = newScripted(callTool("x1", "ledger_lookup", "{}"), answer("Done.", 1, 1))
	f.onAChannel(t, newScripted(answer(openingText, 30, 8)))

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	reqs := f.model.requests()
	if len(reqs) != 2 {
		t.Fatalf("%d requests, want 2", len(reqs))
	}
	if n := strings.Count(fmt.Sprint(reqs[0].System), openingLine); n != 1 {
		t.Errorf("the system prompt holds the opening line %d times, want once", n)
	}
	sent := fmt.Sprintf(openSent, openingText)
	if got := textOf(reqs[1].Messages); strings.Count(got, sent) != 1 ||
		strings.Contains(got, "The user sent this while you were working:\n"+sent) {
		t.Errorf("the request after the tool holds the opening %d times, want once and not as the person's", strings.Count(got, sent))
	}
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
	if n, err := f.store.CountRunAsides(t.Context(), f.run); err != nil || n != 0 {
		t.Errorf("side answers counted %d (%v), want the opening not among them", n, err)
	}
}

// End to end, what opens nothing: a side request that fails (the run goes
// on), a run resumed from its transcript (heard from already), and a
// channel that shows its person every step, which is not told to open
// either. Read once the run's requests beside it have ended.
func TestAChannelRunThatDoesNotOpen(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mode     string
		resumed  bool
		side     turn
		asked    int
		wantLine bool
	}{
		{"its side request fails", "final", false, turn{err: errors.New("model down")}, 1, true},
		{"resumed", "final", true, answer(openingText, 30, 8), 0, true},
		{"showing each step", "events", false, answer(openingText, 30, 8), 0, false},
		{"the run ends first", "final", false, turn{block: true}, 1, true},
		{"side answers off", "final", false, answer(openingText, 30, 8), 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newExecFixture(t, nil)
			if tc.resumed {
				f.resumes(t, []agent.Message{userSaid(runInput)})
			}
			side := newScripted(tc.side)
			f.model = newScripted(answerOnceAsked(t, side, tc.asked > 0))
			f.onAChannel(t, side)
			f.mustExec(t, `UPDATE channels SET reply_mode = $1 WHERE team_id = $2`, tc.mode, f.team)
			if tc.name == "side answers off" {
				f.exec.asides = nil
			}

			f.mustExecute(t)

			wantStatus(t, f.row(t), "succeeded", "")
			if n := len(side.requests()); n != tc.asked {
				t.Errorf("asked for %d opening(s), want %d", n, tc.asked)
			}
			var said int
			f.mustScan(t, `SELECT count(*) FROM run_events WHERE run_id = $1 AND kind = 'said'`, []any{f.run}, &said)
			if said != 0 {
				t.Errorf("said %d, want nothing", said)
			}
			if got := strings.Count(fmt.Sprint(f.model.requests()[0].System), openingLine) == 1; got != tc.wantLine {
				t.Errorf("the system prompt holds the opening line: %v, want %v", got, tc.wantLine)
			}
		})
	}
}

// openingGrace is how long a run that should open nothing holds its answer,
// for an opening it wrongly started to reach the side model.
const openingGrace = 500 * time.Millisecond

// answerOnceAsked is the main model's answer, held until side is first
// called: the loop and the opening start together, and a run that answered
// first would end before its opening was asked for. A run that wants an
// opening waits up to callWait for it; one that wants none waits
// openingGrace, so an opening it wrongly started is asked meanwhile and
// counted, not cut off by the run's end.
func answerOnceAsked(t *testing.T, side *scripted, wantOpening bool) turn {
	t.Helper()
	within := openingGrace
	if wantOpening {
		within = callWait
	}
	ans := answer("Done.", 1, 1)
	sideCalled := make(chan struct{})
	ans.release = sideCalled
	go func() {
		defer close(sideCalled)
		select {
		case <-side.called:
		case <-time.After(within):
			if wantOpening {
				t.Logf("the opening was not asked for within %v", within)
			}
		case <-t.Context().Done():
		}
	}()
	return ans
}

// End to end: a model that opens as its system prompt asks, in the step the
// brain's line went out in, is told its reply was not sent; the person gets
// one opening, and the model's next request reads that it was not sent.
func TestAModelOpeningAfterTheBrainIsNotSentTwice(t *testing.T) {
	f := newExecFixture(t, nil)
	said := make(chan struct{})
	f.releaseOnceSaid(t, openCall, sync.OnceFunc(func() { close(said) }))
	first := callTool("r1", ReplyToolName, `{"text":"I'll start by checking the ledger."}`)
	first.release = said
	f.model = newScripted(first, answer("Done.", 1, 1))
	f.onAChannel(t, newScripted(answer(openingText, 30, 8)))

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	var n int
	f.mustScan(t, `SELECT count(*) FROM run_events WHERE run_id = $1 AND kind = 'said'`, []any{f.run}, &n)
	if n != 1 {
		t.Errorf("said %d times, want the opening once", n)
	}
	reqs := f.model.requests()
	if len(reqs) != 2 || !strings.Contains(textOf(reqs[1].Messages), "Not sent: you have already told your person") {
		t.Errorf("the request after the model's reply does not say it was not sent")
	}
}
