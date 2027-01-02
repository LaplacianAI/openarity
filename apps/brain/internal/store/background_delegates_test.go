package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/storetest"
)

// validateBackgroundDelegates is
// 20261231091100_validate_background_delegates.sql; the migration before
// background delegates is oneWriterPerTranscript.
const validateBackgroundDelegates = 20261231091100

// backgroundChild starts a background delegate under parent, held by w1.
func backgroundChild(t *testing.T, s *Store, parent db.Run, agentID uuid.UUID, call string) db.Run {
	t.Helper()

	c, full, busy, err := s.StartBackgroundChild(t.Context(), db.StartChildRunParams{
		ID: uuid.New(), ParentID: parent.ID, AgentID: agentID, TeamID: parent.TeamID,
		ParentToolCall: call, Input: "reconcile last month", Worker: "w1", TokenBudget: 1_000_000,
	}, parent.RootRunID, maxTreeRunsForTests, maxTreeRunsForTests)
	if err != nil || full || busy {
		t.Fatalf("StartBackgroundChild: full %v, busy %v, %v", full, busy, err)
	}
	return c
}

// maxTreeRunsForTests is a tree limit no test here reaches.
const maxTreeRunsForTests = 50

// parentWithAgent is a claimed root held by w1, and an agent to delegate to.
func parentWithAgent(t *testing.T, s *Store) (db.Run, uuid.UUID) {
	t.Helper()

	f := newRunFixture(t, s, "platform-"+uuid.NewString()[:8])
	root := createRun(t, s, f)
	claim(t, s, root.ID, "w1")
	return statusOf(t, s, root.ID), insertAgent(t, s, f.team, "clerk")
}

func parkForDelegates(t *testing.T, s *Store, id uuid.UUID) int64 {
	t.Helper()

	n, err := parkLocked(t.Context(), s, db.ParkForDelegatesParams{ID: id, Worker: "w1", Said: ptr("I'll wait for the clerk.")})
	if err != nil {
		t.Fatalf("ParkForDelegatesLocked: %v", err)
	}
	return n
}

// parkLocked parks as the runtime does, in a transaction of its own.
func parkLocked(ctx context.Context, s *Store, arg db.ParkForDelegatesParams) (n int64, err error) {
	err = s.InTx(ctx, func(q *db.Queries) error {
		n, err = q.ParkForDelegatesLocked(ctx, arg)
		return err
	})
	return n, err
}

// A delegate is in the background only when started so, and says so on its
// row; one started as before is not.
func TestABackgroundDelegateSaysSoAndOthersDoNot(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	root, clerk := parentWithAgent(t, s)
	bg := backgroundChild(t, s, root, clerk, "c1")
	fg := mustStartChild(t, s, root, clerk, "c2")

	if told := statusOf(t, s, bg.ID).ToldAt; !bg.Background || told != nil {
		t.Errorf("background child: background %v, told_at %v; want true and untold", bg.Background, told)
	}
	if fg.Background {
		t.Error("a delegate started as before is in the background")
	}
}

// A background delegate counts against its tree as any delegate does: a full
// tree starts none, and writes nothing. An agent of another team is not
// there to start.
func TestABackgroundDelegateIsRefusedAsAnyDelegateIs(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	root, clerk := parentWithAgent(t, s)
	_, outsider := parentWithAgent(t, s)
	start := func(agent uuid.UUID, most int64) (bool, error) {
		t.Helper()
		_, full, err := s.StartChild(t.Context(), db.StartChildRunParams{
			ID: uuid.New(), ParentID: root.ID, AgentID: agent, TeamID: root.TeamID,
			ParentToolCall: "c1", Input: "reconcile last month", Worker: "w1", TokenBudget: 1_000_000,
			Background: true,
		}, root.RootRunID, most)
		return full, err
	}
	children := func() int {
		t.Helper()
		return scalar[int](t, s, `SELECT count(*) FROM runs WHERE parent_run_id = $1`, root.ID)
	}

	if full, err := start(clerk, 1); err != nil || !full {
		t.Errorf("a tree of one at a limit of one: full %v, %v; want full", full, err)
	}
	if _, err := start(outsider, maxTreeRunsForTests); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("an agent of another team: %v, want no row", err)
	}
	if n := children(); n != 0 {
		t.Errorf("%d children written by refused starts, want none", n)
	}
}

// Only a delegate can be in the background, and only one in the background is
// ever told.
func TestOnlyABackgroundDelegateIsBackgroundOrTold(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	root, clerk := parentWithAgent(t, s)
	fg := mustStartChild(t, s, root, clerk, "c1")

	for _, c := range []struct {
		name, sql string
		id        uuid.UUID
		check     string
	}{
		{"a root in the background", `UPDATE runs SET background = true WHERE id = $1`, root.ID, "runs_background_is_a_delegate"},
		{"a delegate told that is not in the background", `UPDATE runs SET told_at = now() WHERE id = $1`, fg.ID, "runs_told_only_background"},
	} {
		_, err := s.pool.Exec(t.Context(), c.sql, c.id)
		if got := constraintName(err); got != c.check {
			t.Errorf("%s: refused by %q (%v), want %q", c.name, got, err, c.check)
		}
	}
}

