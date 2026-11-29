package runtime

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// clock is a time a test moves on by hand.
type clock struct {
	mu sync.Mutex
	at time.Time
}

func newClock() *clock { return &clock{at: time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC)} }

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

// quietTree is a tree whose root listens from a clock's now, with a store
// that says it has spoken said times.
func quietTree(t *testing.T, said int64) (*nudging, *clock, *replyStore) {
	t.Helper()
	c := newClock()
	book := newQuietBook(c.now)
	root := uuid.New()
	t.Cleanup(book.listen(root))
	s := &replyStore{said: said}
	return &nudging{book: book, root: root, replies: s}, c, s
}

func isDue(t *testing.T, n *nudging) bool {
	t.Helper()
	_, ok := n.due(t.Context())
	return ok
}

func TestATreeIsNudgedOnceItHasBeenQuietForThreeMinutes(t *testing.T) {
	n, c, _ := quietTree(t, 0)

	c.pass(quietFor - time.Nanosecond)
	if isDue(t, n) {
		t.Fatal("nudged before three minutes")
	}
	c.pass(time.Nanosecond)
	if !isDue(t, n) {
		t.Fatal("not nudged at three minutes")
	}
	// Once a stretch: a run that ignores it is not asked again.
	c.pass(quietFor)
	if isDue(t, n) {
		t.Fatal("nudged twice in one quiet stretch")
	}
}

func TestWhatATreeSaysStartsItsQuietAgain(t *testing.T) {
	n, c, _ := quietTree(t, 0)
	c.pass(quietFor)
	if !isDue(t, n) {
		t.Fatal("not nudged")
	}

	n.book.markHeard(n.root)
	c.pass(quietFor - time.Second)
	if isDue(t, n) {
		t.Fatal("nudged within three minutes of saying something")
	}
	c.pass(time.Second)
	if !isDue(t, n) {
		t.Fatal("not nudged again after a new quiet stretch")
	}
}

// Two of the tree's ten are kept for answering a person who writes while it
// works, so a nudge never spends them; and what a tree has said only grows,
// so it is not counted again.
func TestATreeWithTwoRepliesLeftIsNotNudged(t *testing.T) {
	for _, tc := range []struct {
		said int64
		want bool
	}{{7, true}, {8, false}, {10, false}} {
		t.Run("", func(t *testing.T) {
			n, c, s := quietTree(t, tc.said)
			counts := 0
			s.onCount = func(context.Context) { counts++ }
			c.pass(quietFor)
			if got := isDue(t, n); got != tc.want {
				t.Fatalf("said %d: due = %v, want %v", tc.said, got, tc.want)
			}
			if tc.want {
				return
			}
			n.book.markHeard(n.root)
			c.pass(quietFor)
			if isDue(t, n) || counts != 1 {
				t.Fatalf("said %d: counted %d times, nudged after; want it counted once and never nudged", tc.said, counts)
			}
		})
	}
}

func TestACountThatFailsNudgesNothingAndIsTriedAgain(t *testing.T) {
	n, c, s := quietTree(t, 0)
	s.countErr = errors.New("database down")
	c.pass(quietFor)
	if isDue(t, n) {
		t.Fatal("nudged without knowing how many replies are left")
	}
	s.countErr = nil
	if !isDue(t, n) {
		t.Fatal("a count that failed once kept the stretch from being nudged")
	}
}

// A tree nobody listens for: a replay, a run that answers nobody, a channel
// that shows every step, a root that has ended.
func TestATreeNoRootListensForIsNeverNudged(t *testing.T) {
	c := newClock()
	book := newQuietBook(c.now)
	root := uuid.New()
	book.listen(root)()
	n := &nudging{book: book, root: root, replies: &replyStore{}}
	c.pass(time.Hour)
	if isDue(t, n) {
		t.Fatal("a tree no root listens for was nudged")
	}
	book.markHeard(root) // and hearing from one does nothing
}

// A root that parks and resumes listens again; the first run's leaving does
// not end the second's.
func TestLeavingDoesNotEndANewerListen(t *testing.T) {
	c := newClock()
	book := newQuietBook(c.now)
	root := uuid.New()
	first := book.listen(root)
	t.Cleanup(book.listen(root))
	first()
	if _, ok := book.of(root); !ok {
		t.Fatal("an older run's leaving removed the tree a newer one listens for")
	}
}

