package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

const wallClock = 6 * 60 * 60 // seconds, the slice 1 limit for a run tree

func createRun(t *testing.T, s *Store, f runFixture) db.Run {
	t.Helper()

	r, err := s.CreateRun(t.Context(), db.CreateRunParams{
		ID: uuid.New(), SessionID: f.session, Input: "triage the bug reports",
		AgentID: f.agent, TeamID: f.team,
	})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	return r
}

func claim(t *testing.T, s *Store, id uuid.UUID, worker string) db.ClaimRunRow {
	t.Helper()

	row, err := s.ClaimRun(t.Context(), db.ClaimRunParams{ID: id, Worker: worker, WallClockSeconds: wallClock})
	if err != nil {
		t.Fatalf("ClaimRun(%s): %v", worker, err)
	}
	return row
}

// age moves a run's clock columns into the past on the database's own clock,
// so no assertion here ever compares a Go time with a Postgres one.
func age(t *testing.T, s *Store, id uuid.UUID, column string, seconds int) {
	t.Helper()

	if _, err := s.pool.Exec(t.Context(),
		`UPDATE runs SET `+column+` = now() - make_interval(secs => $2) WHERE id = $1`,
		id, seconds); err != nil {
		t.Fatalf("age %s: %v", column, err)
	}
}

func wantNoRow(t *testing.T, err error, what string) {
	t.Helper()

	if !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("%s: err = %v, want no row", what, err)
	}
}

func statusOf(t *testing.T, s *Store, id uuid.UUID) db.Run {
	t.Helper()

	r, err := s.GetRun(t.Context(), id)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	return r
}

// --- starting one ---

func TestCreateRunIsItsOwnRootUnderItsAgentsName(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")

	r := createRun(t, s, f)

	if r.RootRunID != r.ID || r.ParentRunID != nil || r.Depth != 0 {
		t.Errorf("root = %s, parent = %v, depth = %d; want its own root at depth 0",
			r.RootRunID, r.ParentRunID, r.Depth)
	}
	if r.AgentName != "triage" || r.Status != "queued" {
		t.Errorf("agent_name = %q, status = %q; want triage, queued", r.AgentName, r.Status)
	}
}

// A run's budget is the agent's as it was when the run was created: editing
// the agent afterwards does not move the limit of a run already going.
func TestCreateRunCopiesTheAgentsBudgetAndKeepsIt(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")

	if r := createRun(t, s, f); r.TokenBudget != nil {
		t.Errorf("an agent with no budget gave its run %d, want NULL for the default", *r.TokenBudget)
	} else {
		settle(t, s, r.ID) // so the agent's next run may start
	}

	if _, err := s.pool.Exec(t.Context(), `UPDATE agents SET token_budget = 5000 WHERE id = $1`, f.agent); err != nil {
		t.Fatalf("set the budget: %v", err)
	}
	r := createRun(t, s, f)
	if r.TokenBudget == nil || *r.TokenBudget != 5000 {
		t.Fatalf("token_budget = %v, want the agent's 5000", r.TokenBudget)
	}

	if _, err := s.pool.Exec(t.Context(), `UPDATE agents SET token_budget = 9000 WHERE id = $1`, f.agent); err != nil {
		t.Fatalf("edit the budget: %v", err)
	}
	if got := claim(t, s, r.ID, "worker-a"); got.TokenBudget == nil || *got.TokenBudget != 5000 {
		t.Errorf("after the agent was edited the run claims with %v, want the 5000 it started with", got.TokenBudget)
	}
}

func TestATokenBudgetMustBePositive(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")

	for _, q := range []string{
		`UPDATE agents SET token_budget = 0 WHERE id = $1`,
		`UPDATE agents SET token_budget = -1 WHERE id = $1`,
	} {
		if _, err := s.pool.Exec(t.Context(), q, f.agent); err == nil {
			t.Errorf("%s was accepted", q)
		}
	}
	r := createRun(t, s, f)
	if _, err := s.pool.Exec(t.Context(), `UPDATE runs SET token_budget = 0 WHERE id = $1`, r.ID); err == nil {
		t.Error("a run with a budget of 0 was accepted")
	}
}

// The SELECT is the team check: an agent of another team inserts nothing,
// before the key on (agent_id, team_id) would have refused it anyway.
func TestCreateRunRefusesAnAgentFromAnotherTeam(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	other := newRunFixture(t, s, "billing")

	_, err := s.CreateRun(t.Context(), db.CreateRunParams{
		ID: uuid.New(), SessionID: f.session, Input: "x", AgentID: other.agent, TeamID: f.team,
	})
	wantNoRow(t, err, "CreateRun with another team's agent")
	if n := count(t, s, `SELECT count(*) FROM runs`); n != 0 {
		t.Errorf("%d runs written", n)
	}
}