// A run's finished background delegates' reports are taken in the order they
// finished, each marked told and taken once; a running one, a delegate that
// is not in the background, another run's, and one told already are not.
func TestUntoldReportsAreTakenOnceInTheOrderTheyFinished(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	root, clerk := parentWithAgent(t, s)
	first := backgroundChild(t, s, root, clerk, "c1")
	second := backgroundChild(t, s, root, clerk, "c2")
	running := backgroundChild(t, s, root, clerk, "c3")
	told := backgroundChild(t, s, root, clerk, "c4")
	fg := mustStartChild(t, s, root, clerk, "c5")
	other, otherClerk := parentWithAgent(t, s)
	elsewhere := backgroundChild(t, s, other, otherClerk, "c1")

	// second is inserted after first but finishes before it.
	finishAs(t, s, second.ID, "succeeded")
	age(t, s, second.ID, "finished_at", 30)
	finishAs(t, s, first.ID, "cancelled")
	finishAs(t, s, told.ID, "succeeded")
	exec(t, s, `UPDATE runs SET told_at = now() WHERE id = $1`, told.ID)
	finishAs(t, s, fg.ID, "succeeded")
	finishAs(t, s, elsewhere.ID, "succeeded")

	got, err := s.TakeUntoldReports(t.Context(), root.ID)
	if err != nil {
		t.Fatalf("TakeUntoldReports: %v", err)
	}
	var ids []uuid.UUID
	for _, r := range got {
		ids = append(ids, r.ID)
		if r.ToldAt.IsZero() {
			t.Errorf("report of %s came back untold", r.ID)
		}
	}
	if want := []uuid.UUID{second.ID, first.ID}; !slices.Equal(ids, want) {
		t.Errorf("took %v, want %v: the finished background reports, first finished first", ids, want)
	}
	if again, err := s.TakeUntoldReports(t.Context(), root.ID); err != nil || len(again) != 0 {
		t.Errorf("a second take got %d reports (%v), want none", len(again), err)
	}
	if statusOf(t, s, running.ID).ToldAt != nil || statusOf(t, s, elsewhere.ID).ToldAt != nil {
		t.Error("a running report, or another run's, was marked told")
	}
}

// Reports that finished at the same moment come in the order of their ids,
// so a take is the same every time.
func TestReportsFinishedTogetherAreTakenByID(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	root, clerk := parentWithAgent(t, s)
	// Eight, so a take in any other order passes 1 time in 8! (40,320).
	const tied = 8
	var want []uuid.UUID
	for i := range tied {
		c := backgroundChild(t, s, root, clerk, fmt.Sprintf("c%d", i))
		finishAs(t, s, c.ID, "succeeded")
		want = append(want, c.ID)
	}
	exec(t, s, `UPDATE runs SET finished_at = '2026-12-01T10:00:00Z' WHERE parent_run_id = $1`, root.ID)
	slices.SortFunc(want, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })

	got, err := s.TakeUntoldReports(t.Context(), root.ID)
	if err != nil {
		t.Fatalf("TakeUntoldReports: %v", err)
	}
	var ids []uuid.UUID
	for _, r := range got {
		ids = append(ids, r.ID)
	}
	if !slices.Equal(ids, want) {
		t.Errorf("took %v, want %v: by id when they finished together", ids, want)
	}
}