// The person hearing from the tree while a nudge counts its replies ends the
// stretch: the count's answer nudges nothing, and the next stretch is whole.
func TestHearingFromTheTreeWhileItCountsCancelsTheNudge(t *testing.T) {
	n, c, s := quietTree(t, 0)
	s.onCount = func(context.Context) { n.book.markHeard(n.root) }
	c.pass(quietFor)
	if isDue(t, n) {
		t.Fatal("nudged a tree that spoke while it was counted")
	}
	s.onCount = nil
	c.pass(quietFor)
	if !isDue(t, n) {
		t.Fatal("the stretch after it was not nudged")
	}
}

// A count is a database call: a reply marking the tree heard must not wait
// for one.
func TestMarkingHeardDoesNotWaitForACount(t *testing.T) {
	n, c, s := quietTree(t, 0)
	counting, release := make(chan struct{}), make(chan struct{})
	s.onCount = func(context.Context) {
		close(counting)
		<-release
	}
	c.pass(quietFor)
	done := make(chan bool)
	go func() { done <- isDue(t, n) }()
	<-counting

	marked := make(chan struct{})
	go func() {
		n.book.markHeard(n.root)
		close(marked)
	}()
	select {
	case <-marked:
	case <-time.After(5 * time.Second):
		t.Fatal("marking the tree heard waited for a count")
	}
	close(release)
	if <-done {
		t.Fatal("nudged a tree that spoke while it was counted")
	}
}

// A count that hangs gives up within countWithin, nudging nothing, so the
// recorder that asked carries on.
func TestACountIsGivenAWhileAndNoLonger(t *testing.T) {
	n, c, s := quietTree(t, 0)
	var left time.Duration
	s.onCount = func(ctx context.Context) {
		if until, ok := ctx.Deadline(); ok {
			left = time.Until(until)
		}
	}
	c.pass(quietFor)
	isDue(t, n)
	if left <= 0 || left > countWithin {
		t.Fatalf("the count had %v to answer, want at most %v", left, countWithin)
	}
}

// A delegate is nudged within its root's tree: one nudge a stretch for the
// tree, whichever of its runs takes the step.
func TestATreesRunsShareOneNudge(t *testing.T) {
	root, c, s := quietTree(t, 0)
	delegate := &nudging{book: root.book, root: root.root, replies: s}
	c.pass(quietFor)
	if !isDue(t, delegate) {
		t.Fatal("the delegate's step was not nudged")
	}
	if isDue(t, root) {
		t.Fatal("the root was nudged again in the same stretch")
	}
}

// A nudge taken back after its stretch ended leaves the next stretch's be.
func TestANudgeTakenBackLateChangesNothing(t *testing.T) {
	n, c, _ := quietTree(t, 0)
	c.pass(quietFor)
	old, ok := n.due(t.Context())
	if !ok {
		t.Fatal("not nudged")
	}
	n.book.markHeard(n.root)
	c.pass(quietFor)
	if !isDue(t, n) {
		t.Fatal("the next stretch was not nudged")
	}
	n.unnudge(old)
	if isDue(t, n) {
		t.Fatal("taking back the last stretch's nudge reopened this one")
	}
}

// lined is a soft line holding a run, nudged within n's tree.
func lined(n *nudging) (*softLines, *fakeRun) {
	run := &fakeRun{}
	lines := newSoftLines(1_000_000, 0)
	lines.hold(run)
	lines.nudger = n
	return lines, run
}

func TestASoftLineHandsTheNudgeToTheRun(t *testing.T) {
	n, c, _ := quietTree(t, 0)
	lines, run := lined(n)

	lines.stepped(1)
	lines.nudge(t.Context())
	c.pass(quietFor)
	lines.stepped(2)
	lines.nudge(t.Context())
	lines.stepped(3)
	lines.nudge(t.Context())
	if len(run.noted) != 1 || run.noted[0] != nudgeText {
		t.Fatalf("noted %q, want the nudge once", run.noted)
	}
	lines.ended()
	if isDue(t, n) {
		t.Fatal("a nudge the run carried on a later step was taken back")
	}
}