func TestGetAgentByNameIgnoresCaseAndTeams(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	other := newRunFixture(t, s, "billing")

	// Both teams have an agent called triage; each must get its own.
	for _, team := range []runFixture{f, other} {
		a, err := s.GetAgentByName(t.Context(), db.GetAgentByNameParams{TeamID: team.team, Name: "TRIAGE"})
		if err != nil || a.ID != team.agent {
			t.Errorf("GetAgentByName(TRIAGE) in %s = %s, %v; want %s", team.team, a.ID, err, team.agent)
		}
	}

	_, err := s.GetAgentByName(t.Context(), db.GetAgentByNameParams{TeamID: f.team, Name: "nobody"})
	wantNoRow(t, err, "an agent nobody created")
}

// --- holding one ---

// Two workers dequeue the same run; the second must see the first one's
// claim and take nothing. tx holds the first claim open so the second really
// overlaps it rather than running after it.
func TestClaimRunTakesAQueuedRunOnce(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	r := createRun(t, s, f)

	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()

	if _, err := s.WithTx(tx).ClaimRun(t.Context(),
		db.ClaimRunParams{ID: r.ID, Worker: "w1", WallClockSeconds: wallClock}); err != nil {
		t.Fatalf("first claim: %v", err)
	}

	second := make(chan error, 1)
	go func() {
		_, err := s.ClaimRun(t.Context(), db.ClaimRunParams{ID: r.ID, Worker: "w2", WallClockSeconds: wallClock})
		second <- err
	}()

	select {
	case err := <-second:
		t.Fatalf("the second claim did not wait for the first: %v", err)
	case <-time.After(300 * time.Millisecond):
	}

	if err := tx.Commit(t.Context()); err != nil {
		t.Fatalf("commit: %v", err)
	}
	wantNoRow(t, <-second, "a second worker's claim")

	if got := statusOf(t, s, r.ID); got.Worker == nil || *got.Worker != "w1" {
		t.Errorf("worker = %v, want w1", got.Worker)
	}
}

// After a takeover the new holder claims again to carry on; that must work,
// and a third worker must still get nothing.
func TestClaimRunCarriesOnARunThisWorkerHolds(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	r := createRun(t, s, f)
	claim(t, s, r.ID, "w1")

	claim(t, s, r.ID, "w1")

	_, err := s.ClaimRun(t.Context(), db.ClaimRunParams{ID: r.ID, Worker: "w2", WallClockSeconds: wallClock})
	wantNoRow(t, err, "another worker's claim of a running run")
}

func TestClaimRunIgnoresACancelledRun(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	r := createRun(t, s, f)
	if _, err := s.RequestRunCancel(t.Context(), r.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}

	_, err := s.ClaimRun(t.Context(), db.ClaimRunParams{ID: r.ID, Worker: "w1", WallClockSeconds: wallClock})
	wantNoRow(t, err, "claiming a run cancelled while queued")
}

// A resumed run must not get a fresh thirty minutes: the budget is counted
// from the first start, on the database's clock.
func TestTheWallClockLeftIsMeasuredFromTheFirstStart(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	r := createRun(t, s, f)

	first := claim(t, s, r.ID, "w1")
	if first.RemainingSeconds < wallClock-30 || first.RemainingSeconds > wallClock {
		t.Fatalf("remaining at start = %.0f, want about %d", first.RemainingSeconds, wallClock)
	}

	age(t, s, r.ID, "started_at", 1000)
	if _, err := s.pool.Exec(t.Context(), `UPDATE runs SET worker = 'w2' WHERE id = $1`, r.ID); err != nil {
		t.Fatalf("hand the run to w2: %v", err)
	}

	again := claim(t, s, r.ID, "w2")
	want := float64(wallClock - 1000)
	if again.RemainingSeconds < want-30 || again.RemainingSeconds > want {
		t.Errorf("remaining after a resume = %.0f, want about %.0f", again.RemainingSeconds, want)
	}
}

func TestAHeartbeatFromALostWorkerReturnsNothing(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	r := createRun(t, s, f)
	claim(t, s, r.ID, "w1")

	if _, err := s.HeartbeatRun(t.Context(), db.HeartbeatRunParams{ID: r.ID, Worker: "w1"}); err != nil {
		t.Fatalf("the holder's heartbeat: %v", err)
	}
	_, err := s.HeartbeatRun(t.Context(), db.HeartbeatRunParams{ID: r.ID, Worker: "w2"})
	wantNoRow(t, err, "a heartbeat from a worker that does not hold the run")
}

