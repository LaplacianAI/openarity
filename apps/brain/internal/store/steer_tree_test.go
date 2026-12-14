package store

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// steersAt is what waits under a transcript key, oldest first.
func steersAt(t *testing.T, s *Store, key string) []string {
	t.Helper()
	rows, err := s.pool.Query(t.Context(), `SELECT text FROM agent_steers WHERE session = $1 ORDER BY id`, key)
	if err != nil {
		t.Fatalf("read steers: %v", err)
	}
	texts, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("read steers: %v", err)
	}
	return texts
}

func steerTree(t *testing.T, s *Store, root db.Run, text string) string {
	t.Helper()
	key, err := s.SteerTree(t.Context(), db.SteerTreeParams{RootID: root.ID, Text: text})
	if err != nil {
		t.Fatalf("SteerTree: %v", err)
	}
	return key
}

func addSteer(t *testing.T, s *Store, run uuid.UUID, text string) {
	t.Helper()
	if err := s.AddSteer(t.Context(), db.AddSteerParams{RunID: run, Text: text}); err != nil {
		t.Fatalf("AddSteer: %v", err)
	}
}

// endRun ends a run as its worker does, in the transaction that hands up
// what it never read.
func endRun(t *testing.T, s *Store, id uuid.UUID, status string) uuid.UUID {
	t.Helper()
	n, followUp, err := s.FinishRunWithEvent(t.Context(),
		db.FinishRunParams{ID: id, Worker: "w1", Status: status},
		db.AppendRunEventParams{RunID: id, Kind: "finished", Payload: []byte(`{}`), Worker: "w1"})
	if err != nil || n != 1 {
		t.Fatalf("FinishRunWithEvent(%s) = %d, %v", id, n, err)
	}
	return followUp
}

// makeWaiting parks a run as a run waiting for a person is parked.
func makeWaiting(t *testing.T, s *Store, id uuid.UUID) {
	t.Helper()
	if _, err := s.pool.Exec(t.Context(), `UPDATE runs SET status = 'waiting', worker = NULL, heartbeat_at = NULL,
		waiting_since = now() WHERE id = $1`, id); err != nil {
		t.Fatalf("park %s: %v", id, err)
	}
}

// readerOf is the run a message is read by, or nil.
func readerOf(t *testing.T, s *Store, message uuid.UUID) *uuid.UUID {
	t.Helper()
	var by *uuid.UUID
	if err := s.pool.QueryRow(t.Context(), `SELECT consumed_by FROM messages WHERE id = $1`, message).Scan(&by); err != nil {
		t.Fatalf("read message %s: %v", message, err)
	}
	return by
}

// eventKinds are a run's events' kinds, in order.
func eventKinds(t *testing.T, s *Store, run uuid.UUID) []string {
	t.Helper()
	rows, err := s.pool.Query(t.Context(), `SELECT kind FROM run_events WHERE run_id = $1 ORDER BY seq`, run)
	if err != nil {
		t.Fatalf("read events: %v", err)
	}
	kinds, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("read events: %v", err)
	}
	return kinds
}

// sentBefore and cancelledAgo place a message before a cancel on the
// database's clock: now() is a transaction's start, so the test moves the
// earlier rows back rather than sleeping.
const (
	sentBefore   = "10 seconds"
	cancelledAgo = "5 seconds"
)

func shiftBack(t *testing.T, s *Store, query string, id any, by string) {
	t.Helper()
	if _, err := s.pool.Exec(t.Context(), query, id, by); err != nil {
		t.Fatalf("backdate: %v", err)
	}
}

// flagCancel asks a run to cancel as RequestRunCancel does a running one,
// without its cascade.
func flagCancel(t *testing.T, s *Store, run uuid.UUID) {
	t.Helper()
	backdateCancel(t, s, run, "0 seconds")
}

// backdateSteers, backdateMessage and backdateCancel move a key's steers, a
// message, or a run's cancel back by an offset.
func backdateSteers(t *testing.T, s *Store, key, by string) {
	t.Helper()
	shiftBack(t, s, `UPDATE agent_steers SET created_at = now() - $2::interval WHERE session = $1`, key, by)
}