// Wrapping up, every tool refuses, reply among them: a nudge would ask for
// what cannot be done.
func TestARunWrappingUpIsNotNudged(t *testing.T) {
	n, c, _ := quietTree(t, 0)
	lines, run := lined(n)
	lines.wrap(timeWrapUp)

	c.pass(quietFor)
	lines.nudge(t.Context())
	if len(run.noted) != 0 {
		t.Fatalf("noted %q while wrapping up", run.noted)
	}
}

// A run that finished before taking the note, or ended on the step it was
// nudged at, never carried it: the tree's next step may be nudged instead.
func TestANudgeTheRunNeverCarriedIsTakenBack(t *testing.T) {
	for name, end := range map[string]func(*softLines, *fakeRun){
		"finished":  func(_ *softLines, run *fakeRun) { run.noteErr = agent.ErrRunFinished },
		"last step": func(*softLines, *fakeRun) {},
	} {
		t.Run(name, func(t *testing.T) {
			n, c, _ := quietTree(t, 0)
			lines, run := lined(n)
			end(lines, run)
			c.pass(quietFor)
			lines.stepped(4)
			lines.nudge(t.Context())
			lines.ended()
			if !isDue(t, n) {
				t.Fatal("the tree's next step was not nudged")
			}
		})
	}
}

func TestReplyAsksForAFirstLineAndKeepsTwoForThePerson(t *testing.T) {
	desc := (&replying{}).tool().Description
	for _, want := range []string{
		"Before work that will take more than a moment (several tool calls, a delegate, a long command), " +
			"say first, in a line, what you are about to do.",
		"keep the last 2 for answering what they write while you work.",
	} {
		if !strings.Contains(desc, want) {
			t.Errorf("reply's description is %q, want it to contain %q", desc, want)
		}
	}
}

// heardReply is a reply fixture whose tree's root listens, quiet for three
// minutes already.
func heardReply(t *testing.T, reach db.GetReplyReachRow) (*replyFixture, *nudging) {
	t.Helper()
	f := newReplyFixture(reach)
	c := newClock()
	f.builder.quiet = newQuietBook(c.now)
	t.Cleanup(f.builder.quiet.listen(f.run.RootRunID))
	c.pass(quietFor)
	return f, &nudging{book: f.builder.quiet, root: f.run.RootRunID, replies: f.store}
}

func TestWhatReplySaysIsHeard(t *testing.T) {
	f, n := heardReply(t, toDashboard)
	if _, err := f.reply(t, `{"text":"pushed step 1; on the block checks now"}`); err != nil {
		t.Fatal(err)
	}
	if isDue(t, n) {
		t.Fatal("nudged right after the tree said something")
	}
}

// A reply the channel never took told the person nothing.
func TestAReplyThatDidNotReachThePersonIsNotHeard(t *testing.T) {
	f, n := heardReply(t, toChannel)
	f.store.inserted = 0
	if _, err := f.reply(t, `{"text":"pushed step 1"}`); err == nil {
		t.Fatal("a reply that was not posted said it was sent")
	}
	if !isDue(t, n) {
		t.Fatal("a reply that never reached the person started the quiet again")
	}
}

func TestASideAnswerIsHeardOnceItIsPosted(t *testing.T) {
	for name, tc := range map[string]struct {
		postErr error
		heard   bool
	}{"posted": {nil, true}, "not posted": {errors.New("down"), false}} {
		t.Run(name, func(t *testing.T) {
			f := newAside(t, newScripted(answer(sideAnswer, 1, 1)))
			f.rows.postErr = tc.postErr
			c := newClock()
			book := newQuietBook(c.now)
			root := f.a.run.RootRunID
			t.Cleanup(book.listen(root))
			f.a.saying.heard = func() { book.markHeard(root) }
			c.pass(quietFor)

			_ = f.a.tick(t.Context())
			n := &nudging{book: book, root: root, replies: &replyStore{}}
			if got := !isDue(t, n); got != tc.heard {
				t.Fatalf("heard = %v, want %v", got, tc.heard)
			}
		})
	}
}

