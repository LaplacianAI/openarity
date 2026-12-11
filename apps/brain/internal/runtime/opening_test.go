package runtime

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// openingTree is quietTree for a root that opens, marked as just asked.
func openingTree(t *testing.T) (*nudging, *clock) {
	t.Helper()
	n, c, _ := quietTree(t, 0)
	n.isRoot = true
	n.book.opening(n.root)
	return n, c
}

// A root just asked something opens once: the first ask says so, and every
// one after it does not.
func TestARootJustAskedOpensOnce(t *testing.T) {
	n, _ := openingTree(t)
	if !n.claimOpening() {
		t.Fatal("a root just asked does not open")
	}
	if n.claimOpening() {
		t.Error("a root opened twice")
	}
}

// What does not open: a delegate (its root did), a tree never marked (a run
// resumed by an answer), and a tree whose person has heard from it.
func TestWhatDoesNotOpen(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(n *nudging)
	}{
		{"a delegate", func(n *nudging) { n.isRoot = false }},
		{"a resumed run, never marked", func(n *nudging) {
			q, _ := n.book.of(n.root)
			q.open = false
		}},
		{"heard after it was marked", func(n *nudging) { n.book.markHeard(n.root) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, _ := openingTree(t)
			tc.setup(n)
			if n.claimOpening() {
				t.Error("it opened")
			}
		})
	}

	// Heard before it was marked: a tree that already spoke is not marked.
	n, _, _ := quietTree(t, 0)
	n.isRoot = true
	n.book.markHeard(n.root)
	n.book.opening(n.root)
	if n.claimOpening() {
		t.Error("a tree heard from before it was marked opened")
	}
}

// The opening starts the quiet stretch: the 3-minute nudge comes three
// minutes after it, not three minutes after the person asked.
func TestTheOpeningStartsTheQuietStretch(t *testing.T) {
	n, c := openingTree(t)
	c.pass(2 * time.Minute)
	if !n.claimOpening() {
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

// A reply landing as the opening is claimed: the opening is claimed at most
// once, whichever comes first.
func TestAnOpeningRacingAReplyIsClaimedAtMostOnce(t *testing.T) {
	for range 100 {
		n, _ := openingTree(t)
		var wg sync.WaitGroup
		var claims atomic.Int32
		for range 4 {
			wg.Go(func() {
				if n.claimOpening() {
					claims.Add(1)
				}
			})
		}
		wg.Go(func() { n.book.markHeard(n.root) })
		wg.Wait()
		if c := claims.Load(); c > 1 {
			t.Fatalf("claimed %d times", c)
		}
	}
}

// The opening line goes to the root that opens and to no other run, as a
// block of its own after the cached ones, without writing to the System it
// was given.
func TestWithOpeningLine(t *testing.T) {
	n, _ := openingTree(t)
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

// The soft line hands the opening to the run at its first step only.
func TestASoftLineOpensAtTheFirstStep(t *testing.T) {
	n, _ := openingTree(t)
	lines, run := lined(n)
	for step := 1; step <= 3; step++ {
		lines.stepped(step)
		lines.nudge(t.Context())
	}
	if len(run.noted) != 1 || run.noted[0] != openingNote {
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

// End to end: a channel run a message started is told to open in its
// system prompt, outside the cached blocks' breakpoints, and handed the
// opening with the request after its first tool call, once. A run resumed
// from its transcript has been heard from, and is not handed it; a channel
// that shows its person every step is neither told nor handed it.
func TestAChannelRunOpensUnlessItWasResumedOrShowsEachStep(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mode     string
		resumed  bool
		wantLine bool
		wantNote int
	}{
		{"started by a message", "final", false, true, 1},
		{"resumed", "final", true, true, 0},
		{"showing each step", "events", false, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newExecFixture(t, nil)
			if tc.resumed {
				f.resumes(t, []agent.Message{userSaid(runInput)})
			}
			var session, channel uuid.UUID
			f.mustScan(t, `SELECT session_id FROM runs WHERE id = $1`, []any{f.run}, &session)
			f.mustScan(t, `INSERT INTO channels (team_id, provider, name, reply_mode) VALUES ($1, 'telegram', 'bot', $2) RETURNING id`,
				[]any{f.team, tc.mode}, &channel)
			f.mustExec(t, `UPDATE sessions SET channel_id = $1, provider_ref = '42' WHERE id = $2`, channel, session)
			look := func(id string) turn { return callTool(id, GraphToolName, `{"query":"bugs"}`) }
			f.model = newScripted(look("c1"), look("c2"), answer("Done.", 1, 1))
			f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) { return f.model, nil },
				agent.Endpoint{BaseURL: "http://model.test"})
			f.exec.builder.WithReplies(f.store)
			f.exec.kickEvent = (&stepKicks{}).kick
			f.answersAChannel(t)

			f.mustExecute(t)

			wantStatus(t, f.row(t), "succeeded", "")
			reqs := f.model.requests()
			if len(reqs) < 3 {
				t.Fatalf("%d requests, want 3: the note's two possible requests and one after", len(reqs))
			}
			lines := 0
			for _, c := range reqs[0].System {
				if c.Text == openingLine {
					lines++
					if c.Cacheable {
						t.Error("the opening line is a cache breakpoint of its own")
					}
				}
			}
			if got := lines == 1; got != tc.wantLine {
				t.Errorf("the system prompt holds the opening line %d times, want it %v", lines, tc.wantLine)
			}
			// The note rides the step's own request or the one after it,
			// as the recorder reaches the step before or after the request
			// leaves; a note once carried stays in every request after.
			last := textOf(reqs[len(reqs)-1].Messages)
			if got := strings.Count(last, openingNote); got != tc.wantNote {
				t.Errorf("the run's requests hold the opening %d times, want %d", got, tc.wantNote)
			}
			for i, r := range reqs {
				if got := strings.Count(textOf(r.Messages), openingNote); got > 1 {
					t.Errorf("request %d holds the opening %d times", i+1, got)
				}
			}
			if strings.Contains(last, "The user sent this while you were working:\n"+openingNote) {
				t.Error("the opening reached the model as the person's words")
			}
		})
	}
}