func backdateMessage(t *testing.T, s *Store, id uuid.UUID, by string) {
	t.Helper()
	shiftBack(t, s, `UPDATE messages SET received_at = now() - $2::interval WHERE id = $1`, id, by)
}

func backdateCancel(t *testing.T, s *Store, run uuid.UUID, by string) {
	t.Helper()
	shiftBack(t, s, `UPDATE runs SET cancel_requested_at = now() - $2::interval WHERE id = $1`, run, by)
}

func takeSteers(t *testing.T, s *Store, key string, run uuid.UUID) []string {
	t.Helper()
	got, err := s.TakeSteersUnlessCancelled(t.Context(), db.TakeSteersUnlessCancelledParams{Session: key, RunID: run})
	if err != nil {
		t.Fatalf("TakeSteersUnlessCancelled: %v", err)
	}
	return got
}

func repliesOf(t *testing.T, s *Store, run uuid.UUID) int {
	t.Helper()
	var n int
	if err := s.pool.QueryRow(t.Context(), `SELECT count(*) FROM replies WHERE run_id = $1`, run).Scan(&n); err != nil {
		t.Fatalf("count replies: %v", err)
	}
	return n
}

// treeOf is a running root with a running delegate and, below it, a running
// grandchild.
func treeOf(t *testing.T, s *Store, team string) (root, child, grandchild db.Run) {
	t.Helper()
	f := newRunFixture(t, s, team)
	root = createRun(t, s, f)
	claim(t, s, root.ID, "w1")
	clerk := insertAgent(t, s, f.team, "clerk")
	child = mustStartChild(t, s, root, clerk, "c1")
	grandchild = mustStartChild(t, s, child, f.agent, "c2")
	return root, child, grandchild
}

// A message goes down the tree while a run has one running child: to the
// deepest delegate at work, or to the parent of delegates running side by
// side; with none running, to the root. No root, no steer. The cases run in
// order on one tree, each changing it for the next.
func TestAMessageGoesToTheRunDoingTheWork(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	root := createRun(t, s, f)
	claim(t, s, root.ID, "w1")
	clerk := insertAgent(t, s, f.team, "clerk")
	var child, sibling db.Run

	t.Run("no delegate: the root", func(t *testing.T) {
		if key := steerTree(t, s, root, "alone"); key != *root.Transcript {
			t.Errorf("the steer went to %q, want the root's %q", key, *root.Transcript)
		}
	})
	t.Run("the deepest running", func(t *testing.T) {
		child = mustStartChild(t, s, root, clerk, "c1")
		grandchild := mustStartChild(t, s, child, f.agent, "c2")
		if key := steerTree(t, s, root, "deep"); key != grandchild.ID.String() {
			t.Errorf("the steer went to %q, want the grandchild", key)
		}
		endRun(t, s, grandchild.ID, "succeeded")
	})
	t.Run("delegates side by side: their parent", func(t *testing.T) {
		sibling = mustStartChild(t, s, root, clerk, "c3")
		if key := steerTree(t, s, root, "siblings"); key != *root.Transcript {
			t.Errorf("the steer went to %q, want the root, their parent", key)
		}
	})
	t.Run("siblings below one delegate: that delegate", func(t *testing.T) {
		makeWaiting(t, s, sibling.ID)
		mustStartChild(t, s, child, f.agent, "c4")
		mustStartChild(t, s, child, f.agent, "c5")
		if key := steerTree(t, s, root, "below"); key != child.ID.String() {
			t.Errorf("the steer went to %q, want the delegate whose children run side by side", key)
		}
	})
	var four []db.Run
	t.Run("four at once: their parent", func(t *testing.T) {
		makeWaiting(t, s, child.ID)
		for i := range 4 {
			four = append(four, mustStartChild(t, s, root, clerk, fmt.Sprintf("q%d", i)))
		}
		if key := steerTree(t, s, root, "four"); key != *root.Transcript {
			t.Errorf("the steer went to %q, want the root", key)
		}
	})
	t.Run("one running beside waiting siblings: that one", func(t *testing.T) {
		for _, r := range four[1:] {
			makeWaiting(t, s, r.ID)
		}
		if key := steerTree(t, s, root, "one left"); key != four[0].ID.String() {
			t.Errorf("the steer went to %q, want the one still running beside those waiting", key)
		}
		// Waiting too, so the next case has none of the tree running.
		makeWaiting(t, s, four[0].ID)
	})
	t.Run("every delegate waiting: the root", func(t *testing.T) {
		makeWaiting(t, s, child.ID)
		if key := steerTree(t, s, root, "waiting"); key != *root.Transcript {
			t.Errorf("the steer went to %q, want the root", key)
		}
		if got := steersAt(t, s, *root.Transcript); !slices.Equal(got, []string{"alone", "siblings", "four", "waiting"}) {
			t.Errorf("the root holds %q", got)
		}
	})
	t.Run("no such root: no steer", func(t *testing.T) {
		_, err := s.SteerTree(t.Context(), db.SteerTreeParams{RootID: uuid.New(), Text: "nobody"})
		if !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("err = %v, want no row", err)
		}
	})
}

