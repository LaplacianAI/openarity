package requests

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func (w *world) answering() *Answers {
	return NewAnswers(w.store).WithClock(func() time.Time { return today })
}

// waits is a fact found, sorted and waiting for Priya.
func (w *world) waits(t *testing.T, f saidFact) uuid.UUID {
	t.Helper()
	id := w.find(t, f)
	w.answers(t, keep(relationNew, f.text, ""))
	w.sort(t, id)
	if got := w.status(t, id); got != "waiting" {
		t.Fatalf("status = %s, want waiting", got)
	}
	return id
}

// Kept, a fact about them is their own memory, in their words when they give
// some; and it is answered once.
func TestKeepingMakesItTheirOwnMemory(t *testing.T) {
	w := newWorld(t)
	w.learns(t)
	id := w.waits(t, saidFact{scope: "user", text: "Priya is new to databases."})
	words := " Priya knows Postgres now. "
	got, err := w.answering().Keep(t.Context(), w.team, w.user, id, &words)
	if err != nil {
		t.Fatal(err)
	}
	if got.Memory == nil || got.Proposal != nil || got.Known {
		t.Fatalf("answered %+v, want a memory", got)
	}
	var text, source string
	var always bool
	if err := w.raw.QueryRow(t.Context(), `SELECT text, source, always FROM memories WHERE id = $1 AND user_id = $2`, *got.Memory, w.user).Scan(&text, &source, &always); err != nil {
		t.Fatal(err)
	}
	if text != "Priya knows Postgres now." || source != memory.SourceFound || always {
		t.Errorf("memory = %q, %s, always %t", text, source, always)
	}
	_, err = w.answering().Keep(t.Context(), w.team, w.user, id, nil)
	if memory.KindOf(err) != memory.NotFound || !strings.Contains(err.Error(), "updated already") {
		t.Errorf("kept again = %v, want not found", err)
	}
	if n := w.count(t, `SELECT count(*) FROM memories`); n != 1 {
		t.Errorf("%d memories, want one", n)
	}
}