// Takes at once share the reports between them: each report is taken by
// exactly one.
func TestTakesAtOnceTakeEachReportOnce(t *testing.T) {
	t.Parallel()

	const (
		reports = 6
		takes   = 4
	)
	s := queryStore(t)
	root, clerk := parentWithAgent(t, s)
	for i := range reports {
		c := backgroundChild(t, s, root, clerk, fmt.Sprintf("c%d", i))
		finishAs(t, s, c.ID, "succeeded")
	}

	var (
		mu    sync.Mutex
		taken = map[uuid.UUID]int{}
		start sync.WaitGroup
		done  sync.WaitGroup
	)
	start.Add(1)
	for range takes {
		done.Add(1)
		go func() {
			defer done.Done()
			start.Wait()
			got, err := s.TakeUntoldReports(t.Context(), root.ID)
			if err != nil {
				t.Errorf("TakeUntoldReports: %v", err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, r := range got {
				taken[r.ID]++
			}
		}()
	}
	start.Done()
	done.Wait()

	if len(taken) != reports {
		t.Errorf("%d reports taken, want all %d", len(taken), reports)
	}
	for id, n := range taken {
		if n != 1 {
			t.Errorf("report of %s taken %d times, want once", id, n)
		}
	}
}

// RunAwaits says whether a background delegate is at work, and whether one
// has a report untold, and neither makes the run await as before.
func TestRunAwaitsSaysWhatItsBackgroundDelegatesAreDoing(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	root, clerk := parentWithAgent(t, s)
	awaits := func() db.RunAwaitsRow {
		t.Helper()
		w, err := s.RunAwaits(t.Context(), root.ID)
		if err != nil {
			t.Fatalf("RunAwaits: %v", err)
		}
		return w
	}

	if w := awaits(); w.Delegates || w.Reported {
		t.Errorf("no delegate: %+v, want neither", w)
	}
	fg := mustStartChild(t, s, root, clerk, "c0")
	if w := awaits(); w.Delegates {
		t.Errorf("a delegate not in the background counts as one: %+v", w)
	}
	finishAs(t, s, fg.ID, "succeeded")
	bg := backgroundChild(t, s, root, clerk, "c1")
	if w := awaits(); !w.Delegates || w.Reported || w.Awaits {
		t.Errorf("one at work: %+v, want delegates only", w)
	}
	finishAs(t, s, bg.ID, "succeeded")
	if w := awaits(); w.Delegates || !w.Reported || w.Awaits {
		t.Errorf("one finished, untold: %+v, want reported only", w)
	}
	if _, err := s.TakeUntoldReports(t.Context(), root.ID); err != nil {
		t.Fatal(err)
	}
	if w := awaits(); w.Delegates || w.Reported {
		t.Errorf("its report told: %+v, want neither", w)
	}
}

// A run parks for its background delegates only with one at work and no
// report untold, and only when its worker holds it.
func TestARunParksForItsDelegatesOnlyWhenItHasNothingToRead(t *testing.T) {
	t.Parallel()

	t.Run("one at work", func(t *testing.T) {
		t.Parallel()
		s := queryStore(t)
		root, clerk := parentWithAgent(t, s)
		backgroundChild(t, s, root, clerk, "c1")

		if n := parkForDelegates(t, s, root.ID); n != 1 {
			t.Fatalf("parked %d rows, want 1", n)
		}
		got := statusOf(t, s, root.ID)
		if got.Status != "waiting" || got.WaitingFor == nil || *got.WaitingFor != "delegates" ||
			got.Worker != nil || got.Output == nil || *got.Output != "I'll wait for the clerk." {
			t.Errorf("parked as %s for %v by %v saying %v; want waiting for delegates, held by none, saying what it said",
				got.Status, got.WaitingFor, got.Worker, got.Output)
		}
	})
	for _, c := range []struct {
		name  string
		setUp func(t *testing.T, s *Store, root db.Run, clerk uuid.UUID)
		by    string
	}{
		{"none at work", func(*testing.T, *Store, db.Run, uuid.UUID) {}, "w1"},
		{"only a delegate not in the background", func(t *testing.T, s *Store, root db.Run, clerk uuid.UUID) {
			mustStartChild(t, s, root, clerk, "c1")
		}, "w1"},
		{"a report untold beside one at work", func(t *testing.T, s *Store, root db.Run, clerk uuid.UUID) {
			backgroundChild(t, s, root, clerk, "c1")
			finishAs(t, s, backgroundChild(t, s, root, clerk, "c2").ID, "succeeded")
		}, "w1"},
		{"another worker's run", func(t *testing.T, s *Store, root db.Run, clerk uuid.UUID) {
			backgroundChild(t, s, root, clerk, "c1")
		}, "w2"},
		{"only one waiting on a person", func(t *testing.T, s *Store, root db.Run, clerk uuid.UUID) {
			c := backgroundChild(t, s, root, clerk, "c1")
			if n, err := s.ParkRun(t.Context(), db.ParkRunParams{ID: c.ID, Worker: "w1", WaitingFor: "approval"}); err != nil || n != 1 {
				t.Fatalf("ParkRun: %d, %v", n, err)
			}
		}, "w1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := queryStore(t)
			root, clerk := parentWithAgent(t, s)
			c.setUp(t, s, root, clerk)

			n, err := parkLocked(t.Context(), s, db.ParkForDelegatesParams{ID: root.ID, Worker: c.by})
			if err != nil || n != 0 {
				t.Errorf("ParkForDelegates: %d rows, %v; want none", n, err)
			}
			if got := statusOf(t, s, root.ID); got.Status != "running" {
				t.Errorf("the run is %s, want still running", got.Status)
			}
		})
	}
}

// A run parked for its delegates is queued again under its next attempt, its
// wait still the task's; a run parked for anything else, or not parked, is
// not.
func TestOnlyARunParkedForItsDelegatesIsWoken(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	root, clerk := parentWithAgent(t, s)
	backgroundChild(t, s, root, clerk, "c1")
	if _, ok, err := s.WakeParked(t.Context(), root.ID); ok || err != nil {
		t.Errorf("waking a running run: %v, %v; want not woken", ok, err)
	}
	if n := parkForDelegates(t, s, root.ID); n != 1 {
		t.Fatalf("parked %d rows, want 1", n)
	}
	age(t, s, root.ID, "waiting_since", 120)
	before := statusOf(t, s, root.ID)

	woke, ok, err := s.WakeParked(t.Context(), root.ID)
	if err != nil || !ok {
		t.Fatalf("WakeParked: %v, %v", ok, err)
	}
	got := statusOf(t, s, root.ID)
	if got.Status != "queued" || woke.Attempt != before.Attempt+1 || got.WaitingFor != nil || got.WaitingSince != nil {
		t.Errorf("woke as %s, attempt %d (was %d), waiting for %v since %v; want queued under the next attempt, waiting for nothing",
			got.Status, woke.Attempt, before.Attempt, got.WaitingFor, got.WaitingSince)
	}
	if got.WaitedSeconds != before.WaitedSeconds {
		t.Errorf("waited_seconds went from %d to %d; a wait for delegates is the task's own time", before.WaitedSeconds, got.WaitedSeconds)
	}
	if _, ok, err := s.WakeParked(t.Context(), root.ID); ok || err != nil {
		t.Errorf("waking a run already woken: %v, %v; want not woken", ok, err)
	}
	if again := statusOf(t, s, root.ID); again.Attempt != woke.Attempt {
		t.Errorf("a second wake moved the attempt from %d to %d", woke.Attempt, again.Attempt)
	}

	other, _ := parentWithAgent(t, s)
	if n, err := s.ParkRun(t.Context(), db.ParkRunParams{ID: other.ID, Worker: "w1", WaitingFor: "approval"}); err != nil || n != 1 {
		t.Fatalf("ParkRun: %d, %v", n, err)
	}
	if _, ok, err := s.WakeParked(t.Context(), other.ID); ok || err != nil {
		t.Errorf("waking a run parked for a person: %v, %v; want not woken", ok, err)
	}
}

// RequeueAnswered queues a run parked for its delegates too, as it is the
// only wake of a background child waiting on a person, and the wait stays the
// task's; a run parked for a person still has that wait taken off.
func TestAnAnswerWakesARunParkedForItsDelegates(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	parked, clerk := parentWithAgent(t, s)
	backgroundChild(t, s, parked, clerk, "c1")
	if n := parkForDelegates(t, s, parked.ID); n != 1 {
		t.Fatalf("parked %d rows, want 1", n)
	}
	asked, _ := parentWithAgent(t, s)
	if n, err := s.ParkRun(t.Context(), db.ParkRunParams{ID: asked.ID, Worker: "w1", WaitingFor: "approval"}); err != nil || n != 1 {
		t.Fatalf("ParkRun: %d, %v", n, err)
	}
	for _, id := range []uuid.UUID{parked.ID, asked.ID} {
		age(t, s, id, "waiting_since", 120)
		if _, err := s.RequeueAnswered(t.Context(), id); err != nil {
			t.Fatalf("RequeueAnswered(%s): %v", id, err)
		}
	}

	if got := statusOf(t, s, parked.ID); got.Status != "queued" || got.WaitedSeconds != 0 {
		t.Errorf("parked for delegates: %s, waited %ds; want queued, its wait the task's", got.Status, got.WaitedSeconds)
	}
	if got := statusOf(t, s, asked.ID); got.Status != "queued" || got.WaitedSeconds < 120 {
		t.Errorf("parked for a person: %s, waited %ds; want queued, the wait taken off", got.Status, got.WaitedSeconds)
	}
	attemptAfterAnswer := statusOf(t, s, parked.ID).Attempt
	if _, err := s.RequeueAnswered(t.Context(), parked.ID); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a second answer: %v, want no row", err)
	}
	if after := statusOf(t, s, parked.ID).Attempt; after != attemptAfterAnswer {
		t.Errorf("a second answer moved the attempt from %d to %d", attemptAfterAnswer, after)
	}
}