func TestAHeartbeatCarriesACancelRequest(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	r := createRun(t, s, f)
	claim(t, s, r.ID, "w1")

	before, err := s.HeartbeatRun(t.Context(), db.HeartbeatRunParams{ID: r.ID, Worker: "w1"})
	if err != nil || before != nil {
		t.Fatalf("before a cancel: %v, %v; want no request", before, err)
	}
	if _, err := s.RequestRunCancel(t.Context(), r.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	after, err := s.HeartbeatRun(t.Context(), db.HeartbeatRunParams{ID: r.ID, Worker: "w1"})
	if err != nil || after == nil {
		t.Errorf("after a cancel: %v, %v; want the request", after, err)
	}
}

func TestUsageAddsUpAndOnlyForTheHolder(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	r := createRun(t, s, f)
	claim(t, s, r.ID, "w1")

	add := func(worker string, in, out int64) (int64, error) {
		return s.AddRunUsage(t.Context(), db.AddRunUsageParams{
			ID: r.ID, Worker: worker, InputTokens: in, OutputTokens: out,
		})
	}

	if spent, err := add("w1", 100, 20); err != nil || spent != 120 {
		t.Fatalf("first usage: %d, %v; want 120", spent, err)
	}
	if spent, err := add("w1", 50, 5); err != nil || spent != 175 {
		t.Errorf("second usage: %d, %v; want 175", spent, err)
	}
	_, err := add("w2", 1000, 1000)
	wantNoRow(t, err, "usage from a worker that does not hold the run")
	if got := statusOf(t, s, r.ID); got.InputTokens+got.OutputTokens != 175 {
		t.Errorf("total = %d after a lost worker's usage, want 175", got.InputTokens+got.OutputTokens)
	}
}

// A token read from the provider's cache is billed at about a tenth of a
// fresh one, so the budget counts it so: a review delegate rereading 100,000
// cached tokens a step ran out of a 2M budget it had hardly paid for. Each
// row adds one call's usage to the same run; spent is the running total.
func TestABudgetCountsACachedTokenAsATenth(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	r := createRun(t, s, f)
	claim(t, s, r.ID, "w1")

	for _, step := range []struct {
		name               string
		in, cached, out    int64
		spent, totalCached int64
	}{
		{"mostly cached: 10,000 fresh, 90,000 as 9,000, 500 written", 100_000, 90_000, 500, 19_500, 90_000},
		{"none cached counts every token", 1_000, 0, 100, 20_600, 90_000},
		{"more cached than read is held to what was read", 1_000, 5_000, 0, 20_700, 91_000},
		{"less than none cached counts as none", 100, -50, 0, 20_800, 91_000},
		// The tenth is taken of the run's total, not of each call, so small
		// cached counts are not lost: 91,009 cached is 9,100 whole.
		{"a few cached tokens still add up", 9, 9, 0, 20_800, 91_009},
	} {
		spent, err := s.AddRunUsage(t.Context(), db.AddRunUsageParams{
			ID: r.ID, Worker: "w1", InputTokens: step.in, CachedInputTokens: step.cached, OutputTokens: step.out,
		})
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if spent != step.spent {
			t.Errorf("%s: spent = %d, want %d", step.name, spent, step.spent)
		}
		if got := statusOf(t, s, r.ID).CachedInputTokens; got != step.totalCached {
			t.Errorf("%s: cached total = %d, want %d", step.name, got, step.totalCached)
		}
	}
}

func TestFinishRunOnlyFinishesARunThisWorkerHolds(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	r := createRun(t, s, f)
	claim(t, s, r.ID, "w1")

	n, err := s.FinishRun(t.Context(), db.FinishRunParams{
		ID: r.ID, Worker: "w2", Status: "succeeded", Output: ptr("not mine"),
	})
	if err != nil || n != 0 {
		t.Fatalf("another worker's finish: %d rows, %v; want 0", n, err)
	}

	n, err = s.FinishRun(t.Context(), db.FinishRunParams{
		ID: r.ID, Worker: "w1", Status: "succeeded", Output: ptr("14 labelled"),
	})
	if err != nil || n != 1 {
		t.Fatalf("the holder's finish: %d rows, %v; want 1", n, err)
	}
	got := statusOf(t, s, r.ID)
	if got.Status != "succeeded" || got.Output == nil || *got.Output != "14 labelled" || got.FinishedAt == nil {
		t.Errorf("after finish: %s, %v, finished %v", got.Status, got.Output, got.FinishedAt)
	}

	n, _ = s.FinishRun(t.Context(), db.FinishRunParams{
		ID: r.ID, Worker: "w1", Status: "failed", Error: ptr("again"),
	})
	if n != 0 {
		t.Error("a finished run was finished a second time")
	}
}

// --- cancelling one ---

func TestCancelOfAQueuedRunFinishesIt(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	r := createRun(t, s, f)

	got, err := s.RequestRunCancel(t.Context(), r.ID)
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if got.Status != "cancelled" || got.FinishedAt == nil || got.CancelRequestedAt == nil {
		t.Errorf("status %s, finished %v, requested %v; want cancelled and both set",
			got.Status, got.FinishedAt, got.CancelRequestedAt)
	}
}

func TestCancelOfARunningRunOnlyFlagsIt(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	r := createRun(t, s, f)
	claim(t, s, r.ID, "w1")

	got, err := s.RequestRunCancel(t.Context(), r.ID)
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if got.Status != "running" || got.FinishedAt != nil || got.CancelRequestedAt == nil {
		t.Errorf("status %s, finished %v, requested %v; want still running, flagged",
			got.Status, got.FinishedAt, got.CancelRequestedAt)
	}
}

// Asking twice is not an error, and does not move the time of the first ask:
// that is when the person wanted it to stop.
func TestCancellingTwiceKeepsTheFirstRequest(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	r := createRun(t, s, f)
	claim(t, s, r.ID, "w1")

	if _, err := s.RequestRunCancel(t.Context(), r.ID); err != nil {
		t.Fatalf("first cancel: %v", err)
	}
	age(t, s, r.ID, "cancel_requested_at", 60)
	first := statusOf(t, s, r.ID).CancelRequestedAt

	second, err := s.RequestRunCancel(t.Context(), r.ID)
	if err != nil {
		t.Fatalf("second cancel: %v", err)
	}
	if second.CancelRequestedAt == nil || !second.CancelRequestedAt.Equal(*first) {
		t.Errorf("requested at %v after a second cancel, want the first, %v", second.CancelRequestedAt, first)
	}
}

func TestCancelOfAFinishedRunReturnsNothing(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	r := createRun(t, s, f)
	claim(t, s, r.ID, "w1")
	if _, err := s.FinishRun(t.Context(), db.FinishRunParams{
		ID: r.ID, Worker: "w1", Status: "succeeded", Output: ptr("done"),
	}); err != nil {
		t.Fatalf("finish: %v", err)
	}

	_, err := s.RequestRunCancel(t.Context(), r.ID)
	wantNoRow(t, err, "cancelling a finished run")
	if got := statusOf(t, s, r.ID); got.Status != "succeeded" || got.CancelRequestedAt != nil {
		t.Errorf("a finished run became %s, requested %v", got.Status, got.CancelRequestedAt)
	}
}

// --- the sweep ---

func TestListUnstartedRunsSkipsFreshAndStartedRuns(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	// An agent each: one agent's transcript has one writer.
	lost := createRun(t, s, f)
	fresh := runOf(t, s, f, insertAgent(t, s, f.team, "writer"))
	started := runOf(t, s, f, insertAgent(t, s, f.team, "auditor"))
	age(t, s, lost.ID, "created_at", 60)
	age(t, s, started.ID, "created_at", 60)
	claim(t, s, started.ID, "w1")

	got, err := s.ListUnstartedRuns(t.Context(), 30)
	if err != nil {
		t.Fatalf("ListUnstartedRuns: %v", err)
	}
	if !slices.Equal(got, []db.ListUnstartedRunsRow{{ID: lost.ID}}) {
		t.Errorf("unstarted = %v, want only the one queued for a minute (%s), not %s or %s",
			got, lost.ID, fresh.ID, started.ID)
	}
}

func TestTakeOverStaleRunsLeavesALiveRunAlone(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	r := createRun(t, s, f)
	claim(t, s, r.ID, "w1")

	got, err := s.TakeOverStaleRuns(t.Context(), 90)
	if err != nil || len(got) != 0 {
		t.Errorf("took %v, %v; want nothing from a live worker", got, err)
	}
}

// A run its worker left as it stopped is taken over at once; only that
// worker, and only while it runs, may leave it.
func TestARunLeftByItsWorkerIsTakenOverAtOnce(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	r := createRun(t, s, f)
	leave := func(worker string) int64 {
		t.Helper()
		n, err := s.LetGoOfRun(t.Context(), db.LetGoOfRunParams{ID: r.ID, Worker: worker, StaleSeconds: 90})
		if err != nil {
			t.Fatalf("LetGoOfRun: %v", err)
		}
		return n
	}
	if n := leave("w1"); n != 0 {
		t.Errorf("a run nobody runs was left: %d rows", n)
	}
	claim(t, s, r.ID, "w1")
	if n := leave("w2"); n != 0 {
		t.Errorf("another worker left it: %d rows", n)
	}
	if got, err := s.TakeOverStaleRuns(t.Context(), 90); err != nil || len(got) != 0 {
		t.Fatalf("took %v, %v before it was left", got, err)
	}
	if n := leave("w1"); n != 1 {
		t.Errorf("its worker left %d rows, want it", n)
	}
	if got, err := s.TakeOverStaleRuns(t.Context(), 90); err != nil || !slices.Equal(got, []db.TakeOverStaleRunsRow{{ID: r.ID}}) {
		t.Errorf("took %v, %v; want the run that was left", got, err)
	}
}

func TestTakeOverStaleRunsTakesAStalledRun(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	r := createRun(t, s, f)
	claim(t, s, r.ID, "w1")
	age(t, s, r.ID, "heartbeat_at", 120)

	got, err := s.TakeOverStaleRuns(t.Context(), 90)
	if err != nil || !slices.Equal(got, []db.TakeOverStaleRunsRow{{ID: r.ID}}) {
		t.Fatalf("took %v, %v; want the stalled run", got, err)
	}

	// Handed back to the queue, so whichever worker dequeues it can claim it:
	// naming the sweeper here would strand it when another worker dequeued it.
	if st := statusOf(t, s, r.ID).Status; st != "queued" {
		t.Errorf("status = %s after a takeover, want queued", st)
	}

	// The old worker's next heartbeat is how it learns, so it must fail now.
	_, err = s.HeartbeatRun(t.Context(), db.HeartbeatRunParams{ID: r.ID, Worker: "w1"})
	wantNoRow(t, err, "the old worker's heartbeat after a takeover")

	if row := claim(t, s, r.ID, "w3"); row.Worker == nil || *row.Worker != "w3" {
		t.Errorf("the worker that dequeued it holds %v, want w3", row.Worker)
	}
}

// The wall clock is the run's, not the attempt's: a run taken over five hours
// in has one hour left.
func TestATakenOverRunKeepsItsWallClock(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	r := createRun(t, s, f)
	claim(t, s, r.ID, "w1")
	age(t, s, r.ID, "started_at", 5*60*60)
	age(t, s, r.ID, "heartbeat_at", 120)

	if _, err := s.TakeOverStaleRuns(t.Context(), 90); err != nil {
		t.Fatalf("take over: %v", err)
	}

	left := claim(t, s, r.ID, "w2").RemainingSeconds
	if left > 60*60 || left < 60*60-60 {
		t.Errorf("remaining = %.0fs after a takeover five hours in, want about an hour", left)
	}
}

// Two sweeps at once must split stale runs, never share one. The first holds
// its takeover open; SKIP LOCKED means the second returns at once, empty.
func TestTakeOverStaleRunsHasOneWinner(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	r := createRun(t, s, f)
	claim(t, s, r.ID, "w1")
	age(t, s, r.ID, "heartbeat_at", 120)

	tx, err := s.pool.Begin(t.Context())
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()

	first, err := s.WithTx(tx).TakeOverStaleRuns(t.Context(), 90)
	if err != nil || len(first) != 1 {
		t.Fatalf("first sweep: %v, %v", first, err)
	}

	// Without SKIP LOCKED this would wait on tx forever; the deadline turns
	// that into a failure instead of a hung suite.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	second, err := s.TakeOverStaleRuns(ctx, 90)
	if err != nil || len(second) != 0 {
		t.Errorf("second sweep took %v, %v while the first held it; want nothing", second, err)
	}

	if err := tx.Commit(t.Context()); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if got := statusOf(t, s, r.ID); got.Status != "queued" || got.Worker != nil {
		t.Errorf("status %s, worker %v; want it handed back once", got.Status, got.Worker)
	}
	if again, err := s.TakeOverStaleRuns(t.Context(), 90); err != nil || len(again) != 0 {
		t.Errorf("a later sweep took %v, %v; a run handed back is not taken again", again, err)
	}
}

// --- who may see one ---

func insertDirectSession(t *testing.T, s *Store, teamID, userID uuid.UUID) uuid.UUID {
	t.Helper()

	sess, err := s.CreateDirectSession(t.Context(), db.CreateDirectSessionParams{TeamID: teamID, UserID: userID})
	if err != nil {
		t.Fatalf("CreateDirectSession: %v", err)
	}
	if sess.Kind != "direct" || sess.ChannelID != nil || sess.UserID == nil || *sess.UserID != userID {
		t.Fatalf("session = %s, channel %v, user %v; want direct, no channel, its user",
			sess.Kind, sess.ChannelID, sess.UserID)
	}
	return sess.ID
}

func TestSomeoneElsesDirectRunIsHidden(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	alice := insertUser(t, s, testIssuer, "alice")
	bob := insertUser(t, s, testIssuer, "bob")
	f.session = insertDirectSession(t, s, f.team, alice)
	r := createRun(t, s, f)

	see := func(viewer uuid.UUID, moderator bool) error {
		_, err := s.GetRunVisible(t.Context(), db.GetRunVisibleParams{
			ID: r.ID, TeamID: f.team, Viewer: viewer, Moderator: moderator,
		})
		return err
	}

	if err := see(alice, false); err != nil {
		t.Errorf("alice cannot see her own run: %v", err)
	}
	wantNoRow(t, see(bob, false), "bob reading alice's direct run")
	if err := see(bob, true); err != nil {
		t.Errorf("a moderator cannot see it: %v", err)
	}
}

func TestAGroupRunIsVisibleToTheTeamAndNoOneElse(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	other := newRunFixture(t, s, "billing")
	r := createRun(t, s, f)
	bob := insertUser(t, s, testIssuer, "bob")

	if _, err := s.GetRunVisible(t.Context(), db.GetRunVisibleParams{
		ID: r.ID, TeamID: f.team, Viewer: bob,
	}); err != nil {
		t.Errorf("a group session's run is hidden from the team: %v", err)
	}
	_, err := s.GetRunVisible(t.Context(), db.GetRunVisibleParams{
		ID: r.ID, TeamID: other.team, Viewer: bob, Moderator: true,
	})
	wantNoRow(t, err, "reading a run through another team's id")
}

func TestSomeoneElsesDirectSessionIsHidden(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	alice := insertUser(t, s, testIssuer, "alice")
	bob := insertUser(t, s, testIssuer, "bob")
	sess := insertDirectSession(t, s, f.team, alice)

	see := func(viewer uuid.UUID, moderator bool) error {
		_, err := s.GetSessionVisible(t.Context(), db.GetSessionVisibleParams{
			ID: sess, TeamID: f.team, Viewer: viewer, Moderator: moderator,
		})
		return err
	}

	if err := see(alice, false); err != nil {
		t.Errorf("alice cannot see her own session: %v", err)
	}
	wantNoRow(t, see(bob, false), "bob reading alice's direct session")
	if err := see(bob, true); err != nil {
		t.Errorf("a moderator cannot see it: %v", err)
	}
}

// --- what a run binds ---

func TestListGrantedMCPServersCarriesTheAllowList(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	github := insertServer(t, s, f.team, "github")
	linear := insertServer(t, s, f.team, "linear")
	insertServer(t, s, f.team, "ungranted")
	if _, err := s.pool.Exec(t.Context(), `
		INSERT INTO agent_mcp_servers (agent_id, mcp_server_id, team_id, allow)
		VALUES ($1, $2, $3, ARRAY['list_issues']), ($1, $4, $3, NULL)`,
		f.agent, github, f.team, linear); err != nil {
		t.Fatalf("grant: %v", err)
	}

	got, err := s.ListGrantedMCPServers(t.Context(), f.agent)
	if err != nil {
		t.Fatalf("ListGrantedMCPServers: %v", err)
	}
	if len(got) != 2 || got[0].McpServer.Name != "github" || got[1].McpServer.Name != "linear" {
		t.Fatalf("granted = %v, want github then linear and not the ungranted one", got)
	}
	if !slices.Equal(got[0].Allow, []string{"list_issues"}) || got[1].Allow != nil {
		t.Errorf("allow = %v and %v; want [list_issues] and every tool", got[0].Allow, got[1].Allow)
	}
}

// A run binds its MCP tools from what discovery recorded: the granted
// servers' tools, less what an allow-list leaves out, and never an
// ungranted server's.
func TestListGrantedMCPToolsIsWhatTheGrantsAllow(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	github := insertServer(t, s, f.team, "github")
	linear := insertServer(t, s, f.team, "linear")
	closed := insertServer(t, s, f.team, "closed")
	ungranted := insertServer(t, s, f.team, "ungranted")
	if _, err := s.pool.Exec(t.Context(), `
		INSERT INTO mcp_tools (mcp_server_id, team_id, name, description, input_schema) VALUES
		  ($1, $5, 'list_issues', 'List issues', '{"type":"object","properties":{"repo":{"type":"string"}}}'),
		  ($1, $5, 'delete_repo', 'Delete a repository', '{"type":"object"}'),
		  ($2, $5, 'search', 'Search Linear', '{"type":"object"}'),
		  ($3, $5, 'anything', '', '{"type":"object"}'),
		  ($4, $5, 'secret', '', '{"type":"object"}')`,
		github, linear, closed, ungranted, f.team); err != nil {
		t.Fatalf("tools: %v", err)
	}
	if _, err := s.pool.Exec(t.Context(), `
		INSERT INTO agent_mcp_servers (agent_id, mcp_server_id, team_id, allow)
		VALUES ($1, $2, $3, ARRAY['list_issues']), ($1, $4, $3, NULL), ($1, $5, $3, ARRAY['not_offered'])`,
		f.agent, github, f.team, linear, closed); err != nil {
		t.Fatalf("grant: %v", err)
	}

	got, err := s.ListGrantedMCPTools(t.Context(), f.agent)
	if err != nil {
		t.Fatalf("ListGrantedMCPTools: %v", err)
	}
	byServer := map[uuid.UUID][]string{}
	for _, r := range got {
		byServer[r.McpServerID] = append(byServer[r.McpServerID], r.Name)
	}
	if len(got) != 2 || !slices.Equal(byServer[github], []string{"list_issues"}) || !slices.Equal(byServer[linear], []string{"search"}) {
		t.Fatalf("tools = %v, want github's list_issues and linear's search alone", byServer)
	}
	for _, r := range got {
		if r.Name == "list_issues" && (r.Description != "List issues" || !strings.Contains(string(r.InputSchema), `"repo"`)) {
			t.Errorf("list_issues came back as %q with %s", r.Description, r.InputSchema)
		}
	}
}

func TestListGrantedSkillsReadsTheBodyOfOnlyThoseGranted(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	review := insertSkill(t, s, f.team, "review")
	insertSkill(t, s, f.team, "ungranted")
	mustGrant(t, grantSkill(t, s, f.team, f.agent, review))

	got, err := s.ListGrantedSkills(t.Context(), f.agent)
	if err != nil {
		t.Fatalf("ListGrantedSkills: %v", err)
	}
	if len(got) != 1 || got[0].Name != "review" || got[0].Body != "# body" {
		t.Errorf("granted = %v, want review with its body", got)
	}
}

// --- a session's runs ---

func runIDs(rows []db.Run) []uuid.UUID {
	out := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		out[i] = r.ID
	}
	return out
}