// Each unread steer comes with the run that reads it, which a side answer
// asks is busy: the root for its key, the session's; a delegate for its own;
// and the parent for one handed up when its delegate ended.
func TestAnUnreadSteerNamesTheRunThatReadsIt(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	root, child, grandchild := treeOf(t, s, "platform")
	addSteer(t, s, root.ID, "for the root")
	addSteer(t, s, child.ID, "for the clerk")
	addSteer(t, s, grandchild.ID, "handed up")
	endRun(t, s, grandchild.ID, "succeeded")

	owners := ownersOf(t, s, root.ID)
	want := map[string]uuid.UUID{"for the root": root.ID, "for the clerk": child.ID, "handed up": child.ID}
	if !maps.Equal(owners, want) {
		t.Errorf("owners = %v, want %v", owners, want)
	}

	// The clerk ends too: all of it is the root's to read.
	endRun(t, s, child.ID, "succeeded")
	if got := ownersOf(t, s, root.ID); !maps.Equal(got, map[string]uuid.UUID{
		"for the root": root.ID, "for the clerk": root.ID, "handed up": root.ID,
	}) {
		t.Errorf("after the clerk ended, owners = %v; want the root", got)
	}

	// A root from before shared transcripts is keyed by its own id.
	alone, _, _ := treeOf(t, s, "platform-old")
	if _, err := s.pool.Exec(t.Context(), `UPDATE runs SET transcript = NULL WHERE id = $1`, alone.ID); err != nil {
		t.Fatal(err)
	}
	addSteer(t, s, alone.ID, "for the old root")
	if got := ownersOf(t, s, alone.ID); got["for the old root"] != alone.ID {
		t.Errorf("owners = %v, want the old root", got)
	}
}

// ownersOf is each of a tree's unread steers' owners, by its text.
func ownersOf(t *testing.T, s *Store, root uuid.UUID) map[string]uuid.UUID {
	t.Helper()
	got, err := s.UnreadSteers(t.Context(), db.UnreadSteersParams{RootID: root})
	if err != nil {
		t.Fatalf("UnreadSteers: %v", err)
	}
	owners := map[string]uuid.UUID{}
	for _, st := range got {
		owners[st.Text] = st.Owner
	}
	return owners
}

// A delegate that finishes hands what it and the runs below it never read to
// its parent, oldest first; its own reap then has nothing left to move.
func TestADelegateThatFinishesHandsItsTreesSteersUp(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	root, child, grandchild := treeOf(t, s, "platform")
	addSteer(t, s, child.ID, "first")
	addSteer(t, s, grandchild.ID, "second")

	endRun(t, s, child.ID, "succeeded")
	if _, err := s.ReapChildren(t.Context(), db.ReapChildrenParams{ParentID: child.ID, Reason: "ended", IncludeWaiting: true}); err != nil {
		t.Fatalf("ReapChildren: %v", err)
	}

	if got := steersAt(t, s, *root.Transcript); !slices.Equal(got, []string{"first", "second"}) {
		t.Errorf("the root holds %q, want both in order", got)
	}
	for _, r := range []db.Run{child, grandchild} {
		if got := steersAt(t, s, r.ID.String()); len(got) != 0 {
			t.Errorf("ended run %s still holds %q", r.ID, got)
		}
	}
}