// A take inside a transaction that rolls back takes nothing: the reports stay
// untold, for the run's next take. This is the path for a caller that must not
// lose them, as Store.TakeUntoldReports says.
func TestATakeRolledBackLeavesTheReportsUntold(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	root, clerk := parentWithAgent(t, s)
	c := backgroundChild(t, s, root, clerk, "c1")
	finishAs(t, s, c.ID, "succeeded")

	failed := errors.New("the transcript save failed")
	err := s.InTx(t.Context(), func(q *db.Queries) error {
		got, err := q.TakeUntoldReports(t.Context(), root.ID)
		if err != nil || len(got) != 1 {
			t.Fatalf("TakeUntoldReports in the transaction: %d, %v; want 1", len(got), err)
		}
		return failed
	})
	if !errors.Is(err, failed) {
		t.Fatalf("InTx: %v, want the save's failure", err)
	}
	if told := statusOf(t, s, c.ID).ToldAt; told != nil {
		t.Errorf("the report is told at %v after the take rolled back, want untold", told)
	}
	if got, err := s.TakeUntoldReports(t.Context(), root.ID); err != nil || len(got) != 1 {
		t.Errorf("the next take got %d reports (%v), want the one left", len(got), err)
	}
}

// A run parked for its delegates is listed when nothing else will wake it:
// one finished with its report untold, none unfinished (or none at all), or
// one stopped beating for stale_seconds. Not while each beats, nor while one
// waits, whose wake wakes the root; nor a run not parked for them.
func TestARunParkedWithNothingToWakeItIsListed(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name   string
		setUp  func(t *testing.T, s *Store, root db.Run, children []db.Run)
		listed bool
	}{
		{"each beating", func(*testing.T, *Store, db.Run, []db.Run) {}, false},
		{"one stopped beating", func(t *testing.T, s *Store, _ db.Run, c []db.Run) {
			age(t, s, c[0].ID, "heartbeat_at", 120)
		}, true},
		{"one finished, its wake lost", func(t *testing.T, s *Store, _ db.Run, c []db.Run) {
			finishAs(t, s, c[0].ID, "succeeded")
		}, true},
		{"none unfinished, every report told", func(t *testing.T, s *Store, root db.Run, c []db.Run) {
			finishAs(t, s, c[0].ID, "succeeded")
			finishAs(t, s, c[1].ID, "cancelled")
			if _, err := s.TakeUntoldReports(t.Context(), root.ID); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"one waiting on a person, the other stopped beating", func(t *testing.T, s *Store, _ db.Run, c []db.Run) {
			if n, err := s.ParkRun(t.Context(), db.ParkRunParams{ID: c[0].ID, Worker: "w1", WaitingFor: "approval"}); err != nil || n != 1 {
				t.Fatalf("ParkRun: %d, %v", n, err)
			}
			age(t, s, c[1].ID, "heartbeat_at", 120)
		}, true},
		{"one waiting on a person, the other finished and told", func(t *testing.T, s *Store, root db.Run, c []db.Run) {
			if n, err := s.ParkRun(t.Context(), db.ParkRunParams{ID: c[0].ID, Worker: "w1", WaitingFor: "approval"}); err != nil || n != 1 {
				t.Fatalf("ParkRun: %d, %v", n, err)
			}
			finishAs(t, s, c[1].ID, "succeeded")
			if _, err := s.TakeUntoldReports(t.Context(), root.ID); err != nil {
				t.Fatal(err)
			}
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := queryStore(t)
			root, clerk := parentWithAgent(t, s)
			children := []db.Run{backgroundChild(t, s, root, clerk, "c1"), backgroundChild(t, s, root, clerk, "c2")}
			if n := parkForDelegates(t, s, root.ID); n != 1 {
				t.Fatalf("parked %d rows, want 1", n)
			}
			c.setUp(t, s, root, children)

			ids, err := s.ListParkedWithLostDelegates(t.Context(), 60)
			if err != nil {
				t.Fatalf("ListParkedWithLostDelegates: %v", err)
			}
			if got := slices.Contains(ids, root.ID); got != c.listed {
				t.Errorf("listed %v, want %v", got, c.listed)
			}
		})
	}

	t.Run("no background delegate at all", func(t *testing.T) {
		t.Parallel()
		s := queryStore(t)
		root, _ := parentWithAgent(t, s)
		// No park leaves this: ParkForDelegates needs one at work. Set by
		// hand, to pin that the sweep still wakes it.
		storetest.ParkFor(t, s.pool, root.ID, "delegates")

		ids, err := s.ListParkedWithLostDelegates(t.Context(), 60)
		if err != nil {
			t.Fatalf("ListParkedWithLostDelegates: %v", err)
		}
		if !slices.Equal(ids, []uuid.UUID{root.ID}) {
			t.Errorf("listed %v, want the run parked with nothing to wait for", ids)
		}
	})

	t.Run("not parked", func(t *testing.T) {
		t.Parallel()
		s := queryStore(t)
		root, clerk := parentWithAgent(t, s)
		lost := backgroundChild(t, s, root, clerk, "c1")
		age(t, s, lost.ID, "heartbeat_at", 120)
		finishAs(t, s, backgroundChild(t, s, root, clerk, "c2").ID, "succeeded")

		ids, err := s.ListParkedWithLostDelegates(t.Context(), 60)
		if err != nil {
			t.Fatalf("ListParkedWithLostDelegates: %v", err)
		}
		if len(ids) != 0 {
			t.Errorf("listed %v for a run still running, want none", ids)
		}
	})
}

