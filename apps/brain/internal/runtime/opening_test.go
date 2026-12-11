package runtime

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// openingTree is quietTree for a root that opens, marked as just asked.
func openingTree(t *testing.T) (*nudging, *clock) {
	t.Helper()
	n, c, _ := quietTree(t, 0)
	n.opens = true
	n.book.opening(n.root)
	return n, c
}

// A root just asked something opens once: the first ask says so, and every
// one after it does not.
func TestARootJustAskedOpensOnce(t *testing.T) {
	n, _ := openingTree(t)
	if !n.opened() {
		t.Fatal("a root just asked does not open")
	}
	if n.opened() {
		t.Error("a root opened twice")
	}
}

// What does not open: a delegate (its root did), a tree never marked (a run
// resumed by an answer), a tree whose person has heard from it, and a tree
// with too few replies left.
func TestWhatDoesNotOpen(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(n *nudging)
	}{
		{"a delegate", func(n *nudging) { n.opens = false }},
		{"a resumed run, never marked", func(n *nudging) {
			q, _ := n.book.of(n.root)
			q.open = false
		}},
		{"heard after it was marked", func(n *nudging) { n.book.markHeard(n.root) }},
		{"spent", func(n *nudging) {
			q, _ := n.book.of(n.root)
			q.spent = true
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, _ := openingTree(t)
			tc.setup(n)
			if n.opened() {
				t.Error("it opened")
			}
		})
	}

	// Heard before it was marked: a tree that already spoke is not marked.
	n, _, _ := quietTree(t, 0)
	n.opens = true
	n.book.markHeard(n.root)
	n.book.opening(n.root)
	if n.opened() {
		t.Error("a tree heard from before it was marked opened")
	}
}

// The opening starts the quiet stretch: the 3-minute nudge comes three
// minutes after it, not three minutes after the person asked.
func TestTheOpeningStartsTheQuietStretch(t *testing.T) {
	n, c := openingTree(t)
	c.pass(2 * time.Minute)
	if !n.opened() {
		t.Fatal("did not open")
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

// The soft line hands the opening to the run at its first step only.
func TestASoftLineOpensAtTheFirstStep(t *testing.T) {
	n, _ := openingTree(t)
	lines, run := lined(n)
	for step := 1; step <= 3; step++ {
		lines.stepped(step)
		lines.nudge(t.Context())
	}
	if len(run.noted) != 1 || run.noted[0] != openingText {
		t.Fatalf("noted %q, want the opening once", run.noted)
	}

	// Marked after the first step has passed, nothing opens.
	n, _ = openingTree(t)
	lines, run = lined(n)
	lines.stepped(2)
	lines.nudge(t.Context())
	if len(run.noted) != 0 {
		t.Errorf("noted %q at step 2", run.noted)
	}
}

// A root that holds reply is told to open in its system prompt, outside the
// cached blocks' breakpoints; a delegate and a run without reply are not.
func TestTheSystemPromptAsksARootToOpen(t *testing.T) {
	root := newReplyFixture(toDashboard)
	b := root.build(t)
	if !strings.Contains(systemText(b), openingPrompt) {
		t.Fatalf("system prompt %q lacks the opening line", systemText(b))
	}
	for _, c := range b.Spec.System {
		if c.Text == openingPrompt && c.Cacheable {
			t.Error("the opening line is a cache breakpoint of its own")
		}
	}

	if strings.Contains(systemText(newFixture().build(t)), openingPrompt) {
		t.Error("a run without reply is told to open")
	}

	child := newReplyFixture(toDashboard)
	parent := uuid.New()
	child.run.ParentRunID = &parent
	if strings.Contains(systemText(child.build(t)), openingPrompt) {
		t.Error("a delegate is told to open")
	}
}

// End to end: a channel run a message started is handed the opening with
// the request after its first tool call, once; a run resumed from its
// transcript has been heard from, and is not.
func TestAChannelRunOpensUnlessItWasResumed(t *testing.T) {
	for _, tc := range []struct {
		name    string
		resumed bool
		want    int
	}{{"started by a message", false, 1}, {"resumed", true, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newExecFixture(t, nil)
			if tc.resumed {
				f.resumes(t, []agent.Message{userSaid(runInput)})
			}
			look := func(id string) turn { return callTool(id, GraphToolName, `{"query":"bugs"}`) }
			f.model = newScripted(look("c1"), look("c2"), answer("Done.", 1, 1))
			f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) { return f.model, nil },
				agent.Endpoint{BaseURL: "http://model.test"})
			f.exec.builder.WithReplies(f.store)
			f.answersAChannel(t)

			f.mustExecute(t)

			wantStatus(t, f.row(t), "succeeded", "")
			reqs := f.model.requests()
			if n := strings.Count(textOf(reqs[0].Messages), openingText); n != 0 {
				t.Errorf("the first request holds the opening %d times; it rides the one after the first tools", n)
			}
			last := textOf(reqs[len(reqs)-1].Messages)
			if got := strings.Count(last, openingText); got != tc.want {
				t.Errorf("the run's requests hold the opening %d times, want %d", got, tc.want)
			}
			if strings.Contains(last, "The user sent this while you were working:\n"+openingText) {
				t.Error("the opening reached the model as the person's words")
			}
		})
	}
}