// A message steered to a grandchild after its parent finished, before the
// parent's reap, goes past the finished parent to the run still working.
func TestAReapAfterTheParentEndedHandsPastIt(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	root, child, grandchild := treeOf(t, s, "platform")
	endRun(t, s, child.ID, "succeeded")
	addSteer(t, s, grandchild.ID, "late")

	if _, err := s.ReapChildren(t.Context(), db.ReapChildrenParams{ParentID: child.ID, Reason: "ended", IncludeWaiting: true}); err != nil {
		t.Fatalf("ReapChildren: %v", err)
	}
	if got := steersAt(t, s, *root.Transcript); !slices.Equal(got, []string{"late"}) {
		t.Errorf("the root holds %q, want the late message", got)
	}
	if got := steersAt(t, s, child.ID.String()); len(got) != 0 {
		t.Errorf("the finished delegate holds %q", got)
	}
}

// A resumed root reaps what its worker left running, and reads what those
// delegates were sent.
func TestAReapHandsTheReapedSteersToTheRunCarryingOn(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	root, child, grandchild := treeOf(t, s, "platform")
	addSteer(t, s, grandchild.ID, "status?")

	if _, err := s.ReapChildren(t.Context(), db.ReapChildrenParams{ParentID: root.ID, Reason: "resumed"}); err != nil {
		t.Fatalf("ReapChildren: %v", err)
	}
	if got := steersAt(t, s, *root.Transcript); !slices.Equal(got, []string{"status?"}) {
		t.Errorf("the root holds %q, want the reaped delegate's message", got)
	}
	for _, r := range []db.Run{child, grandchild} {
		if got := steersAt(t, s, r.ID.String()); len(got) != 0 {
			t.Errorf("reaped run %s still holds %q", r.ID, got)
		}
	}
}

// A root that ends takes its delegates' unread steers before its leftovers
// are carried on, so a follow-up run answers them.
func TestARootThatEndsCarriesOnItsDelegatesSteers(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	root, _, grandchild := treeOf(t, s, "platform")
	addSteer(t, s, grandchild.ID, "and the refund?")

	followUp := endRun(t, s, root.ID, "succeeded")
	if followUp == uuid.Nil {
		t.Fatal("no follow-up run for the delegate's unread message")
	}
	if r := statusOf(t, s, followUp); !strings.Contains(r.Input, "and the refund?") {
		t.Errorf("the follow-up's input is %q, want the message", r.Input)
	}
	if got := steersAt(t, s, grandchild.ID.String()); len(got) != 0 {
		t.Errorf("the delegate still holds %q", got)
	}
}

// A root its worker ends as cancelled drops its tree's steers, its own
// too, and ends the messages behind them as read by it: the conversation's
// next run reads none of them and is credited with none.
func TestACancelledRootDropsItsTreesSteers(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	c := newConversation(t, s, "cancelled-tree")
	root := c.working(t, s, "m1")
	child := delegateOf(t, s, root, "billing")
	sent := c.says(t, s, "m2", "stop that")
	if err := s.MarkMessageAsks(t.Context(), sent); err != nil {
		t.Fatal(err)
	}
	if key := steerTree(t, s, root, "stop that"); key != child.String() {
		t.Fatalf("the steer went to %q, want the delegate", key)
	}
	addSteer(t, s, root.ID, "and this")

	if followUp := endChannelRun(t, s, root.ID, "cancelled", "", ""); followUp != uuid.Nil {
		t.Errorf("a cancelled run started follow-up %s", followUp)
	}
	for _, key := range []string{*root.Transcript, child.String()} {
		if got := steersAt(t, s, key); len(got) != 0 {
			t.Errorf("%s still holds %q", key, got)
		}
	}
	if by := readerOf(t, s, sent); by == nil || *by != root.ID {
		t.Errorf("the message is read by %v, want the cancelled root", by)
	}
	kinds := eventKinds(t, s, root.ID)
	if len(kinds) < 2 || kinds[len(kinds)-2] != "consumed" || kinds[len(kinds)-1] != "finished" {
		t.Errorf("the run's last events are %q, want consumed then finished", kinds)
	}
}