// A delegate that finishes while its parent parks never leaves its report
// with nobody to read it: either the park sees the report and refuses, or the
// wake that follows the finish finds the parent parked and queues it.
func TestAReportNeverWaitsForAParentParkedPastIt(t *testing.T) {
	t.Parallel()

	const tries = 40
	s := queryStore(t)
	var woken, refused int
	for range tries {
		root, clerk := parentWithAgent(t, s)
		child := backgroundChild(t, s, root, clerk, "c1")

		var start, done sync.WaitGroup
		start.Add(1)
		done.Add(2)
		go func() {
			defer done.Done()
			start.Wait()
			if _, err := parkLocked(t.Context(), s, db.ParkForDelegatesParams{ID: root.ID, Worker: "w1"}); err != nil {
				t.Errorf("ParkForDelegatesLocked: %v", err)
			}
		}()
		go func() {
			defer done.Done()
			start.Wait()
			if n, err := s.FinishRun(t.Context(), db.FinishRunParams{ID: child.ID, Worker: "w1", Status: "succeeded"}); err != nil || n != 1 {
				t.Errorf("FinishRun: %d, %v", n, err)
				return
			}
			if _, _, err := s.WakeParked(t.Context(), root.ID); err != nil {
				t.Errorf("WakeParked: %v", err)
			}
		}()
		start.Done()
		done.Wait()

		switch got := statusOf(t, s, root.ID); got.Status {
		case "queued":
			woken++
		case "running":
			refused++
		default:
			t.Fatalf("the parent is %s for %v with its child's report untold; want it queued or still running", got.Status, got.WaitingFor)
		}
	}
	// Which order a try takes is the scheduler's; TestAWakeDuringAParkWaitsForItAndWakesTheRun
	// pins the order this cannot force.
	t.Logf("%d parks woken, %d refused for the report", woken, refused)
}

// The migration leaves the runs there as they were: none in the background,
// none told. The Down refuses while a run waits for its delegates, as nothing
// older would wake it, and once none does it puts back the checks it
// replaced.
func TestBackgroundDelegatesMigrateAndRollBack(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), oneWriterPerTranscript); err != nil {
		t.Fatalf("UpTo(%d): %v", oneWriterPerTranscript, err)
	}
	team := mustCreate(t, s, "platform").ID
	f := runFixture{team: team, session: insertSession(t, s, team), agent: insertAgent(t, s, team, "triage")}
	root := mustInsertRun(t, s, f.root())
	child := mustInsertRun(t, s, f.child(root, "call_1"))

	if _, err := p.UpTo(t.Context(), validateBackgroundDelegates); err != nil {
		t.Fatalf("UpTo(%d): %v", validateBackgroundDelegates, err)
	}
	if scalar[int](t, s, `SELECT count(*) FROM runs WHERE background OR told_at IS NOT NULL`) != 0 {
		t.Error("a run there before the migration is in the background, or told")
	}
	exec(t, s, `UPDATE runs SET background = true WHERE id = $1`, child)
	parked := []uuid.UUID{root}
	for range 11 {
		parked = append(parked, mustInsertRun(t, s, f.root()))
	}
	exec(t, s, `UPDATE runs SET status = 'waiting', waiting_since = now(), waiting_for = 'delegates' WHERE id = ANY($1)`, parked)

	_, err = p.DownTo(t.Context(), oneWriterPerTranscript)
	if err == nil || !strings.Contains(err.Error(), "wait for their background delegates") {
		t.Fatalf("rolling back with runs waiting for their delegates: %v; want it refused, naming them", err)
	}
	named := 0
	for _, id := range parked {
		if strings.Contains(err.Error(), id.String()) {
			named++
		}
	}
	if named != 10 {
		t.Errorf("the refusal named %d of the %d parked runs, want 10", named, len(parked))
	}
	exec(t, s, `UPDATE runs SET waiting_for = 'approval' WHERE id = ANY($1)`, parked)
	if _, err := p.DownTo(t.Context(), oneWriterPerTranscript); err != nil {
		t.Fatalf("DownTo(%d): %v", oneWriterPerTranscript, err)
	}
	// Up and down again: each way runs on what the other left.
	if _, err := p.UpTo(t.Context(), validateBackgroundDelegates); err != nil {
		t.Fatalf("UpTo(%d) again: %v", validateBackgroundDelegates, err)
	}
	if _, err := p.DownTo(t.Context(), oneWriterPerTranscript); err != nil {
		t.Fatalf("DownTo(%d) again: %v", oneWriterPerTranscript, err)
	}
	if scalar[int](t, s, `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'runs' AND column_name IN ('background', 'told_at')`) != 0 {
		t.Error("the Down left background or told_at behind")
	}
	if _, err := s.pool.Exec(t.Context(), `UPDATE runs SET waiting_for = 'delegates' WHERE id = $1`, root); constraintName(err) != "runs_waiting_for_known" {
		t.Errorf("after the Down a run waits for delegates: %v", err)
	}
	if !scalar[bool](t, s, `SELECT convalidated FROM pg_constraint WHERE conname = 'runs_waiting_for_known'`) {
		t.Error("the Down left runs_waiting_for_known unproven")
	}
}

