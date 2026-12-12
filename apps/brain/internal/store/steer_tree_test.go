package store

import (
	"errors"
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

// A message goes to the deepest running run of the tree, the newest of
// those at one depth; with none running, to the root. No root, no steer.
func TestAMessageGoesToTheDeepestRunningRun(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	root := createRun(t, s, f)
	claim(t, s, root.ID, "w1")
	if key := steerTree(t, s, root, "alone"); key != *root.Transcript {
		t.Errorf("with no delegate the steer went to %q, want the root's %q", key, *root.Transcript)
	}

	clerk := insertAgent(t, s, f.team, "clerk")
	child := mustStartChild(t, s, root, clerk, "c1")
	grandchild := mustStartChild(t, s, child, f.agent, "c2")
	if key := steerTree(t, s, root, "deep"); key != grandchild.ID.String() {
		t.Errorf("the steer went to %q, want the grandchild", key)
	}

	endRun(t, s, grandchild.ID, "succeeded")
	sibling := mustStartChild(t, s, root, clerk, "c3")
	if key := steerTree(t, s, root, "newest"); key != sibling.ID.String() {
		t.Errorf("the steer went to %q, want the newest delegate at the deepest depth", key)
	}

	for _, id := range []uuid.UUID{child.ID, sibling.ID} {
		if _, err := s.pool.Exec(t.Context(), `UPDATE runs SET status = 'waiting', worker = NULL, heartbeat_at = NULL,
			waiting_since = now() WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
	if key := steerTree(t, s, root, "waiting"); key != *root.Transcript {
		t.Errorf("with every delegate waiting the steer went to %q, want the root", key)
	}

	_, err := s.SteerTree(t.Context(), db.SteerTreeParams{RootID: uuid.New(), Text: "nobody"})
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("steering no tree: err = %v, want no row", err)
	}
	if got := steersAt(t, s, *root.Transcript); !slices.Equal(got, []string{"alone", "waiting"}) {
		t.Errorf("the root holds %q", got)
	}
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
	var by *uuid.UUID
	if err := s.pool.QueryRow(t.Context(), `SELECT consumed_by FROM messages WHERE id = $1`, sent).Scan(&by); err != nil {
		t.Fatal(err)
	}
	if by == nil || *by != root.ID {
		t.Errorf("the message is read by %v, want the cancelled root", by)
	}
	var kinds []string
	rows, err := s.pool.Query(t.Context(), `SELECT kind FROM run_events WHERE run_id = $1 ORDER BY seq`, root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if kinds, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		t.Fatal(err)
	}
	if len(kinds) < 2 || kinds[len(kinds)-2] != "consumed" || kinds[len(kinds)-1] != "finished" {
		t.Errorf("the run's last events are %q, want consumed then finished", kinds)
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
	if _, err := s.pool.Exec(t.Context(), `UPDATE runs SET status = 'waiting', worker = NULL, heartbeat_at = NULL,
		waiting_since = now() WHERE id = $1`, child.ID); err != nil {
		t.Fatal(err)
	}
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
	if _, err := s.pool.Exec(t.Context(), `UPDATE runs SET status = 'waiting', worker = NULL, heartbeat_at = NULL,
		waiting_since = now() WHERE id = $1`, waiting.ID); err != nil {
		t.Fatal(err)
	}
	addSteer(t, s, waiting.ID, "held")
	addSteer(t, s, grandchild.ID, "reaped")

	for range 2 {
		if _, err := s.ReapChildren(t.Context(), db.ReapChildrenParams{ParentID: root.ID, Reason: "resumed"}); err != nil {
			t.Fatalf("ReapChildren: %v", err)
		}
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