func TestASessionListsItsTopLevelRunsNewestFirst(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	first := mustInsertRun(t, s, f.root())
	second := mustInsertRun(t, s, f.root())
	mustInsertRun(t, s, f.child(first, "call-1"))
	age(t, s, first, "created_at", 60)

	elsewhere := f
	elsewhere.session = insertSession(t, s, f.team)
	mustInsertRun(t, s, elsewhere.root())

	rows, err := s.ListRunsBySession(t.Context(), db.ListRunsBySessionParams{SessionID: f.session, PageSize: 10})
	if err != nil {
		t.Fatalf("ListRunsBySession: %v", err)
	}
	if got, want := runIDs(rows), []uuid.UUID{second, first}; !slices.Equal(got, want) {
		t.Errorf("listed %v, want %v: the two top-level runs of this session, newest first", got, want)
	}
}

// Runs started in the same instant still page once each: the id breaks the tie.
func TestASessionsRunsPageWithoutRepeatsOrGaps(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	var made []uuid.UUID
	for range 5 {
		made = append(made, mustInsertRun(t, s, f.root()))
	}
	if _, err := s.pool.Exec(t.Context(), `UPDATE runs SET created_at = '2026-10-21T10:00:00Z' WHERE session_id = $1`, f.session); err != nil {
		t.Fatalf("same instant: %v", err)
	}

	var seen []uuid.UUID
	params := db.ListRunsBySessionParams{SessionID: f.session, PageSize: 2}
	for page := 0; page < 5; page++ {
		rows, err := s.ListRunsBySession(t.Context(), params)
		if err != nil {
			t.Fatalf("ListRunsBySession: %v", err)
		}
		if len(rows) == 0 {
			break
		}
		seen = append(seen, runIDs(rows)...)
		last := rows[len(rows)-1]
		params.UseCursor, params.AfterCreatedAt, params.AfterID = true, last.CreatedAt, last.ID
	}

	slices.SortFunc(made, func(a, b uuid.UUID) int { return -slices.Compare(a[:], b[:]) })
	if !slices.Equal(seen, made) {
		t.Errorf("paged %v, want each of %v once, by id descending", seen, made)
	}
}