// A wake that comes while a park is under way waits for it, and then queues
// the run: it does not read the run as still running and pass, which would
// leave it parked for a report already in. The park is held open in a
// transaction of the test's own, parked but not committed, while its child
// finishes and the wake is asked for.
func TestAWakeDuringAParkWaitsForItAndWakesTheRun(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	root, clerk := parentWithAgent(t, s)
	child := backgroundChild(t, s, root, clerk, "c1")

	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	q := db.New(tx)
	if n, err := q.ParkForDelegatesLocked(t.Context(), db.ParkForDelegatesParams{ID: root.ID, Worker: "w1"}); err != nil || n != 1 {
		t.Fatalf("ParkForDelegatesLocked: %d, %v", n, err)
	}
	finishAs(t, s, child.ID, "succeeded")

	woke := make(chan error, 1)
	go func() {
		_, _, err := s.WakeParked(t.Context(), root.ID)
		woke <- err
	}()
	// The wake is seen waiting on a lock before the park commits; one that
	// returned first did not wait for the park.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		select {
		case err := <-woke:
			t.Fatalf("the wake returned (%v) while the park was still under way; want it to wait for the park", err)
		default:
		}
		if scalar[bool](t, s, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock' AND pid <> pg_backend_pid())`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the wake neither returned nor waited on a lock within 10s")
		}
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatalf("commit the park: %v", err)
	}
	if err := <-woke; err != nil {
		t.Fatalf("WakeParked: %v", err)
	}
	if got := statusOf(t, s, root.ID); got.Status != "queued" {
		t.Errorf("the run is %s after the wake, want queued", got.Status)
	}
}

// validateBackgroundEvents is
// 20261231091400_validate_background_events.sql.
const validateBackgroundEvents = 20261231091400

// runSteerKey is 20261231091200_run_steer_key.sql, the one before the
// background events.
const runSteerKey = 20261231091200