// A message sent after the cancel was asked for, before the worker ended the
// run, is not dropped with it: a follow-up run answers it, once the cancelled
// run has ended, and is credited with it. What came before the cancel is
// still dropped.
func TestAMessageSentAfterTheCancelStartsARunOfItsOwn(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	c := newConversation(t, s, "cancel-window")
	root := c.working(t, s, "m1")
	child := delegateOf(t, s, root, "billing")
	before := c.says(t, s, "m2", "stop that")
	if err := s.MarkMessageAsks(t.Context(), before); err != nil {
		t.Fatal(err)
	}
	steerTree(t, s, root, "stop that")
	if _, err := s.RequestRunCancel(t.Context(), root.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	// Apart on the database's clock: the first message well before the
	// cancel, the cancel before the second.
	backdateSteers(t, s, child.String(), sentBefore)
	backdateMessage(t, s, before, sentBefore)
	backdateCancel(t, s, root.ID, cancelledAgo)
	after := c.says(t, s, "m3", "do the summary instead")
	if err := s.MarkMessageAsks(t.Context(), after); err != nil {
		t.Fatal(err)
	}
	if key := steerTree(t, s, root, "do the summary instead"); key != child.String() {
		t.Fatalf("the steer went to %q, want the delegate still at work", key)
	}

	followUp := endChannelRun(t, s, root.ID, "cancelled", "", "")
	if followUp == uuid.Nil {
		t.Fatal("no run for the message sent after the cancel")
	}
	if r := statusOf(t, s, followUp); r.Input != "do the summary instead" {
		t.Errorf("the follow-up's input is %q, want only the later message", r.Input)
	}
	if by := readerOf(t, s, before); by == nil || *by != root.ID {
		t.Errorf("the earlier message is read by %v, want the cancelled root", by)
	}
	if by := readerOf(t, s, after); by == nil || *by != followUp {
		t.Errorf("the later message is read by %v, want the follow-up", by)
	}
	for _, key := range []string{*root.Transcript, child.String()} {
		if got := steersAt(t, s, key); len(got) != 0 {
			t.Errorf("%s still holds %q", key, got)
		}
	}
	if n := repliesOf(t, s, root.ID); n != 0 {
		t.Errorf("the cancelled run wrote %d replies, want none", n)
	}
}

// Outside a channel, what was sent after the cancel goes to a follow-up of
// the same kind, in the same transcript.
func TestAMessageSentAfterTheCancelCarriesOnOutsideAChannel(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	root, child, grandchild := treeOf(t, s, "platform")
	endRun(t, s, grandchild.ID, "succeeded")
	addSteer(t, s, child.ID, "before")
	if _, err := s.RequestRunCancel(t.Context(), root.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	backdateSteers(t, s, child.ID.String(), sentBefore)
	backdateCancel(t, s, root.ID, cancelledAgo)
	addSteer(t, s, child.ID, "after")

	followUp := endRun(t, s, root.ID, "cancelled")
	if followUp == uuid.Nil {
		t.Fatal("no run for the message sent after the cancel")
	}
	r := statusOf(t, s, followUp)
	if r.Input != "after" || r.ReplyToChannel || r.Transcript == nil || *r.Transcript != *root.Transcript {
		t.Errorf("the follow-up is %q (channel %v, transcript %s), want only the later message, in the same transcript",
			r.Input, r.ReplyToChannel, deref(r.Transcript))
	}
}

// A run asked to cancel reads no more steers, the root's or a delegate's,
// so what is sent while it stops waits for the run that answers it.
func TestARunAskedToCancelTakesNoMoreSteers(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	root, child, _ := treeOf(t, s, "platform")
	addSteer(t, s, root.ID, "first")
	addSteer(t, s, root.ID, "second")
	if got := takeSteers(t, s, *root.Transcript, root.ID); !slices.Equal(got, []string{"first", "second"}) {
		t.Fatalf("took %q, want both in order", got)
	}

	if _, err := s.RequestRunCancel(t.Context(), root.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	addSteer(t, s, root.ID, "while it stops")
	addSteer(t, s, child.ID, "to the delegate")
	if got := takeSteers(t, s, *root.Transcript, root.ID); len(got) != 0 {
		t.Errorf("the root took %q after the cancel", got)
	}
	if got := takeSteers(t, s, child.ID.String(), child.ID); len(got) != 0 {
		t.Errorf("the delegate took %q after its root's cancel", got)
	}
	if got := steersAt(t, s, child.ID.String()); !slices.Equal(got, []string{"to the delegate"}) {
		t.Errorf("the delegate holds %q, want the message kept", got)
	}
}

// A delegate can be cancelled by itself: the take refuses for any run with a
// flagged run anywhere above it, and still takes for one with none.
func TestARunUnderAFlaggedAncestorTakesNoSteers(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	root, child, grandchild := treeOf(t, s, "platform")
	addSteer(t, s, grandchild.ID, "first")
	if got := takeSteers(t, s, grandchild.ID.String(), grandchild.ID); !slices.Equal(got, []string{"first"}) {
		t.Fatalf("with nothing flagged the grandchild took %q", got)
	}

	flagCancel(t, s, child.ID)
	addSteer(t, s, grandchild.ID, "under a flagged delegate")
	addSteer(t, s, child.ID, "to the flagged delegate")
	if got := takeSteers(t, s, grandchild.ID.String(), grandchild.ID); len(got) != 0 {
		t.Errorf("the grandchild of a flagged delegate took %q", got)
	}
	if got := takeSteers(t, s, child.ID.String(), child.ID); len(got) != 0 {
		t.Errorf("the flagged delegate took %q", got)
	}
	addSteer(t, s, root.ID, "to the root")
	if got := takeSteers(t, s, *root.Transcript, root.ID); !slices.Equal(got, []string{"to the root"}) {
		t.Errorf("the root, not flagged, took %q", got)
	}
	if got := steersAt(t, s, grandchild.ID.String()); !slices.Equal(got, []string{"under a flagged delegate"}) {
		t.Errorf("the grandchild holds %q, want the message kept", got)
	}

	// Two levels up: only the root flagged refuses the grandchild too.
	other, middle, deepest := treeOf(t, s, "elsewhere")
	flagCancel(t, s, other.ID)
	addSteer(t, s, deepest.ID, "two levels down")
	addSteer(t, s, other.ID, "the root's own")
	if got := takeSteers(t, s, deepest.ID.String(), deepest.ID); len(got) != 0 {
		t.Errorf("the grandchild of a flagged root took %q", got)
	}
	if got := takeSteers(t, s, middle.ID.String(), middle.ID); len(got) != 0 {
		t.Errorf("the delegate of a flagged root took %q", got)
	}
	if got := takeSteers(t, s, *other.Transcript, other.ID); len(got) != 0 {
		t.Errorf("the flagged root took %q", got)
	}
	if got := steersAt(t, s, *other.Transcript); !slices.Equal(got, []string{"the root's own"}) {
		t.Errorf("the flagged root holds %q, want its own unread", got)
	}
	if got := steersAt(t, s, deepest.ID.String()); !slices.Equal(got, []string{"two levels down"}) {
		t.Errorf("the grandchild holds %q, want its message kept", got)
	}
}

// A side answer never takes up what is sent to a tree whose root was asked
// to cancel: the run after it answers that, and a side answer would answer
// it twice. Neither read nor marked.
func TestASideAnswerLeavesAFlaggedTreesSteers(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	root, child, _ := treeOf(t, s, "platform")
	addSteer(t, s, child.ID, "status?")
	got, err := s.UnreadSteers(t.Context(), db.UnreadSteersParams{RootID: root.ID})
	if err != nil || len(got) != 1 {
		t.Fatalf("UnreadSteers before the cancel = %+v, %v; want the message", got, err)
	}
	ids := []int64{got[0].ID}

	if _, err := s.RequestRunCancel(t.Context(), root.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if again, err := s.UnreadSteers(t.Context(), db.UnreadSteersParams{RootID: root.ID}); err != nil || len(again) != 0 {
		t.Errorf("UnreadSteers after the cancel = %+v, %v; want none", again, err)
	}
	if n, err := s.AnnotateSteers(t.Context(), db.AnnotateSteersParams{RootID: root.ID, Ids: ids, Suffix: " [answered]"}); err != nil || n != 0 {
		t.Errorf("AnnotateSteers after the cancel = %d, %v; want none marked", n, err)
	}
	if held := steersAt(t, s, child.ID.String()); !slices.Equal(held, []string{"status?"}) {
		t.Errorf("the delegate holds %q, want it unmarked", held)
	}
}

// Side answers stop only for a root asked to cancel. A delegate cancelled by
// itself leaves its tree's other messages to them: the root still answers
// beside its call.
func TestASideAnswerStillReadsATreeWithOnlyADelegateFlagged(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	root, child, grandchild := treeOf(t, s, "platform")
	addSteer(t, s, grandchild.ID, "status?")
	flagCancel(t, s, child.ID)

	got, err := s.UnreadSteers(t.Context(), db.UnreadSteersParams{RootID: root.ID})
	if err != nil {
		t.Fatalf("UnreadSteers: %v", err)
	}
	if len(got) != 1 || got[0].Text != "status?" {
		t.Fatalf("UnreadSteers = %+v; want the message", got)
	}
	if n, err := s.AnnotateSteers(t.Context(), db.AnnotateSteersParams{
		RootID: root.ID, Ids: []int64{got[0].ID}, Suffix: " [answered]",
	}); err != nil || n != 1 {
		t.Errorf("AnnotateSteers = %d, %v; want it marked", n, err)
	}
	if held := steersAt(t, s, grandchild.ID.String()); !slices.Equal(held, []string{"status? [answered]"}) {
		t.Errorf("the grandchild holds %q, want it marked answered", held)
	}
}

// A run flagged, then parked or taken over, then cancelled at once has no
// worker left to end it, so nothing carries on: what came after the first
// flag is dropped with the rest, and the next run reads none of it.
func TestARootCancelledAgainLeavesNothingForTheNextRun(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	c := newConversation(t, s, "cancelled-twice")
	root := c.working(t, s, "m1")
	child := delegateOf(t, s, root, "billing")
	if _, err := s.RequestRunCancel(t.Context(), root.ID); err != nil {
		t.Fatalf("flag: %v", err)
	}
	backdateCancel(t, s, root.ID, cancelledAgo)
	sent := c.says(t, s, "m2", "and this")
	if err := s.MarkMessageAsks(t.Context(), sent); err != nil {
		t.Fatal(err)
	}
	steerTree(t, s, root, "and this")
	age(t, s, root.ID, "heartbeat_at", 3600)
	if _, err := s.TakeOverStaleRuns(t.Context(), 60); err != nil {
		t.Fatalf("TakeOverStaleRuns: %v", err)
	}

	if got, err := s.RequestRunCancel(t.Context(), root.ID); err != nil || got.Status != "cancelled" {
		t.Fatalf("cancel = %s, %v", got.Status, err)
	}
	for _, key := range []string{*root.Transcript, child.String()} {
		if got := steersAt(t, s, key); len(got) != 0 {
			t.Errorf("%s still holds %q", key, got)
		}
	}
	if by := readerOf(t, s, sent); by == nil || *by != root.ID {
		t.Errorf("the message is read by %v, want the cancelled root", by)
	}
}

// A queued tree cancelled at once drops its steers as a cancelled root does;
// a running one, only flagged, hands nothing until its worker ends it.
func TestACancelledQueuedTreeDropsItsSteers(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	root, child, _ := treeOf(t, s, "platform")
	addSteer(t, s, child.ID, "stop that")

	if _, err := s.RequestRunCancel(t.Context(), root.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if got := steersAt(t, s, child.ID.String()); !slices.Equal(got, []string{"stop that"}) {
		t.Errorf("a flagged run's delegate holds %q; its worker settles it as it ends", got)
	}

	age(t, s, root.ID, "heartbeat_at", 3600)
	if _, err := s.TakeOverStaleRuns(t.Context(), 60); err != nil {
		t.Fatalf("TakeOverStaleRuns: %v", err)
	}
	if got, err := s.RequestRunCancel(t.Context(), root.ID); err != nil || got.Status != "cancelled" {
		t.Fatalf("cancel = %s, %v", got.Status, err)
	}
	for _, key := range []string{*root.Transcript, child.ID.String()} {
		if got := steersAt(t, s, key); len(got) != 0 {
			t.Errorf("%s still holds %q", key, got)
		}
	}
}

// A delegate cancelled on its own hands what it was sent to its parent.
func TestACancelledDelegateHandsItsSteersToItsParent(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	root, child, grandchild := treeOf(t, s, "platform")
	endRun(t, s, grandchild.ID, "succeeded")
	makeWaiting(t, s, child.ID)
	addSteer(t, s, child.ID, "not that one")

	if got, err := s.RequestRunCancel(t.Context(), child.ID); err != nil || got.Status != "cancelled" {
		t.Fatalf("cancel = %s, %v", got.Status, err)
	}
	if got := steersAt(t, s, *root.Transcript); !slices.Equal(got, []string{"not that one"}) {
		t.Errorf("the root holds %q, want the delegate's message", got)
	}
}

// A reap hands up only what the reaped runs were sent: a waiting child it
// leaves keeps its own, and a reap of nothing moves nothing.
func TestAReapHandsUpOnlyTheReapedRunsSteers(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	root, child, grandchild := treeOf(t, s, "platform")
	waiting := mustStartChild(t, s, root, *child.AgentID, "c9")
	makeWaiting(t, s, waiting.ID)
	addSteer(t, s, waiting.ID, "held")
	addSteer(t, s, grandchild.ID, "reaped")

	reaped, err := s.ReapChildren(t.Context(), db.ReapChildrenParams{ParentID: root.ID, Reason: "resumed"})
	if err != nil {
		t.Fatalf("ReapChildren: %v", err)
	}
	if got, want := sortedIDs(reaped...), sortedIDs(child.ID, grandchild.ID); !slices.Equal(got, want) {
		t.Fatalf("reaped %v, want the running child and its child", got)
	}
	if again, err := s.ReapChildren(t.Context(), db.ReapChildrenParams{ParentID: root.ID, Reason: "resumed"}); err != nil || len(again) != 0 {
		t.Fatalf("a second reap = %v, %v; want nothing", again, err)
	}
	if got := statusOf(t, s, waiting.ID).Status; got != "waiting" {
		t.Errorf("the waiting child is %s, want still waiting", got)
	}
	if got := steersAt(t, s, *root.Transcript); !slices.Equal(got, []string{"reaped"}) {
		t.Errorf("the root holds %q, want only the reaped run's", got)
	}
	if got := steersAt(t, s, waiting.ID.String()); !slices.Equal(got, []string{"held"}) {
		t.Errorf("the waiting child holds %q, want its own", got)
	}
}

// The steers beside a root are the whole tree's: a side answer marks one
// wherever it was steered, and unmarks it after its delegate ended and
// handed it up.
func TestUnreadSteersAreTheWholeTrees(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	root, child, grandchild := treeOf(t, s, "platform")
	other, _, _ := treeOf(t, s, "elsewhere")
	addSteer(t, s, root.ID, "first")
	addSteer(t, s, grandchild.ID, "second")
	addSteer(t, s, other.ID, "not yours")

	got, err := s.UnreadSteers(t.Context(), db.UnreadSteersParams{RootID: root.ID})
	if err != nil || len(got) != 2 || got[0].Text != "first" || got[1].Text != "second" {
		t.Fatalf("UnreadSteers = %+v, %v; want the tree's two", got, err)
	}
	ids := []int64{got[0].ID, got[1].ID}
	const suffix = " [answered]"
	if n, err := s.AnnotateSteers(t.Context(), db.AnnotateSteersParams{RootID: root.ID, Ids: ids, Suffix: suffix}); err != nil || n != 2 {
		t.Fatalf("AnnotateSteers = %d, %v", n, err)
	}

	// The grandchild ends first: its message now waits on the delegate.
	endRun(t, s, grandchild.ID, "succeeded")
	if n, err := s.UnannotateSteers(t.Context(), db.UnannotateSteersParams{RootID: root.ID, Ids: ids, Suffix: suffix}); err != nil || n != 2 {
		t.Errorf("UnannotateSteers after the grandchild ended = %d, %v; want both", n, err)
	}
	if got := steersAt(t, s, *root.Transcript); !slices.Equal(got, []string{"first"}) {
		t.Errorf("the root holds %q, unmarked", got)
	}
	if got := steersAt(t, s, child.ID.String()); !slices.Equal(got, []string{"second"}) {
		t.Errorf("the delegate holds %q, unmarked", got)
	}
}