// Kept, one for the team is a proposal for its approvers, and no memory yet.
func TestKeepingTheTeamsSharesIt(t *testing.T) {
	w := newWorld(t)
	w.learns(t)
	id := w.waits(t, saidFact{scope: "team", text: "Deploys freeze on Fridays."})
	got, err := w.answering().Keep(t.Context(), w.team, w.user, id, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Proposal == nil || got.Memory != nil || got.Scope != memory.Team {
		t.Fatalf("answered %+v, want a proposal", got)
	}
	if n := w.count(t, `SELECT count(*) FROM improvement_proposals WHERE id = $1 AND status = 'waiting' AND memory_request_id = $2`, *got.Proposal, id); n != 1 {
		t.Error("no proposal waits that says which fact it is")
	}
	if n := w.count(t, `SELECT count(*) FROM memories`); n != 0 {
		t.Errorf("%d memories, want none before an approver's yes", n)
	}
}

// One that changes a memory edits it, and keeps it always told if it was.
func TestKeepingAChangeEditsTheMemory(t *testing.T) {
	w := newWorld(t)
	w.learns(t)
	old, err := memory.New(w.store).Add(t.Context(), w.team, memory.Owner{Scope: memory.User, UserID: w.user},
		memory.Draft{Text: "Priya works in UTC.", Always: true}, w.user)
	if err != nil {
		t.Fatal(err)
	}
	id := w.find(t, saidFact{scope: "user", text: "Priya works in IST."})
	w.answers(t, keep(relationReplaces, "Priya works in IST.", "m1"))
	w.sort(t, id)
	got, err := w.answering().Keep(t.Context(), w.team, w.user, id, nil)
	if err != nil {
		t.Fatal(err)
	}
	var always bool
	w.scan(t, &always, `SELECT always FROM memories WHERE id = $1`, *got.Memory)
	if left := w.count(t, `SELECT count(*) FROM memories WHERE id = $1`, old.ID); left != 0 || !always {
		t.Errorf("the old memory: %d left, and the new one always %t; want it replaced, and still always", left, always)
	}
}

// Nobody else can answer, whatever they may do in the team; and a refused
// answer leaves it waiting.
func TestOnlyItsPersonAnswers(t *testing.T) {
	w := newWorld(t)
	w.learns(t)
	var admin uuid.UUID
	w.scan(t, &admin, `INSERT INTO users (issuer, subject) VALUES ('dev', 'boss') RETURNING id`)
	w.exec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'admin')`, w.team, admin)
	id := w.waits(t, saidFact{scope: "team", text: "The Acme contract ends in May."})
	a := w.answering()
	if _, err := a.Keep(t.Context(), w.team, admin, id, nil); memory.KindOf(err) != memory.NotFound {
		t.Errorf("an admin's keep = %v, want not found", err)
	}
	if err := a.Decline(t.Context(), w.team, admin, id); memory.KindOf(err) != memory.NotFound {
		t.Errorf("an admin's decline = %v, want not found", err)
	}
	for name, text := range map[string]string{"empty": " ", "too long": strings.Repeat("a", 501), "a secret": "The staging password: hunter2-Xk93!"} {
		if _, err := a.Keep(t.Context(), w.team, w.user, id, &text); memory.KindOf(err) != memory.Invalid {
			t.Errorf("%s: keep = %v, want invalid", name, err)
		}
	}
	if got := w.status(t, id); got != "waiting" {
		t.Errorf("status = %s, want still waiting", got)
	}
	rows, err := w.store.ListWaitingFacts(t.Context(), db.ListWaitingFactsParams{TeamID: w.team, UserID: admin, PageSize: 10})
	if err != nil || len(rows) != 0 {
		t.Errorf("an admin is listed %d of hers, %v", len(rows), err)
	}
}

// For an agent deleted since, it cannot be kept, and can still be declined.
func TestAFactForAnAgentGoneCanBeDeclined(t *testing.T) {
	w := newWorld(t)
	w.learns(t)
	id := w.waits(t, saidFact{scope: "agent", text: "The repo is infra-live."})
	w.exec(t, `UPDATE memory_requests SET agent_id = NULL WHERE id = $1`, id)
	if _, err := w.answering().Keep(t.Context(), w.team, w.user, id, nil); memory.KindOf(err) != memory.Conflict {
		t.Errorf("keep = %v, want a conflict", err)
	}
	if err := w.answering().Decline(t.Context(), w.team, w.user, id); err != nil {
		t.Errorf("decline = %v", err)
	}
	if got := w.status(t, id); got != "declined" {
		t.Errorf("status = %s, want declined", got)
	}
}

// Remembered meanwhile, in the same words, it is known and not kept twice.
func TestKeepingWhatIsKnownAlready(t *testing.T) {
	w := newWorld(t)
	w.learns(t)
	id := w.waits(t, saidFact{scope: "user", text: "Priya works in IST."})
	had := w.remember(t, memory.Owner{Scope: memory.User, UserID: w.user}, "priya works in IST.")
	got, err := w.answering().Keep(t.Context(), w.team, w.user, id, nil)
	if err != nil || !got.Known || got.Memory == nil || *got.Memory != had {
		t.Errorf("answered %+v, %v; want known, as the memory there", got, err)
	}
}

// Full, or ended, it says so and still waits.
func TestAKeepRefusedStillWaits(t *testing.T) {
	w := newWorld(t)
	w.learns(t)
	id := w.waits(t, saidFact{scope: "user", text: "Priya works in IST."})
	w.exec(t, `UPDATE memory_requests SET valid_until = '2026-12-04' WHERE id = $1`, id)
	if _, err := w.answering().Keep(t.Context(), w.team, w.user, id, nil); memory.KindOf(err) != memory.Conflict {
		t.Errorf("ended: %v, want a conflict", err)
	}
	w.exec(t, `UPDATE memory_requests SET valid_until = NULL WHERE id = $1`, id)
	w.exec(t, `UPDATE team_settings SET memory_max_per_owner = 10 WHERE team_id = $1`, w.team)
	for i := range 10 {
		w.remember(t, memory.Owner{Scope: memory.User, UserID: w.user}, "Fact "+string(rune('a'+i)))
	}
	if _, err := w.answering().Keep(t.Context(), w.team, w.user, id, nil); memory.KindOf(err) != memory.Limit {
		t.Errorf("full: %v, want the limit", err)
	}
	if got := w.status(t, id); got != "waiting" {
		t.Errorf("status = %s, want still waiting", got)
	}
}

// Forgetting takes what waits, is held or was turned down, the team's among
// them, and leaves what they shared.
func TestForgettingTakesWhatWasFound(t *testing.T) {
	w := newWorld(t)
	w.learns(t)
	a := w.answering()
	shared := w.waits(t, saidFact{scope: "team", text: "Deploys freeze on Fridays."})
	if _, err := a.Keep(t.Context(), w.team, w.user, shared, nil); err != nil {
		t.Fatal(err)
	}
	declined := w.waits(t, saidFact{scope: "team", text: "Backups run at two."})
	if err := a.Decline(t.Context(), w.team, w.user, declined); err != nil {
		t.Fatal(err)
	}
	w.waits(t, saidFact{scope: "user", text: "Priya works in IST."})
	held := w.find(t, saidFact{scope: "agent", text: "Short clips.", guessed: true})
	w.answers(t, hold("Short clips."))
	w.sort(t, held)

	if _, err := memory.New(w.store).Forget(t.Context(), w.team, w.user); err != nil {
		t.Fatal(err)
	}
	if n := w.count(t, `SELECT count(*) FROM memory_requests WHERE id <> $1`, shared); n != 0 {
		t.Errorf("%d of what was found is left", n)
	}
	if n := w.count(t, `SELECT count(*) FROM improvement_proposals WHERE memory_request_id = $1`, shared); n != 1 {
		t.Errorf("%d proposals that say where they came from, want the one they shared", n)
	}
}