// A background delegate counts against its tree's runs and against its
// root's background ones, under one lock: at the limit it is refused, busy,
// and nothing is written; one that finished frees its place; a full tree
// refuses before the background is looked at.
func TestABackgroundDelegatePastTheLimitIsRefusedBusy(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	root, clerk := parentWithAgent(t, s)
	start := func(call string, most int64) (db.Run, bool, bool) {
		t.Helper()
		c, full, busy, err := s.StartBackgroundChild(t.Context(), db.StartChildRunParams{
			ID: uuid.New(), ParentID: root.ID, AgentID: clerk, TeamID: root.TeamID,
			ParentToolCall: call, Input: "reconcile", Worker: "w1", TokenBudget: 1000,
		}, root.RootRunID, most, 2)
		if err != nil {
			t.Fatalf("StartBackgroundChild: %v", err)
		}
		return c, full, busy
	}
	first, _, _ := start("c1", maxTreeRunsForTests)
	start("c2", maxTreeRunsForTests)
	mustStartChild(t, s, root, clerk, "c3") // not in the background: counts as a run only

	if _, full, busy := start("c4", maxTreeRunsForTests); full || !busy {
		t.Fatalf("a third in the background at a limit of two: full %v, busy %v; want busy", full, busy)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM runs WHERE parent_run_id = $1`, root.ID); n != 3 {
		t.Errorf("%d children, want the 3 started: a refused start writes nothing", n)
	}
	finishAs(t, s, first.ID, "succeeded")
	if c, full, busy := start("c5", maxTreeRunsForTests); full || busy || !c.Background {
		t.Errorf("one finished frees its place: full %v, busy %v, background %v", full, busy, c.Background)
	}
	if _, full, busy := start("c6", 1); !full || busy {
		t.Errorf("a full tree: full %v, busy %v; want full", full, busy)
	}
}

// A resume's reap fails what ran beneath the run but a background delegate
// and everything beneath it, which runs on elsewhere; the reap at a run's
// end takes them too.
func TestAResumesReapLeavesTheBackgroundAlone(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	root, clerk := parentWithAgent(t, s)
	bg := backgroundChild(t, s, root, clerk, "c1")
	fg := mustStartChild(t, s, root, clerk, "c2")
	beneath := mustStartChild(t, s, bg, clerk, "c3")

	reaped, err := s.ReapChildren(t.Context(), db.ReapChildrenParams{ParentID: root.ID, Reason: "resumed", KeepBackground: true})
	if err != nil {
		t.Fatalf("ReapChildren: %v", err)
	}
	if !slices.Equal(reaped, []uuid.UUID{fg.ID}) {
		t.Errorf("reaped %v, want only the delegate in the foreground %s", reaped, fg.ID)
	}
	for _, id := range []uuid.UUID{bg.ID, beneath.ID} {
		if got := statusOf(t, s, id).Status; got != "running" {
			t.Errorf("run %s is %s after a resume's reap, want running", id, got)
		}
	}
	reaped, err = s.ReapChildren(t.Context(), db.ReapChildrenParams{ParentID: root.ID, Reason: "ended", IncludeWaiting: true})
	if err != nil || len(reaped) != 2 {
		t.Errorf("the reap at the end took %v (%v), want the background delegate and its child", reaped, err)
	}
}

// A person's message is never left for a background delegate: with only one
// running it is the root's; beside one in the foreground, still the root's,
// as two running; one in the foreground alone reads it, as before.
func TestAMessageIsNeverLeftForABackgroundDelegate(t *testing.T) {
	t.Parallel()

	steered := func(t *testing.T, s *Store, root db.Run) string {
		t.Helper()
		got, err := s.SteerTree(t.Context(), db.SteerTreeParams{RootID: root.ID, Text: "is it done?"})
		if err != nil {
			t.Fatalf("SteerTree: %v", err)
		}
		return got
	}
	keyOf := func(t *testing.T, s *Store, id uuid.UUID) string {
		t.Helper()
		r := statusOf(t, s, id)
		if r.Transcript != nil {
			return *r.Transcript
		}
		return id.String()
	}

	s := queryStore(t)
	root, clerk := parentWithAgent(t, s)
	backgroundChild(t, s, root, clerk, "c1")
	if got := steered(t, s, root); got != keyOf(t, s, root.ID) {
		t.Errorf("with one in the background, left for %q; want the root's", got)
	}
	mustStartChild(t, s, root, clerk, "c2")
	if got := steered(t, s, root); got != keyOf(t, s, root.ID) {
		t.Errorf("beside one in the foreground, left for %q; want the root's", got)
	}

	other, otherClerk := parentWithAgent(t, s)
	fg := mustStartChild(t, s, other, otherClerk, "c1")
	if got := steered(t, s, other); got != keyOf(t, s, fg.ID) {
		t.Errorf("with one in the foreground alone, left for %q; want the delegate's", got)
	}
}

// The background run a run works under is itself when it is one, else the
// nearest above it; a root, and a delegate in the foreground, have none.
func TestARunKnowsTheBackgroundRunItWorksUnder(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	root, clerk := parentWithAgent(t, s)
	bg := backgroundChild(t, s, root, clerk, "c1")
	beneath := mustStartChild(t, s, bg, clerk, "c2")
	fg := mustStartChild(t, s, root, clerk, "c3")

	for _, c := range []struct {
		name string
		id   uuid.UUID
		want uuid.UUID
	}{
		{"a background delegate", bg.ID, bg.ID},
		{"a delegate beneath one", beneath.ID, bg.ID},
		{"a delegate in the foreground", fg.ID, uuid.Nil},
		{"the root", root.ID, uuid.Nil},
	} {
		got, err := s.BackgroundRunOf(t.Context(), c.id)
		if c.want == uuid.Nil {
			if !errors.Is(err, pgx.ErrNoRows) {
				t.Errorf("%s: %s (%v), want none", c.name, got, err)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s: %s (%v), want %s", c.name, got, err, c.want)
		}
	}
}

// A message waiting for a transcript is known without taking it.
func TestWhetherAMessageWaitsIsKnownWithoutTakingIt(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	root, _ := parentWithAgent(t, s)
	session, err := s.SteerTree(t.Context(), db.SteerTreeParams{RootID: root.ID, Text: "is it done?"})
	if err != nil {
		t.Fatalf("SteerTree: %v", err)
	}
	for range 2 {
		if waiting, err := s.HasSteers(t.Context(), session); err != nil || !waiting {
			t.Fatalf("HasSteers = %v, %v; want one waiting, still there", waiting, err)
		}
	}
	if waiting, err := s.HasSteers(t.Context(), "another"); err != nil || waiting {
		t.Errorf("HasSteers for another transcript = %v, %v; want none", waiting, err)
	}
}

// A request a run stops waiting for is cancelled; one answered first stays
// answered.
func TestARequestTakenBackIsCancelledUnlessAnswered(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	root, clerk := parentWithAgent(t, s)
	bg := backgroundChild(t, s, root, clerk, "c1")
	ask := func(call string) db.Approval {
		t.Helper()
		a, err := s.InsertApproval(t.Context(), db.InsertApprovalParams{
			TeamID: root.TeamID, RunID: bg.ID, RootRunID: bg.ID, CallID: call, Tool: "mail__send",
			Class: "write", Arguments: []byte(`{}`), Summary: "to: a", Code: map[string]string{"c1": "K2FA", "c2": "K2FB"}[call],
			ExpiresAt: time.Now().Add(time.Hour),
		})
		if err != nil {
			t.Fatalf("InsertApproval: %v", err)
		}
		return a
	}
	pending, answered := ask("c1"), ask("c2")
	exec(t, s, `UPDATE approvals SET status = 'denied', decided_at = now(), decided_via = 'dashboard' WHERE id = $1`, answered.ID)

	// Another team's id for it is a request not there: nothing changes, and
	// the query holds to that on its own, not only the read before it.
	if n, err := s.CancelPendingApproval(t.Context(), pending.ID, uuid.New()); err != nil || n != 0 {
		t.Errorf("CancelPendingApproval under another team = %d, %v; want 0", n, err)
	}
	if n, err := s.Queries.CancelPendingApproval(t.Context(), db.CancelPendingApprovalParams{ID: pending.ID, TeamID: uuid.New()}); err != nil || n != 0 {
		t.Errorf("the query under another team = %d, %v; want 0", n, err)
	}
	for _, c := range []struct {
		a      db.Approval
		n      int64
		want   string
		closed int
	}{{pending, 1, "cancelled", 1}, {answered, 0, "denied", 0}} {
		n, err := s.CancelPendingApproval(t.Context(), c.a.ID, root.TeamID)
		if err != nil || n != c.n {
			t.Errorf("CancelPendingApproval(%s) = %d, %v; want %d", c.a.CallID, n, err, c.n)
		}
		if got := scalar[string](t, s, `SELECT status FROM approvals WHERE id = $1`, c.a.ID); got != c.want {
			t.Errorf("%s is %s, want %s", c.a.CallID, got, c.want)
		}
		// Its end is said where it was asked, so the prompt closes.
		if got := scalar[int](t, s, `SELECT count(*) FROM run_events WHERE run_id = $1 AND kind = 'approval_decided'
			AND payload->>'approval_id' = $2::text`, bg.ID, c.a.ID); got != c.closed {
			t.Errorf("%s has %d approval_decided event(s), want %d", c.a.CallID, got, c.closed)
		}
	}
}

// A request waiting in place under a background delegate belongs to its
// tree as the root's own do: listed with the tree, and taken back, its
// prompt closed, when the root ends however it ends, as when it fails or
// runs out of time with the delegate still waiting.
func TestARootsEndTakesBackItsBackgroundDelegatesRequests(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	root, clerk := parentWithAgent(t, s)
	bg := backgroundChild(t, s, root, clerk, "c1")
	other, _ := parentWithAgent(t, s)
	ask := func(run, under db.Run, call, code string) db.Approval {
		t.Helper()
		a, err := s.InsertApproval(t.Context(), db.InsertApprovalParams{
			TeamID: run.TeamID, RunID: run.ID, RootRunID: under.ID, CallID: call, Tool: "mail__send",
			Class: "write", Arguments: []byte(`{}`), Summary: "to: a", Code: code, ExpiresAt: time.Now().Add(time.Hour),
		})
		if err != nil {
			t.Fatalf("InsertApproval: %v", err)
		}
		return a
	}
	inPlace, own, elsewhere := ask(bg, bg, "c1", "K3FA"), ask(root, root, "c2", "K3FB"), ask(other, other, "c3", "K3FC")

	listed, err := s.ListVisibleApprovals(t.Context(), db.ListVisibleApprovalsParams{
		TeamID: root.TeamID, Moderator: true, RootRunID: &root.ID, PageSize: 10,
	})
	if err != nil {
		t.Fatalf("ListVisibleApprovals: %v", err)
	}
	if len(listed) != 2 {
		t.Errorf("the tree lists %d requests, want its own and its background delegate's", len(listed))
	}

	if err := s.InTx(t.Context(), func(q *db.Queries) error { return endApprovals(t.Context(), q, root.ID) }); err != nil {
		t.Fatalf("endApprovals: %v", err)
	}
	for _, c := range []struct {
		a      db.Approval
		want   string
		closed int
	}{{inPlace, "cancelled", 1}, {own, "cancelled", 1}, {elsewhere, "pending", 0}} {
		if got := scalar[string](t, s, `SELECT status FROM approvals WHERE id = $1`, c.a.ID); got != c.want {
			t.Errorf("%s is %s, want %s", c.a.CallID, got, c.want)
		}
		if got := scalar[int](t, s, `SELECT count(*) FROM run_events WHERE kind = 'approval_decided'
			AND payload->>'approval_id' = $1::text`, c.a.ID); got != c.closed {
			t.Errorf("%s has %d approval_decided event(s), want %d", c.a.CallID, got, c.closed)
		}
	}
}

// The two new event kinds are taken after the migration, and a roll back
// drops the events of them and refuses them again.
func TestBackgroundEventsMigrateAndRollBack(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), validateBackgroundEvents); err != nil {
		t.Fatalf("UpTo(%d): %v", validateBackgroundEvents, err)
	}
	f := newRunFixture(t, s, "platform")
	run := mustInsertRun(t, s, f.root())
	for i, kind := range []string{"reported", "approval_prompted", "started"} {
		exec(t, s, `INSERT INTO run_events (run_id, seq, kind, payload) VALUES ($1, $2, $3, '{}')`, run, i+1, kind)
	}

	if _, err := p.DownTo(t.Context(), runSteerKey); err != nil {
		t.Fatalf("DownTo(%d): %v", runSteerKey, err)
	}
	if got := scalar[int](t, s, `SELECT count(*) FROM run_events WHERE run_id = $1`, run); got != 1 {
		t.Errorf("%d events left, want only started", got)
	}
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO run_events (run_id, seq, kind, payload) VALUES ($1, 9, 'reported', '{}')`, run); constraintName(err) != "run_events_kind_known" {
		t.Errorf("after the Down a reported event is taken: %v", err)
	}
	if _, err := p.UpTo(t.Context(), validateBackgroundEvents); err != nil {
		t.Fatalf("UpTo(%d) again: %v", validateBackgroundEvents, err)
	}
}