// Which runs a tree's book is kept for: a root that holds reply and answers
// someone who does not already see each step, and its delegates.
func TestWhichRunsAreNudged(t *testing.T) {
	root := db.Run{ID: uuid.New()}
	root.RootRunID = root.ID
	delegate := db.Run{ID: uuid.New(), RootRunID: root.ID, ParentRunID: &root.ID}
	holds := Built{saying: &replying{store: &replyStore{}}}
	for _, tc := range []struct {
		name       string
		row        db.Run
		built      Built
		stepsShown bool
		modeKnown  bool
		listening  bool
		want       bool
	}{
		{"a root that holds reply", root, holds, false, true, false, true},
		{"a root without reply", root, Built{}, false, true, false, false},
		{"a root whose channel shows each step", root, holds, true, true, false, false},
		{"a root whose channel's reply mode could not be read", root, holds, false, false, false, false},
		{"a delegate of a listening root", delegate, holds, false, true, true, true},
		{"a delegate nobody listens for", delegate, holds, false, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := &Executor{quiet: newQuietBook(time.Now)}
			if tc.listening {
				t.Cleanup(e.quiet.listen(root.ID))
			}
			n, leave := e.nudgerFor(tc.row, tc.built, tc.stepsShown, tc.modeKnown)
			if got := n != nil; got != tc.want {
				t.Fatalf("nudged = %v, want %v", got, tc.want)
			}
			leave()
			if _, ok := e.quiet.of(root.ID); ok != tc.listening {
				t.Fatalf("after the run, the root listens = %v, want %v", ok, tc.listening)
			}
		})
	}
}

// End to end: a channel run quiet for three minutes is handed the nudge
// once, and a channel that shows its person every step never is. The clock
// moves only as the run's graph searches run, which the recorder has always
// finished the step's nudge by.
func TestAQuietChannelRunIsNudgedOnceUnlessItsChannelShowsEachStep(t *testing.T) {
	for mode, want := range map[string]int{"final": 1, "events": 0} {
		t.Run(mode, func(t *testing.T) {
			f := newExecFixture(t, nil)
			var session, channel uuid.UUID
			f.mustScan(t, `SELECT session_id FROM runs WHERE id = $1`, []any{f.run}, &session)
			f.mustScan(t, `INSERT INTO channels (team_id, provider, name, reply_mode) VALUES ($1, 'telegram', 'bot', $2) RETURNING id`,
				[]any{f.team, mode}, &channel)
			f.mustExec(t, `UPDATE sessions SET channel_id = $1, provider_ref = '42' WHERE id = $2`, channel, session)
			look := func(id string) turn { return callTool(id, GraphToolName, `{"query":"bugs"}`) }
			f.model = newScripted(look("c1"), look("c2"), answer("Done.", 1, 1))
			f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) { return f.model, nil },
				agent.Endpoint{BaseURL: "http://model.test"})
			f.exec.builder.WithReplies(f.store)
			f.exec.kickEvent = (&stepKicks{}).kick
			c := newClock()
			f.exec.quiet.now = c.now
			// Step 1 is not quiet; its search passes four minutes, so step 2 is.
			f.graph.onSearch = func() { c.pass(4 * time.Minute) }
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
			if _, ok := f.exec.quiet.of(f.run); ok {
				t.Error("the root still listens after it ended")
			}
		})
	}
}

// End to end: a run nudged at the step it answers on never carried the note,
// so the nudge is taken back for the tree's other runs.
func TestANudgeAtARunsLastStepIsTakenBack(t *testing.T) {
	f := newExecFixture(t, nil)
	f.model = newScripted(callTool("c1", GraphToolName, `{"query":"bugs"}`), answer("Done.", 1, 1))
	f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) { return f.model, nil },
		agent.Endpoint{BaseURL: "http://model.test"})
	f.exec.builder.WithReplies(f.store)
	c := newClock()
	f.exec.quiet.now = c.now
	var tree *quiet
	f.graph.onSearch = func() {
		tree, _ = f.exec.quiet.of(f.run)
		c.pass(4 * time.Minute)
	}
	f.answersAChannel(t)

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	if tree == nil {
		t.Fatal("the root did not listen for its tree")
	}
	tree.mu.Lock()
	defer tree.mu.Unlock()
	if tree.nudged {
		t.Error("a nudge the run ended before carrying was kept")
	}
	if n := strings.Count(textOf(f.model.requests()[1].Messages), nudgeText); n != 0 {
		t.Errorf("the last request holds the nudge %d times; it was given after that request left", n)
	}
}