// --- a team's run history ---

func listTeamRuns(t *testing.T, s *Store, p db.ListRunsByTeamParams) []uuid.UUID {
	t.Helper()

	if p.PageSize == 0 {
		p.PageSize = 50
	}
	rows, err := s.ListRunsByTeam(t.Context(), p)
	if err != nil {
		t.Fatalf("ListRunsByTeam: %v", err)
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	return ids
}

// inState gives a run what its status requires: a worker and a heartbeat
// while it runs, a finish time once it has ended, and an error when it failed.
func inState(r run, status string) run {
	r.status = status
	switch status {
	case "running":
		r.worker, r.heartbeat = ptr("worker-1"), true
	case "succeeded", "cancelled":
		r.finished = true
	case "failed":
		r.finished, r.err = true, ptr("it broke")
	}
	return r
}

// rootAt inserts a root run in the fixture's session, created seconds ago on
// the database's clock, so order never rests on two inserts' microseconds.
func rootAt(t *testing.T, s *Store, f runFixture, status string, secondsAgo int) uuid.UUID {
	t.Helper()

	id := mustInsertRun(t, s, inState(f.root(), status))
	age(t, s, id, "created_at", secondsAgo)
	return id
}

// A delegate's run is in its parent's trace, not the history, and another
// team's runs are not in this one's at all.
func TestTheTeamsRunsAreItsRootRunsNewestFirst(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	other := newRunFixture(t, s, "elsewhere")

	older := rootAt(t, s, f, "succeeded", 60)
	newer := rootAt(t, s, f, "running", 10)
	mustInsertRun(t, s, inState(f.child(newer, "call-1"), "running"))
	rootAt(t, s, other, "succeeded", 5)

	got := listTeamRuns(t, s, db.ListRunsByTeamParams{TeamID: f.team, Moderator: true})
	if !slices.Equal(got, []uuid.UUID{newer, older}) {
		t.Errorf("listed %v, want [newer older] = [%s %s]", got, newer, older)
	}
}

// The history follows the session rule: a direct session's runs are its
// participant's and a moderator's, and nobody else's.
func TestAnotherPersonsDirectRunIsNotInTheHistory(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")
	asha := insertUser(t, s, "dev", "asha")
	bala := insertUser(t, s, "dev", "bala")

	direct, err := s.CreateDirectSession(t.Context(), db.CreateDirectSessionParams{TeamID: f.team, UserID: asha})
	if err != nil {
		t.Fatalf("CreateDirectSession: %v", err)
	}
	private := f.root()
	private.session = direct.ID
	privateID := mustInsertRun(t, s, private)
	shared := rootAt(t, s, f, "queued", 30)

	for name, tc := range map[string]struct {
		viewer    uuid.UUID
		moderator bool
		want      []uuid.UUID
	}{
		"its participant":  {asha, false, []uuid.UUID{privateID, shared}},
		"another member":   {bala, false, []uuid.UUID{shared}},
		"a moderator":      {bala, true, []uuid.UUID{privateID, shared}},
		"no viewer at all": {uuid.Nil, false, []uuid.UUID{shared}},
	} {
		got := listTeamRuns(t, s, db.ListRunsByTeamParams{TeamID: f.team, Viewer: tc.viewer, Moderator: tc.moderator})
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: listed %v, want %v", name, got, tc.want)
		}
	}
}

