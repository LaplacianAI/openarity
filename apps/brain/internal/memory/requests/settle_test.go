package requests

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/proposals"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// ownerLocks is the owner's locks of memories taken, or waited on, in this
// test's database.
const ownerLocks = `SELECT count(*) FROM pg_locks
	WHERE locktype = 'advisory' AND classid::int = hashtext('memories') AND granted = $1
	  AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`

// waitForLockWaiters waits for n transactions to wait on an owner's lock,
// and fails when they never do: nothing then took it.
func (w *world) waitForLockWaiters(t *testing.T, n int) {
	t.Helper()
	eventually(t, fmt.Sprintf("%d waiting on the owner's lock", n), func() bool { return w.count(t, ownerLocks, false) >= n })
}

// waitForRowWaiters waits for n transactions to wait on a lock while running
// a statement on a table.
func (w *world) waitForRowWaiters(t *testing.T, table string, n int, what string) {
	t.Helper()
	eventually(t, what, func() bool {
		return w.count(t, `SELECT count(*) FROM pg_stat_activity
			WHERE wait_event_type = 'Lock' AND datname = current_database() AND query ILIKE '%' || $1::text || '%'`, table) >= n
	})
}

// Two workers finishing one request finish it once: one proposal.
func TestTwoWorkersFinishOnce(t *testing.T) {
	w := newWorld(t)
	id := w.ask(t, "team", "Deploys freeze on Fridays.", false)
	w.answers(t, keep(relationNew, "Deploys freeze on Fridays.", ""))
	o, err := w.sorter.Sort(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := w.sorter.Finish(t.Context(), id, o); err != nil {
				t.Errorf("finish: %v", err)
			}
		})
	}
	wg.Wait()
	var n int
	w.scan(t, &n, `SELECT count(*) FROM improvement_proposals WHERE memory_request_id = $1`, id)
	if n != 1 {
		t.Errorf("%d proposals, want 1", n)
	}
	// Sorting it again finds it done, and asks nothing.
	if o, err := w.sorter.Sort(t.Context(), id); err != nil || !o.Done {
		t.Errorf("sorting a finished request = %+v, %v; want done", o, err)
	}
}