// Giving reports back touches only the parent's own background delegates'
// reports, and only those it was told: another parent's, a delegate not in
// the background, and a report never taken stay as they are.
func TestOnlyAParentsOwnToldReportsAreGivenBack(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	root, clerk := parentWithAgent(t, s)
	other, otherClerk := parentWithAgent(t, s)
	mine := backgroundChild(t, s, root, clerk, "c1")
	untaken := backgroundChild(t, s, root, clerk, "c2")
	theirs := backgroundChild(t, s, other, otherClerk, "c3")
	for _, c := range []db.Run{mine, untaken, theirs} {
		finishAs(t, s, c.ID, "succeeded")
	}
	exec(t, s, `UPDATE runs SET told_at = now() WHERE id = ANY($1)`, []uuid.UUID{mine.ID, theirs.ID})

	if err := s.UntellReports(t.Context(), root.ID, []uuid.UUID{mine.ID, untaken.ID, theirs.ID}); err != nil {
		t.Fatalf("UntellReports: %v", err)
	}
	for _, c := range []struct {
		run  db.Run
		told bool
	}{{mine, false}, {untaken, false}, {theirs, true}} {
		if told := scalar[bool](t, s, `SELECT told_at IS NOT NULL FROM runs WHERE id = $1`, c.run.ID); told != c.told {
			t.Errorf("%s told %v, want %v", c.run.ID, told, c.told)
		}
	}
}

// What an app tells of by itself is a steer, and no word of its person's.
func TestAnAppsOwnWordIsNoneOfItsPersons(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	root, _ := parentWithAgent(t, s)
	steer := func(text string, passing bool) (session string) {
		session, err := s.SteerTree(t.Context(), db.SteerTreeParams{RootID: root.ID, Text: text, Passing: passing})
		if err != nil {
			t.Fatalf("SteerTree: %v", err)
		}
		return session
	}
	session := steer("something is new", true)
	if words, err := s.HasWords(t.Context(), session); err != nil || words {
		t.Errorf("with the app's own alone HasWords = %v, %v; want none", words, err)
	}
	steer("is it done?", false)
	if words, err := s.HasWords(t.Context(), session); err != nil || !words {
		t.Errorf("HasWords = %v, %v; want theirs", words, err)
	}
	taken, err := s.TakeSteersUnlessCancelled(t.Context(), db.TakeSteersUnlessCancelledParams{Session: session, RunID: root.ID})
	if err != nil || len(taken) != 2 || !taken[0].Passing || taken[1].Passing {
		t.Errorf("taken are %+v, %v; want the app's own, and then theirs", taken, err)
	}
}