func TestTheRunHistoryFilters(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")

	failedOld := rootAt(t, s, f, "failed", 3600)
	succeeded := rootAt(t, s, f, "succeeded", 120)
	failedNew := rootAt(t, s, f, "failed", 60)
	hub := rootAt(t, s, f, "running", 30)
	if _, err := s.pool.Exec(t.Context(), `UPDATE runs SET hub = true WHERE id = $1`, hub); err != nil {
		t.Fatalf("mark hub: %v", err)
	}
	if _, err := s.pool.Exec(t.Context(), `UPDATE runs SET builder = true WHERE id = $1`, succeeded); err != nil {
		t.Fatalf("mark builder: %v", err)
	}

	var since time.Time
	if err := s.pool.QueryRow(t.Context(), `SELECT now() - interval '10 minutes'`).Scan(&since); err != nil {
		t.Fatalf("since: %v", err)
	}

	all := []uuid.UUID{hub, failedNew, succeeded, failedOld}
	for name, tc := range map[string]struct {
		p    db.ListRunsByTeamParams
		want []uuid.UUID
	}{
		// pgx sends a nil slice as NULL, not as an empty array. The query
		// must read both as no filter, or every unfiltered list is empty.
		"a nil statuses":              {db.ListRunsByTeamParams{Statuses: nil}, all},
		"an empty statuses":           {db.ListRunsByTeamParams{Statuses: []string{}}, all},
		"one status":                  {db.ListRunsByTeamParams{Statuses: []string{"failed"}}, []uuid.UUID{failedNew, failedOld}},
		"two statuses":                {db.ListRunsByTeamParams{Statuses: []string{"failed", "succeeded"}}, []uuid.UUID{failedNew, succeeded, failedOld}},
		"a status none have":          {db.ListRunsByTeamParams{Statuses: []string{"cancelled"}}, []uuid.UUID{}},
		"since":                       {db.ListRunsByTeamParams{Since: &since}, []uuid.UUID{hub, failedNew, succeeded}},
		"the hub's":                   {db.ListRunsByTeamParams{FilterHub: true, Hub: true}, []uuid.UUID{hub}},
		"not the hub's":               {db.ListRunsByTeamParams{FilterHub: true, Hub: false}, []uuid.UUID{failedNew, succeeded, failedOld}},
		"hub unset ignores the value": {db.ListRunsByTeamParams{FilterHub: false, Hub: true}, all},
		"the builder's":               {db.ListRunsByTeamParams{FilterBuilder: true, Builder: true}, []uuid.UUID{succeeded}},
		"not the builder's":           {db.ListRunsByTeamParams{FilterBuilder: true, Builder: false}, []uuid.UUID{hub, failedNew, failedOld}},
		"builder unset ignores it":    {db.ListRunsByTeamParams{FilterBuilder: false, Builder: true}, all},
		"all at once": {
			db.ListRunsByTeamParams{Statuses: []string{"failed"}, Since: &since, FilterHub: true, Hub: false},
			[]uuid.UUID{failedNew},
		},
	} {
		tc.p.TeamID, tc.p.Moderator = f.team, true
		got := listTeamRuns(t, s, tc.p)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: listed %v, want %v", name, got, tc.want)
		}
	}
}