// The memory a request replaces is read again as it is finished: one
// dropped meanwhile is not edited, and the request is refused.
func TestATargetChangedMeanwhileIsRefused(t *testing.T) {
	w := newWorld(t)
	old := w.remember(t, memory.Owner{Scope: memory.Team}, "Prod runs on GCP.")
	id := w.ask(t, "team", "Prod moved to GKE.", false)
	w.answers(t, keep(relationReplaces, "Prod runs on GKE.", "m1"))
	o, err := w.sorter.Sort(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if err := memory.New(w.store).Drop(t.Context(), w.team, old, w.user); err != nil {
		t.Fatal(err)
	}
	if err := w.sorter.Finish(t.Context(), id, o); err != nil {
		t.Fatal(err)
	}
	if f := w.finished(t, id); f.Status != "refused" || f.Reason == nil || !strings.Contains(*f.Reason, "changed since") {
		t.Errorf("finished = %+v, want refused for a target changed since", f)
	}
}

// Finishing holds to the same rules whatever outcome it is handed: an
// outcome that deletes for a request that is not a correction deletes
// nothing, and memory turned off since sorting keeps nothing.
func TestFinishingHoldsItsOwnRules(t *testing.T) {
	w := newWorld(t)
	own := w.remember(t, memory.Owner{Scope: memory.User, UserID: w.user}, "Priya works in UTC.")
	id := w.ask(t, "user", "We talked about time zones.", false)
	if err := w.sorter.Finish(t.Context(), id, Outcome{Relation: relationCorrects, Target: &own}); err != nil {
		t.Fatal(err)
	}
	var n int
	w.scan(t, &n, `SELECT count(*) FROM memories WHERE id = $1`, own)
	if f := w.finished(t, id); f.Status != "refused" || n != 1 {
		t.Errorf("finished = %+v, %d left; want refused and the memory kept", f, n)
	}

	later := w.ask(t, "team", "Prod runs on GKE.", false)
	w.answers(t, keep(relationNew, "Prod runs on GKE.", ""))
	o, err := w.sorter.Sort(t.Context(), later)
	if err != nil {
		t.Fatal(err)
	}
	w.exec(t, `UPDATE team_settings SET memory = false WHERE team_id = $1`, w.team)
	if err := w.sorter.Finish(t.Context(), later, o); err != nil {
		t.Fatal(err)
	}
	if f := w.finished(t, later); f.Status != "refused" || f.Reason == nil || !strings.Contains(*f.Reason, "memory is off") {
		t.Errorf("finished = %+v, want refused with memory off", f)
	}
}

// A correction deletes a memory only when it carried no text: one that said
// what is true is never turned into a delete, and a bare "forget" is never
// turned into an edit, whatever the model answers.
func TestACorrectionDeletesOnlyWhenItCarriedNoText(t *testing.T) {
	w := newWorld(t)
	own := w.remember(t, memory.Owner{Scope: memory.User, UserID: w.user}, "Priya works in UTC.")
	for name, c := range map[string]struct {
		text    string
		verdict Verdict
		reason  string
	}{
		"a correction with a fact, blanked": {"Priya works in IST now.", keep(relationCorrects, "", "m1"), "gave a fact to keep"},
		"a bare forget, given text":         {"", keep(relationCorrects, "Priya works in PST.", "m1"), "gave no fact to keep"},
		"a bare forget, made a new one":     {"", keep(relationNew, "", ""), "without saying which"},
		"a bare forget, made a replacement": {"", keep(relationReplaces, "", "m1"), "without saying which"},
	} {
		id := w.ask(t, "user", c.text, true)
		w.answers(t, c.verdict)
		w.sort(t, id)
		if f := w.finished(t, id); f.Status != "refused" || f.Reason == nil || !strings.Contains(*f.Reason, c.reason) {
			t.Errorf("%s: finished = %+v, want refused: %s", name, f, c.reason)
		}
	}
	// Finishing alone holds to it too.
	id := w.ask(t, "user", "Priya works in IST now.", true)
	if err := w.sorter.Finish(t.Context(), id, Outcome{Relation: relationCorrects, Target: &own}); err != nil {
		t.Fatal(err)
	}
	var n int
	w.scan(t, &n, `SELECT count(*) FROM memories WHERE id = $1 AND text = 'Priya works in UTC.'`, own)
	if f := w.finished(t, id); f.Status != "refused" || n != 1 {
		t.Errorf("finish alone: %+v, %d left; want refused and the memory as it was", f, n)
	}
}

// Requests for one fact sorted before any was proposed, then finished at
// once, make one proposal: the rest are its duplicates.
func TestOneFactAskedAtOnceIsProposedOnce(t *testing.T) {
	w := newWorld(t)
	var ids []uuid.UUID
	var outcomes []Outcome
	for range 4 {
		id := w.ask(t, "team", "Deploys freeze on Fridays.", false)
		w.answers(t, keep(relationNew, "Deploys freeze on Fridays.", ""))
		o, err := w.sorter.Sort(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		ids, outcomes = append(ids, id), append(outcomes, o)
	}
	// The owner's lock held while all four start, so all four are at the
	// point of proposing at once when it is let go.
	var wg sync.WaitGroup
	if err := w.store.InTx(t.Context(), func(q *db.Queries) error {
		if err := q.LockMemoryOwner(t.Context(), db.LockMemoryOwnerParams{TeamID: w.team, Scope: "team"}); err != nil {
			return err
		}
		for i := range ids {
			wg.Go(func() {
				if err := w.sorter.Finish(t.Context(), ids[i], outcomes[i]); err != nil {
					t.Errorf("finish: %v", err)
				}
			})
		}
		w.waitForLockWaiters(t, len(ids))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	var proposal uuid.UUID
	w.scan(t, &proposal, `SELECT id FROM improvement_proposals WHERE team_id = $1`, w.team)
	dups := 0
	for _, id := range ids {
		f := w.finished(t, id)
		if f.Status == "duplicate" && f.Proposal != nil && *f.Proposal == proposal {
			dups++
		}
	}
	if dups != 3 {
		t.Errorf("%d duplicates of the one proposal, want 3", dups)
	}
}

// A duplicate of what is gone by the time it is finished, a memory dropped
// or a proposal rejected, is proposed as new rather than lost.
func TestADuplicateOfWhatIsGoneIsNew(t *testing.T) {
	w := newWorld(t)
	old := w.remember(t, memory.Owner{Scope: memory.Team}, "Prod runs on GKE.")
	id := w.ask(t, "team", "Prod is on GKE.", false)
	w.answers(t, keep(relationDuplicate, "Prod runs on GKE.", "m1"))
	o, err := w.sorter.Sort(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if err := memory.New(w.store).Drop(t.Context(), w.team, old, w.user); err != nil {
		t.Fatal(err)
	}
	if err := w.sorter.Finish(t.Context(), id, o); err != nil {
		t.Fatal(err)
	}
	f := w.finished(t, id)
	if f.Status != "proposed" {
		t.Fatalf("a duplicate of a dropped memory: %+v, want proposed", f)
	}

	// Another waits too, which the rejected one is not.
	other := w.ask(t, "team", "Deploys freeze on Fridays.", false)
	w.answers(t, keep(relationNew, "Deploys freeze on Fridays.", ""))
	w.sort(t, other)

	// Newest first: p1 is the other, p2 the one rejected below.
	again := w.ask(t, "team", "Prod is on GKE, really.", false)
	w.answers(t, keep(relationDuplicate, "Prod runs on GKE.", "p2"))
	o, err = w.sorter.Sort(t.Context(), again)
	if err != nil {
		t.Fatal(err)
	}
	w.exec(t, `UPDATE improvement_proposals SET status = 'rejected', decided_by = $2, decided_at = now() WHERE id = $1`, *f.Proposal, w.user)
	if err := w.sorter.Finish(t.Context(), again, o); err != nil {
		t.Fatal(err)
	}
	if g := w.finished(t, again); g.Status != "proposed" || g.Proposal == nil || *g.Proposal == *f.Proposal {
		t.Errorf("a duplicate of a rejected proposal: %+v, want a proposal of its own", g)
	}
}

// A request for what a memory already says, kept or approved since it was
// sorted, is its duplicate: a proposal approved meanwhile makes no second
// card.
func TestAFactApprovedMeanwhileIsADuplicate(t *testing.T) {
	w := newWorld(t)
	first := w.ask(t, "team", "Deploys freeze on Fridays.", false)
	w.answers(t, keep(relationNew, "Deploys freeze on Fridays.", ""))
	w.sort(t, first)
	proposal := *w.finished(t, first).Proposal

	again := w.ask(t, "team", "No deploys on Friday.", false)
	w.answers(t, keep(relationDuplicate, "Deploys freeze on Fridays.", "p1"))
	o, err := w.sorter.Sort(t.Context(), again)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := proposals.NewDecider(w.store, nil, nil).WithClock(func() time.Time { return today }).
		Decide(t.Context(), w.team, proposal, w.user, proposals.ActionApprove); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if err := w.sorter.Finish(t.Context(), again, o); err != nil {
		t.Fatal(err)
	}
	var kept uuid.UUID
	w.scan(t, &kept, `SELECT id FROM memories WHERE team_id = $1 AND status = 'active'`, w.team)
	if f := w.finished(t, again); f.Status != "duplicate" || f.DuplicateOf == nil || *f.DuplicateOf != kept {
		t.Errorf("finished = %+v, want a duplicate of the approved memory %s", f, kept)
	}
	var n int
	w.scan(t, &n, `SELECT count(*) FROM improvement_proposals WHERE team_id = $1`, w.team)
	if n != 1 {
		t.Errorf("%d proposals, want the one approved", n)
	}
}

// A person's own requests for one fact finished at once keep one memory.
func TestYourOwnFactAskedAtOnceIsKeptOnce(t *testing.T) {
	w := newWorld(t)
	var ids []uuid.UUID
	var outcomes []Outcome
	for range 4 {
		id := w.ask(t, "user", "I work in IST.", false)
		w.answers(t, keep(relationNew, "Priya works in IST.", ""))
		o, err := w.sorter.Sort(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		ids, outcomes = append(ids, id), append(outcomes, o)
	}
	var wg sync.WaitGroup
	if err := w.store.InTx(t.Context(), func(q *db.Queries) error {
		if err := q.LockMemoryOwner(t.Context(), db.LockMemoryOwnerParams{TeamID: w.team, Scope: "user", UserID: &w.user}); err != nil {
			return err
		}
		for i := range ids {
			wg.Go(func() {
				if err := w.sorter.Finish(t.Context(), ids[i], outcomes[i]); err != nil {
					t.Errorf("finish: %v", err)
				}
			})
		}
		w.waitForLockWaiters(t, len(ids))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	var n int
	w.scan(t, &n, `SELECT count(*) FROM memories WHERE team_id = $1`, w.team)
	if n != 1 {
		t.Errorf("%d memories kept, want 1", n)
	}
}

// The same is the same text, both always or neither, and the same last
// day; a memory that has ended is not the same as one asked for now.
func TestTheSameIsTheSameInEveryWay(t *testing.T) {
	w := newWorld(t)
	team := memory.Owner{Scope: memory.Team}
	ended := w.remember(t, team, "Deploys freeze on Fridays.")
	w.exec(t, `UPDATE memories SET valid_until = '2026-12-01' WHERE id = $1`, ended)
	for name, c := range map[string]struct {
		always bool
		until  string
	}{
		"the one that ended, asked again": {false, ""},
		"always":                          {true, ""},
		"with a last day":                 {false, "2026-12-31"},
	} {
		id := w.ask(t, "team", "Deploys freeze on Fridays.", false)
		w.exec(t, `UPDATE memory_requests SET always = $2 WHERE id = $1`, id, c.always)
		v := keep(relationNew, "Deploys freeze on Fridays.", "")
		v.ValidUntil = c.until
		w.answers(t, v)
		w.sort(t, id)
		if f := w.finished(t, id); f.Status != "proposed" {
			t.Errorf("%s: finished = %+v, want proposed, not the same", name, f)
		}
	}
	// The same in every way, asked again, is the one waiting.
	again := w.ask(t, "team", "deploys  FREEZE on fridays.", false)
	w.exec(t, `UPDATE memory_requests SET always = true WHERE id = $1`, again)
	w.answers(t, keep(relationNew, "deploys  FREEZE on fridays.", ""))
	w.sort(t, again)
	if f := w.finished(t, again); f.Status != "duplicate" || f.Proposal == nil {
		t.Errorf("the same again: %+v, want the duplicate of one waiting", f)
	}
}

// A duplicate whose memory is gone, with no text of the model's, is kept in
// the request's own words rather than lost.
func TestADuplicateWithNoTextFallsBackToTheRequest(t *testing.T) {
	w := newWorld(t)
	old := w.remember(t, memory.Owner{Scope: memory.Team}, "Prod runs on GKE.")
	id := w.ask(t, "team", "Prod is on GKE.", false)
	w.answers(t, keep(relationDuplicate, "", "m1"))
	o, err := w.sorter.Sort(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if err := memory.New(w.store).Drop(t.Context(), w.team, old, w.user); err != nil {
		t.Fatal(err)
	}
	if err := w.sorter.Finish(t.Context(), id, o); err != nil {
		t.Fatal(err)
	}
	f := w.finished(t, id)
	var text string
	w.scan(t, &text, `SELECT after -> 'memory' ->> 'text' FROM improvement_proposals WHERE id = $1`, *f.Proposal)
	if f.Status != "proposed" || text != "Prod is on GKE." {
		t.Errorf("finished = %+v with %q, want proposed in the request's words", f, text)
	}
}

// A guest's correction deletes none of their memories, and someone who
// leaves the team takes their own requests with them, not the team's.
func TestAGuestDeletesNothingAndALeaverTakesTheirOwn(t *testing.T) {
	w := newWorld(t)
	own := w.remember(t, memory.Owner{Scope: memory.User, UserID: w.user}, "Priya works in UTC.")
	w.exec(t, `UPDATE team_members SET role = 'guest' WHERE team_id = $1 AND user_id = $2`, w.team, w.user)
	id := w.ask(t, "user", "", true)
	w.answers(t, keep(relationCorrects, "", "m1"))
	w.sort(t, id)
	var n int
	w.scan(t, &n, `SELECT count(*) FROM memories WHERE id = $1`, own)
	if f := w.finished(t, id); f.Status != "refused" || f.Reason == nil || !strings.Contains(*f.Reason, memory.WriteAction) || n != 1 {
		t.Errorf("a guest's correction: %+v, %d left; want refused and the memory kept", f, n)
	}

	mine := w.ask(t, "user", "I work in IST.", false)
	team := w.ask(t, "team", "Prod runs on GKE.", false)
	if err := w.store.RemoveMember(t.Context(), w.team, w.user); err != nil {
		t.Fatal(err)
	}
	var left, kept int
	w.scan(t, &left, `SELECT count(*) FROM memory_requests WHERE id = $1`, mine)
	w.scan(t, &kept, `SELECT count(*) FROM memory_requests WHERE id = $1`, team)
	if left != 0 || kept != 1 {
		t.Errorf("after leaving: own requests %d, team's %d; want 0 and 1", left, kept)
	}
}

// A memory that has ended is not listed for the model, and one that ended
// by the time a request repeating it is finished is not repeated: the
// request is taken as new, and held to its own last day, passed too.
func TestADuplicateOfAnEndedMemoryIsNew(t *testing.T) {
	w := newWorld(t)
	team := memory.Owner{Scope: memory.Team}
	ended := w.remember(t, team, "Deploys froze for the audit.")
	w.exec(t, `UPDATE memories SET valid_until = '2026-12-04' WHERE id = $1`, ended)
	ending := w.remember(t, team, "Deploys freeze on Fridays.")
	w.exec(t, `UPDATE memories SET valid_until = '2026-12-05' WHERE id = $1`, ending)

	id := w.ask(t, "team", "Deploys freeze on Fridays.", false)
	v := keep(relationDuplicate, "Deploys freeze on Fridays.", "m1")
	v.ValidUntil = "2026-12-05"
	w.answers(t, v)
	o, err := w.sorter.Sort(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got := w.model.asked[0].Messages[0].Content[0].Text; strings.Contains(got, "audit") || !strings.Contains(got, "m1: Deploys freeze on Fridays. (until 2026-12-05)") {
		t.Errorf("the model was told:\n%s\nwant only the one that holds, with its day", got)
	}
	// Finished the next day, what it repeats has ended.
	next := w.sorter.WithClock(func() time.Time { return today.Add(24 * time.Hour) })
	if err := next.Finish(t.Context(), id, o); err != nil {
		t.Fatal(err)
	}
	if f := w.finished(t, id); f.Status != "refused" || f.Reason == nil || !strings.Contains(*f.Reason, "has passed") {
		t.Errorf("a duplicate of an ended memory: %+v, want taken as new and refused for its passed day", f)
	}
}

// West of UTC the team's day lags: a memory whose last day is the team's
// today has ended on UTC's, which memories are read by. Finished then, a
// request repeating it is new, and one sorted then is not shown it.
func TestWestOfUTCAMemoryEndingTheTeamsDayHasEnded(t *testing.T) {
	w := newWorld(t)
	w.exec(t, `UPDATE team_settings SET timezone = 'America/Los_Angeles' WHERE team_id = $1`, w.team)
	ending := w.remember(t, memory.Owner{Scope: memory.Team}, "Deploys freeze on Fridays.")
	w.exec(t, `UPDATE memories SET valid_until = '2026-12-05' WHERE id = $1`, ending)
	// 20:00 UTC on the 5th is noon on the 5th in Los Angeles: both days agree.
	noon := w.sorter.WithClock(func() time.Time { return time.Date(2026, 12, 5, 20, 0, 0, 0, time.UTC) })
	// 03:00 UTC on the 6th is still the 5th in Los Angeles.
	evening := w.sorter.WithClock(func() time.Time { return time.Date(2026, 12, 6, 3, 0, 0, 0, time.UTC) })

	id := w.ask(t, "team", "Deploys freeze on Fridays.", false)
	v := keep(relationDuplicate, "Deploys freeze on Fridays.", "m1")
	v.ValidUntil = "2026-12-05"
	w.answers(t, v)
	o, err := noon.Sort(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if err := evening.Finish(t.Context(), id, o); err != nil {
		t.Fatal(err)
	}
	if f := w.finished(t, id); f.Status != "refused" || f.Reason == nil || !strings.Contains(*f.Reason, "has passed") {
		t.Errorf("a duplicate of a memory ended on UTC's day: %+v, want taken as new and refused for its passed day", f)
	}

	later := w.ask(t, "team", "Prod runs on GKE.", false)
	w.answers(t, keep(relationNew, "Prod runs on GKE.", ""))
	if _, err := evening.Sort(t.Context(), later); err != nil {
		t.Fatal(err)
	}
	if got := w.model.asked[1].Messages[0].Content[0].Text; strings.Contains(got, "Deploys freeze") {
		t.Errorf("the model was shown a memory ended on UTC's day:\n%s", got)
	}
}

// A duplicate the model names is not one when the two differ in always or
// in their last day: the request is new.
func TestADuplicateDifferingInAlwaysOrLastDayIsNew(t *testing.T) {
	w := newWorld(t)
	w.remember(t, memory.Owner{Scope: memory.Team}, "Prod runs on GKE.")
	always := w.ask(t, "team", "Every prompt should know prod runs on GKE.", false)
	w.exec(t, `UPDATE memory_requests SET always = true WHERE id = $1`, always)
	w.answers(t, keep(relationDuplicate, "Prod runs on GKE.", "m1"))
	w.sort(t, always)
	if f := w.finished(t, always); f.Status != "proposed" {
		t.Errorf("always where the memory is not: %+v, want proposed", f)
	}

	dated := w.ask(t, "team", "Prod runs on GKE until the move.", false)
	v := keep(relationDuplicate, "Prod runs on GKE.", "m1")
	v.ValidUntil = "2026-12-31"
	w.answers(t, v)
	w.sort(t, dated)
	if f := w.finished(t, dated); f.Status != "proposed" {
		t.Errorf("a last day the memory has not: %+v, want proposed", f)
	}

	// Nor is one waiting with other flags: p1, the dated one, is newest.
	again := w.ask(t, "team", "Prod runs on GKE, always.", false)
	w.exec(t, `UPDATE memory_requests SET always = true WHERE id = $1`, again)
	v = keep(relationDuplicate, "Prod runs on GKE.", "p1")
	v.ValidUntil = "2026-12-31"
	w.answers(t, v)
	w.sort(t, again)
	if w.finished(t, dated).Proposal == nil {
		t.Fatal("the dated request made no proposal")
	}
	if f := w.finished(t, again); f.Status != "proposed" {
		t.Errorf("always where the one waiting is not: %+v, want proposed", f)
	}
}

// Finishing a person's own memory takes memory's locks in memory's order:
// the person's membership before the owner's. Held up on the membership, as
// a removal holds it, it holds no owner's lock yet, so the two cannot
// deadlock over it.
func TestYourOwnIsHeldInMemorysLockOrder(t *testing.T) {
	w := newWorld(t)
	id := w.ask(t, "user", "I work in IST.", false)
	w.answers(t, keep(relationNew, "Priya works in IST.", ""))
	o, err := w.sorter.Sort(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := w.raw.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	if _, err := tx.Exec(t.Context(), `SELECT 1 FROM team_members WHERE team_id = $1 AND user_id = $2 FOR UPDATE`, w.team, w.user); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- w.sorter.Finish(context.WithoutCancel(t.Context()), id, o) }()

	w.waitForRowWaiters(t, "team_members", 1, "finishing waits on the membership")
	if w.count(t, ownerLocks, true) != 0 {
		t.Error("finishing held the owner's lock while it waited on the membership")
	}
	if w.count(t, `SELECT count(*) FROM pg_locks l JOIN pg_class c ON c.oid = l.relation
		WHERE c.relname = 'memory_requests' AND l.mode = 'RowShareLock' AND l.granted
		  AND l.database = (SELECT oid FROM pg_database WHERE datname = current_database())`) != 0 {
		t.Error("finishing held its request while it waited on the membership")
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if f := w.finished(t, id); f.Status != "kept" {
		t.Errorf("finished = %+v, want kept", f)
	}
}

// A person removed while their request is finished: the removal and the
// finish meet on the membership first, so neither holds a lock the other
// waits on, and the finish leaves the request the removal deleted.
func TestARemovalAndAFinishDoNotDeadlock(t *testing.T) {
	w := newWorld(t)
	id := w.ask(t, "user", "I work in IST.", false)
	w.answers(t, keep(relationNew, "Priya works in IST.", ""))
	o, err := w.sorter.Sort(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := w.raw.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	removal := db.New(tx)
	if err := removal.RemoveTeamMember(t.Context(), db.RemoveTeamMemberParams{TeamID: w.team, UserID: w.user}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- w.sorter.Finish(context.WithoutCancel(t.Context()), id, o) }()
	w.waitForRowWaiters(t, "team_members", 1, "finishing waits on the removal")

	if err := removal.ForgetUserMemoryRequests(t.Context(), db.ForgetUserMemoryRequestsParams{TeamID: w.team, UserID: &w.user}); err != nil {
		t.Fatalf("the removal, deleting the requests: %v", err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("finish: %v", err)
	}
	if n := w.count(t, `SELECT count(*) FROM memory_requests WHERE id = $1`, id); n != 0 {
		t.Error("the removed person's request is still there")
	}
	if n := w.count(t, `SELECT count(*) FROM memories WHERE user_id = $1`, w.user); n != 0 {
		t.Errorf("%d memories kept for a person removed", n)
	}
}

// Forgetting everything while a request replaces one of the person's own
// memories, or finds again a fact held before, which settles two requests:
// both take the person's membership first, so neither deadlocks. The finish is
// held up on the owner's lock, after its request and before what it changes;
// forgetting then waits on the membership, holding nothing.
func TestForgettingAndAFinishDoNotDeadlock(t *testing.T) {
	for name, asked := range map[string]func(*testing.T, *world) uuid.UUID{
		"one of their memories": func(t *testing.T, w *world) uuid.UUID {
			w.remember(t, memory.Owner{Scope: memory.User, UserID: w.user}, "Priya works in UTC.")
			w.answers(t, keep(relationReplaces, "Priya works in IST.", "m1"))
			return w.ask(t, "user", "I work in IST now.", false)
		},
		"a fact found again":            foundAgain("user"),
		"one for the team, found again": foundAgain("team"),
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			forgetsDuring(t, w, asked(t, w))
		})
	}
}

// foundAgain is a fact of a private chat that settles the one held before it.
func foundAgain(scope string) func(*testing.T, *world) uuid.UUID {
	return func(t *testing.T, w *world) uuid.UUID {
		t.Helper()
		w.learns(t)
		first := w.find(t, saidFact{scope: scope, text: "Short clips.", guessed: true, said: "2026-12-01"})
		w.answers(t, hold("Short clips."), keep(relationDuplicate, "Short clips.", "h1"))
		w.sort(t, first)
		return w.find(t, saidFact{scope: scope, text: "Clips, short.", guessed: true, said: "2026-12-03"})
	}
}

func forgetsDuring(t *testing.T, w *world, id uuid.UUID) {
	t.Helper()
	o, err := w.sorter.Sort(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := w.raw.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	if err := db.New(tx).LockMemoryOwner(t.Context(), db.LockMemoryOwnerParams{TeamID: w.team, Scope: "user", UserID: &w.user}); err != nil {
		t.Fatal(err)
	}
	if err := db.New(tx).LockMemoryOwner(t.Context(), db.LockMemoryOwnerParams{TeamID: w.team, Scope: "team"}); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- w.sorter.Finish(context.WithoutCancel(t.Context()), id, o) }()
	w.waitForLockWaiters(t, 1)

	forgot := make(chan error, 1)
	go func() {
		_, err := memory.New(w.store).Forget(context.WithoutCancel(t.Context()), w.team, w.user)
		forgot <- err
	}()
	w.waitForRowWaiters(t, "team_members", 1, "forgetting waits on the membership")
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-finished; err != nil {
		t.Errorf("finish: %v", err)
	}
	if err := <-forgot; err != nil {
		t.Errorf("forget: %v", err)
	}
	if n := w.count(t, `SELECT count(*) FROM memories WHERE user_id = $1`, w.user); n != 0 {
		t.Errorf("%d memories left after forgetting everything", n)
	}
	if n := w.count(t, `SELECT count(*) FROM memory_requests WHERE user_id = $1`, w.user); n != 0 {
		t.Errorf("%d requests left after forgetting everything", n)
	}
}

// A true duplicate of a dated memory that the model gives no last day is a
// new memory with none: the fact is kept twice, never lost.
func TestADuplicateTheModelLeftUndatedIsNew(t *testing.T) {
	w := newWorld(t)
	mine := memory.Owner{Scope: memory.User, UserID: w.user}
	dated := w.remember(t, mine, "Priya is on call.")
	w.exec(t, `UPDATE memories SET valid_until = '2026-12-31' WHERE id = $1`, dated)
	id := w.ask(t, "user", "I am on call until the end of the month.", false)
	w.answers(t, keep(relationDuplicate, "Priya is on call.", "m1"))
	w.sort(t, id)
	f := w.finished(t, id)
	if f.Status != "kept" || f.Memory == nil || *f.Memory == dated {
		t.Fatalf("finished = %+v, want kept as a new memory", f)
	}
	if n := w.count(t, `SELECT count(*) FROM memories WHERE id = $1 AND valid_until IS NULL`, *f.Memory); n != 1 {
		t.Error("the new memory has a last day; the model gave none")
	}
}

// A memory whose last day is today still holds: a duplicate of it is one,
// in other words too.
func TestAMemoryEndingTodayIsStillTheSame(t *testing.T) {
	w := newWorld(t)
	ending := w.remember(t, memory.Owner{Scope: memory.Team}, "Deploys freeze today.")
	w.exec(t, `UPDATE memories SET valid_until = '2026-12-05' WHERE id = $1`, ending)
	id := w.ask(t, "team", "No deploys today.", false)
	v := keep(relationDuplicate, "No deploys today.", "m1")
	v.ValidUntil = "2026-12-05"
	w.answers(t, v)
	w.sort(t, id)
	if f := w.finished(t, id); f.Status != "duplicate" || f.DuplicateOf == nil || *f.DuplicateOf != ending {
		t.Errorf("finished = %+v, want a duplicate of the one ending today", f)
	}
}

// A card waiting whose last day has passed is not listed, and not one a
// request repeats: approved, it would not be kept.
func TestAnEndedCardWaitingIsNotTheSame(t *testing.T) {
	w := newWorld(t)
	old := w.ask(t, "team", "Deploys froze for the audit.", false)
	v := keep(relationNew, "Deploys froze for the audit.", "")
	v.ValidUntil = "2026-12-05"
	w.answers(t, v)
	w.sort(t, old)
	if f := w.finished(t, old); f.Status != "proposed" {
		t.Fatalf("finished = %+v, want proposed", f)
	}

	// Sorted while the card holds, finished the day after it ended.
	id := w.ask(t, "team", "Deploys froze for the audit.", false)
	v = keep(relationDuplicate, "Deploys froze for the audit.", "p1")
	v.ValidUntil = "2026-12-05"
	w.answers(t, v)
	o, err := w.sorter.Sort(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	next := w.sorter.WithClock(func() time.Time { return today.Add(24 * time.Hour) })
	if err := next.Finish(t.Context(), id, o); err != nil {
		t.Fatal(err)
	}
	if f := w.finished(t, id); f.Status != "refused" || f.Reason == nil || !strings.Contains(*f.Reason, "has passed") {
		t.Errorf("finished = %+v, want taken as new and refused for its passed day", f)
	}

	// Sorted the day after, the card is not shown.
	later := w.ask(t, "team", "Prod runs on GKE.", false)
	w.answers(t, keep(relationNew, "Prod runs on GKE.", ""))
	if _, err := next.Sort(t.Context(), later); err != nil {
		t.Fatal(err)
	}
	if got := w.model.asked[len(w.model.asked)-1].Messages[0].Content[0].Text; strings.Contains(got, "audit") {
		t.Errorf("the model was shown the ended card:\n%s", got)
	}
}

// The expectation is the sentence the dashboard matches to leave it out, on
// every kind of memory proposal: changing it here without changing
// MEMORY_EXPECTS there shows it again.
func TestAProposalExpectsWhatTheDashboardLeavesOut(t *testing.T) {
	cases := []struct {
		kind       string
		ask        string
		correction bool
		verdict    Verdict
	}{
		{"memory_new", "Deploys freeze on Fridays.", false, keep(relationNew, "Deploys freeze on Fridays.", "")},
		{"memory_edit", "Prod moved to GKE.", false, keep(relationReplaces, "Prod runs on GKE.", "m1")},
		{"memory_drop", "", true, keep(relationCorrects, "", "m1")},
	}
	for _, c := range cases {
		t.Run(c.kind, func(t *testing.T) {
			w := newWorld(t)
			w.remember(t, memory.Owner{Scope: memory.Team}, "Prod runs on GCP.")
			id := w.ask(t, "team", c.ask, c.correction)
			w.answers(t, c.verdict)
			w.sort(t, id)
			f := w.finished(t, id)
			if f.Proposal == nil {
				t.Fatalf("finished = %+v, want proposed", f)
			}
			var kind, got string
			w.scan(t, &kind, `SELECT kind FROM improvement_proposals WHERE id = $1`, *f.Proposal)
			w.scan(t, &got, `SELECT hypothesis FROM improvement_proposals WHERE id = $1`, *f.Proposal)
			if kind != c.kind {
				t.Fatalf("proposal kind %s, want %s", kind, c.kind)
			}
			if got != "Runs that reach this memory know it without being told again." {
				t.Errorf("hypothesis = %q, want the sentence the dashboard leaves out", got)
			}
		})
	}
}
