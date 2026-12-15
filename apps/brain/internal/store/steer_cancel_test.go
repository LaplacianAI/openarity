package store

import (
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// A run's steer key is its transcript, or its own id for a run with none.
// That it is the loop's key too is tested beside transcriptOf
// (internal/runtime).
func TestARunsSteerKeyIsItsTranscriptOrItsID(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	root, child, _ := treeOf(t, s, "platform")
	if root.Transcript == nil || child.Transcript != nil {
		t.Fatalf("the fixture's root has transcript %v and its delegate %v; want only the root's",
			root.Transcript, child.Transcript)
	}
	for _, tc := range []struct {
		name string
		run  db.Run
		want string
	}{
		{"a root", root, *root.Transcript},
		{"a delegate", child, child.ID.String()},
	} {
		var got string
		if err := s.pool.QueryRow(t.Context(), `SELECT run_steer_key(transcript, id) FROM runs WHERE id = $1`,
			tc.run.ID).Scan(&got); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got != tc.want {
			t.Errorf("%s's steer key is %q, want %q", tc.name, got, tc.want)
		}
	}
}

// A take and a cancel at the same moment: the take is one statement, so it
// sees the cancel or does not. The steer is then taken, or kept for the run
// that answers after the cancel, never deleted without being returned.
func TestATakeBesideACancelNeverLosesTheSteer(t *testing.T) {
	t.Parallel()
	s := queryStore(t)

	// A cancel asked for but not yet committed is not seen: the take wins.
	root, child, _ := treeOf(t, s, "in-flight")
	addSteer(t, s, child.ID, "status?")
	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := db.New(tx).RequestRunCancel(t.Context(), root.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if got := takeSteers(t, s, child.ID.String(), child.ID); !slices.Equal(got, []string{"status?"}) {
		t.Errorf("beside an uncommitted cancel the delegate took %q, want the steer", got)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}

	// A cancel committed first is seen: nothing is taken, the steer is kept.
	root, child, _ = treeOf(t, s, "cancelled-first")
	addSteer(t, s, child.ID, "status?")
	if _, err := s.RequestRunCancel(t.Context(), root.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if got := takeSteers(t, s, child.ID.String(), child.ID); len(got) != 0 {
		t.Errorf("after a committed cancel the delegate took %q, want none", got)
	}
	if got := steersAt(t, s, child.ID.String()); !slices.Equal(got, []string{"status?"}) {
		t.Errorf("after a committed cancel the delegate holds %q, want the steer kept", got)
	}

	// At once, many times over: whichever comes first, the steer is taken
	// or kept, never both and never neither.
	const rounds = 50
	var taken, kept int
	for i := range rounds {
		root, child, _ := treeOf(t, s, fmt.Sprintf("race-%d", i))
		addSteer(t, s, child.ID, "status?")
		var (
			wg   sync.WaitGroup
			got  []string
			terr error
		)
		start := make(chan struct{})
		wg.Go(func() {
			<-start
			// Later each round, so the take lands before, inside and after
			// the cancel's transaction across the rounds.
			time.Sleep(time.Duration(i%25) * 400 * time.Microsecond)
			got, terr = s.TakeSteersUnlessCancelled(t.Context(),
				db.TakeSteersUnlessCancelledParams{Session: child.ID.String(), RunID: child.ID})
		})
		close(start)
		if _, err := s.RequestRunCancel(t.Context(), root.ID); err != nil {
			t.Fatalf("round %d: cancel: %v", i, err)
		}
		wg.Wait()
		if terr != nil {
			t.Fatalf("round %d: take: %v", i, terr)
		}
		held := steersAt(t, s, child.ID.String())
		switch {
		case slices.Equal(got, []string{"status?"}) && len(held) == 0:
			taken++
		case len(got) == 0 && slices.Equal(held, []string{"status?"}):
			kept++
		default:
			t.Fatalf("round %d: took %q and kept %q; want the steer once", i, got, held)
		}
	}
	if taken+kept != rounds {
		t.Errorf("%d taken and %d kept over %d rounds", taken, kept, rounds)
	}
	t.Logf("%d taken, %d kept", taken, kept)
}

// A cancel between a side answer's marks and its sending: the cancel only
// flags a running root, so what was marked still waits for the run after it,
// and the marks must come off for that run to read the message as sent.
// UnannotateSteers has no cancel guard for this. A message the loop took
// meanwhile, or the cancelled tree dropped when it ended, is no row to undo.
func TestASideAnswerUnmarksAfterACancel(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	const suffix = " [answered]"
	mark := func(t *testing.T, root db.Run) []int64 {
		t.Helper()
		got, err := s.UnreadSteers(t.Context(), db.UnreadSteersParams{RootID: root.ID})
		if err != nil {
			t.Fatalf("UnreadSteers: %v", err)
		}
		ids := make([]int64, len(got))
		for i, st := range got {
			ids[i] = st.ID
		}
		if n, err := s.AnnotateSteers(t.Context(), db.AnnotateSteersParams{RootID: root.ID, Ids: ids, Suffix: suffix}); err != nil || n != int64(len(ids)) {
			t.Fatalf("AnnotateSteers = %d, %v; want %d", n, err, len(ids))
		}
		return ids
	}
	unmark := func(t *testing.T, root db.Run, ids []int64) int64 {
		t.Helper()
		n, err := s.UnannotateSteers(t.Context(), db.UnannotateSteersParams{RootID: root.ID, Ids: ids, Suffix: suffix})
		if err != nil {
			t.Fatalf("UnannotateSteers: %v", err)
		}
		return n
	}

	t.Run("flagged, still running", func(t *testing.T) {
		root, child, _ := treeOf(t, s, "flagged")
		addSteer(t, s, root.ID, "first")
		addSteer(t, s, child.ID, "second")
		ids := mark(t, root)
		if _, err := s.RequestRunCancel(t.Context(), root.ID); err != nil {
			t.Fatalf("cancel: %v", err)
		}
		if n := unmark(t, root, ids); n != 2 {
			t.Errorf("unmarked %d after the cancel, want both", n)
		}
		if got := steersAt(t, s, *root.Transcript); !slices.Equal(got, []string{"first"}) {
			t.Errorf("the root holds %q, want it unmarked", got)
		}
		if got := steersAt(t, s, child.ID.String()); !slices.Equal(got, []string{"second"}) {
			t.Errorf("the delegate holds %q, want it unmarked", got)
		}
	})

	t.Run("one taken by the loop", func(t *testing.T) {
		root, child, _ := treeOf(t, s, "taken")
		addSteer(t, s, root.ID, "first")
		addSteer(t, s, child.ID, "second")
		ids := mark(t, root)
		if got := takeSteers(t, s, child.ID.String(), child.ID); len(got) != 1 {
			t.Fatalf("the delegate took %q, want its one", got)
		}
		if _, err := s.RequestRunCancel(t.Context(), root.ID); err != nil {
			t.Fatalf("cancel: %v", err)
		}
		if n := unmark(t, root, ids); n != 1 {
			t.Errorf("unmarked %d, want only the one not taken", n)
		}
		if got := steersAt(t, s, *root.Transcript); !slices.Equal(got, []string{"first"}) {
			t.Errorf("the root holds %q, want it unmarked", got)
		}
	})

	t.Run("handed up by a cancelled delegate", func(t *testing.T) {
		root, child, _ := treeOf(t, s, "handed")
		addSteer(t, s, child.ID, "second")
		ids := mark(t, root)
		if _, err := s.RequestRunCancel(t.Context(), root.ID); err != nil {
			t.Fatalf("cancel: %v", err)
		}
		endRun(t, s, child.ID, "cancelled")
		if n := unmark(t, root, ids); n != 1 {
			t.Errorf("unmarked %d after the hand-up, want the one", n)
		}
		if got := steersAt(t, s, *root.Transcript); !slices.Equal(got, []string{"second"}) {
			t.Errorf("the root holds %q, want the delegate's, unmarked", got)
		}
	})

	t.Run("dropped with the ended tree", func(t *testing.T) {
		root, child, _ := treeOf(t, s, "dropped")
		addSteer(t, s, child.ID, "second")
		ids := mark(t, root)
		backdateSteers(t, s, child.ID.String(), sentBefore)
		if _, err := s.RequestRunCancel(t.Context(), root.ID); err != nil {
			t.Fatalf("cancel: %v", err)
		}
		endRun(t, s, child.ID, "cancelled")
		endRun(t, s, root.ID, "cancelled")
		if got := steersAt(t, s, *root.Transcript); len(got) != 0 {
			t.Fatalf("the ended root holds %q, want its tree's dropped", got)
		}
		if n := unmark(t, root, ids); n != 0 {
			t.Errorf("unmarked %d from a dropped tree, want none", n)
		}
	})
}
