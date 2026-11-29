package runtime

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// clock is a time a test moves on by hand.
type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *clock) pass(d time.Duration) {
	c.mu.Lock()
	c.at = c.at.Add(d)
	c.mu.Unlock()
}

// quietTree is a tree entered at a clock's now, with a store that says it
// has spoken said times.
func quietTree(t *testing.T, said int64) (*nudging, *clock, *replyStore) {
	t.Helper()
	root := uuid.New()
	c := &clock{at: time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)}
	t.Cleanup(listening(root, c.now))
	s := &replyStore{said: said}
	return &nudging{root: root, replies: s, after: quietFor}, c, s
}

func TestATreeIsNudgedOnceItHasBeenQuietForThreeMinutes(t *testing.T) {
	n, c, _ := quietTree(t, 0)

	c.pass(quietFor - time.Second)
	if n.due(t.Context()) {
		t.Fatal("nudged before three minutes")
	}
	c.pass(time.Second)
	if !n.due(t.Context()) {
		t.Fatal("not nudged after three minutes")
	}
	// Once a stretch: a run that ignores it is not asked again.
	c.pass(quietFor)
	if n.due(t.Context()) {
		t.Fatal("nudged twice in one quiet stretch")
	}
}

func TestWhatATreeSaysStartsItsQuietAgain(t *testing.T) {
	n, c, _ := quietTree(t, 0)
	c.pass(quietFor)
	if !n.due(t.Context()) {
		t.Fatal("not nudged")
	}

	heard(n.root)
	c.pass(quietFor - time.Second)
	if n.due(t.Context()) {
		t.Fatal("nudged within three minutes of saying something")
	}
	c.pass(time.Second)
	if !n.due(t.Context()) {
		t.Fatal("not nudged again after a new quiet stretch")
	}
}

// Two of the tree's ten are kept for answering a person who writes while it
// works, so a nudge never spends them.
func TestATreeWithTwoRepliesLeftIsNotNudged(t *testing.T) {
	for said, want := range map[int64]bool{7: true, 8: false, 10: false} {
		n, c, _ := quietTree(t, said)
		c.pass(quietFor)
		if got := n.due(t.Context()); got != want {
			t.Errorf("said %d: due = %v, want %v", said, got, want)
		}
	}
}

func TestACountThatFailsNudgesNothing(t *testing.T) {
	n, c, s := quietTree(t, 0)
	s.countErr = errors.New("database down")
	c.pass(quietFor)
	if n.due(t.Context()) {
		t.Fatal("nudged without knowing how many replies are left")
	}
}

// A tree nobody listens for: a replay, a run that answers nobody, a channel
// that shows every step, a root that has ended.
func TestATreeNoRootListensForIsNeverNudged(t *testing.T) {
	root := uuid.New()
	c := &clock{at: time.Now()}
	leave := listening(root, c.now)
	leave()
	n := &nudging{root: root, replies: &replyStore{}, after: quietFor}
	c.pass(time.Hour)
	if n.due(t.Context()) {
		t.Fatal("a tree no root listens for was nudged")
	}
	heard(root) // and hearing from one does nothing
}

func TestASoftLineHandsTheNudgeToTheRun(t *testing.T) {
	n, c, _ := quietTree(t, 0)
	run := &fakeRun{}
	lines := newSoftLines(1_000_000, 0)
	lines.hold(run)
	lines.quiet = n

	lines.nudge(t.Context())
	c.pass(quietFor)
	lines.nudge(t.Context())
	lines.nudge(t.Context())
	if len(run.noted) != 1 || run.noted[0] != nudgeText {
		t.Fatalf("noted %q, want the nudge once", run.noted)
	}
}

// Wrapping up, every tool refuses, reply among them: a nudge would ask for
// what cannot be done.
func TestARunWrappingUpIsNotNudged(t *testing.T) {
	n, c, _ := quietTree(t, 0)
	run := &fakeRun{}
	lines := newSoftLines(1_000_000, 0)
	lines.hold(run)
	lines.quiet = n
	lines.wrap(timeWrapUp)

	c.pass(quietFor)
	lines.nudge(t.Context())
	if len(run.noted) != 0 {
		t.Fatalf("noted %q while wrapping up", run.noted)
	}
}

func TestReplyAsksForAFirstLineBeforeLongWork(t *testing.T) {
	desc := (&replying{}).tool().Description
	want := "Before work that will take more than a moment (several tool calls, a delegate, a long command), " +
		"say first, in a line, what you are about to do."
	if !strings.Contains(desc, want) {
		t.Errorf("reply's description is %q, want it to contain %q", desc, want)
	}
}

func TestWhatReplySaysIsHeard(t *testing.T) {
	f := newReplyFixture(toDashboard)
	c := &clock{at: time.Now()}
	t.Cleanup(listening(f.run.RootRunID, c.now))
	n := &nudging{root: f.run.RootRunID, replies: f.store, after: quietFor}
	c.pass(quietFor)

	if _, err := f.reply(t, `{"text":"pushed step 1; on the block checks now"}`); err != nil {
		t.Fatal(err)
	}
	if n.due(t.Context()) {
		t.Fatal("nudged right after the tree said something")
	}
}

// End to end: a channel run quiet for three minutes is handed the nudge
// once, and a channel that shows its person every step never is.
func TestAQuietChannelRunIsNudgedOnceUnlessItsChannelShowsEachStep(t *testing.T) {
	for mode, want := range map[string]int{"final": 1, "events": 0} {
		t.Run(mode, func(t *testing.T) {
			f := newExecFixture(t, nil)
			var session, channel uuid.UUID
			f.mustScan(t, `SELECT session_id FROM runs WHERE id = $1`, []any{f.run}, &session)
			f.mustScan(t, `INSERT INTO channels (team_id, provider, name, reply_mode) VALUES ($1, 'telegram', 'bot', $2) RETURNING id`,
				[]any{f.team, mode}, &channel)
			f.mustExec(t, `UPDATE sessions SET channel_id = $1, provider_ref = '42' WHERE id = $2`, channel, session)
			f.model = newScripted(callTool("c1", ReplyToolName, `{"text":"On it."}`), answer("Done.", 1, 1))
			f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) { return f.model, nil },
				agent.Endpoint{BaseURL: "http://model.test"})
			f.exec.builder.WithReplies(f.store)
			f.exec.kickEvent = (&stepKicks{}).kick
			// Entered at the first read, three minutes and more quiet at every
			// read after: the first step is due, and the reply starts it again.
			first := true
			start := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)
			var mu sync.Mutex
			f.exec.quietNow = func() time.Time {
				mu.Lock()
				defer mu.Unlock()
				if first {
					first = false
					return start
				}
				return start.Add(4 * time.Minute)
			}
			f.answersAChannel(t)

			f.mustExecute(t)

			wantStatus(t, f.row(t), "succeeded", "")
			reqs := f.model.requests()
			last := textOf(reqs[len(reqs)-1].Messages)
			if got := strings.Count(last, nudgeText); got != want {
				t.Errorf("the run's last request holds the nudge %d times, want %d: %q", got, want, last)
			}
			if strings.Contains(last, "The user sent this while you were working:\n"+nudgeText) {
				t.Error("the nudge reached the model as the person's words")
			}
		})
	}
}