// A page ends where the next begins, with nothing skipped or repeated, even
// when two runs share a created_at.
func TestTheRunHistoryPagesWithoutGapsOrRepeats(t *testing.T) {
	t.Parallel()

	s := queryStore(t)
	f := newRunFixture(t, s, "platform")

	want := make([]uuid.UUID, 0, 5)
	for range 5 {
		want = append(want, mustInsertRun(t, s, f.root()))
	}
	if _, err := s.pool.Exec(t.Context(),
		`UPDATE runs SET created_at = date_trunc('second', now()) WHERE team_id = $1`, f.team); err != nil {
		t.Fatalf("tie: %v", err)
	}
	slices.SortFunc(want, func(a, b uuid.UUID) int { return -slices.Compare(a[:], b[:]) })

	var got []uuid.UUID
	p := db.ListRunsByTeamParams{TeamID: f.team, Moderator: true, PageSize: 2}
	for page := 0; page < 5; page++ {
		rows, err := s.ListRunsByTeam(t.Context(), p)
		if err != nil {
			t.Fatalf("ListRunsByTeam: %v", err)
		}
		for _, r := range rows {
			got = append(got, r.ID)
		}
		if len(rows) < 2 {
			break
		}
		last := rows[len(rows)-1]
		p.UseCursor, p.AfterCreatedAt, p.AfterID = true, last.CreatedAt, last.ID
	}
	if !slices.Equal(got, want) {
		t.Errorf("paged %v, want %v", got, want)
	}
}
