package improvements

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/authz"
	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/proposals"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// memoryWorld is a world whose caller may approve memory of every owner.
func memoryWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.holds[memoryWrite] = true
	w.holds[readEveryConvo] = true
	return w
}

// remember keeps a memory by hand, as a person would.
func (w *world) remember(t *testing.T, o memory.Owner, text string) db.Memory {
	t.Helper()
	m, err := memory.New(w.store).Add(t.Context(), w.team, o, memory.Draft{Text: text}, w.user)
	if err != nil {
		t.Fatalf("remember: %v", err)
	}
	return m
}

func (w *world) proposeMemory(t *testing.T, kind proposals.Kind, before, after *proposals.MemoryState, request *uuid.UUID) (db.ImprovementProposal, error) {
	t.Helper()
	var row db.ImprovementProposal
	err := w.store.InTx(t.Context(), func(q *db.Queries) error {
		var err error
		row, err = proposals.Create(t.Context(), q, proposals.Proposed{
			TeamID: w.team, Kind: kind, Why: "said in the release thread", Hypothesis: "runs know where prod is",
			Before: proposals.Snapshot{Memory: before}, After: proposals.Snapshot{Memory: after},
			MemoryRequestID: request,
		})
		return err
	})
	return row, err
}

func (w *world) mustProposeMemory(t *testing.T, kind proposals.Kind, before, after *proposals.MemoryState) db.ImprovementProposal {
	t.Helper()
	row, err := w.proposeMemory(t, kind, before, after, nil)
	if err != nil {
		t.Fatalf("propose memory: %v", err)
	}
	return row
}

// edited is m as an edit proposal's after side: the same owner, new text.
func edited(m db.Memory, text string) *proposals.MemoryState {
	st := proposals.MemoryNow(m)
	st.ID, st.Text = nil, text
	return &st
}

func before(m db.Memory) *proposals.MemoryState {
	st := proposals.MemoryNow(m)
	return &st
}

func teamFact(text string) *proposals.MemoryState {
	return &proposals.MemoryState{Scope: "team", Text: text}
}

type memoryRow struct {
	Text, Status, Source string
	FromRun, CreatedBy   *uuid.UUID
}

func (w *world) memoryRows(t *testing.T) map[uuid.UUID]memoryRow {
	t.Helper()
	rows, err := w.raw.Query(t.Context(), `SELECT id, text, status, source, from_run_id, created_by FROM memories WHERE team_id = $1`, w.team)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[uuid.UUID]memoryRow{}
	for rows.Next() {
		var id uuid.UUID
		var m memoryRow
		if err := rows.Scan(&id, &m.Text, &m.Status, &m.Source, &m.FromRun, &m.CreatedBy); err != nil {
			t.Fatal(err)
		}
		out[id] = m
	}
	return out
}

func (w *world) activeTexts(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, m := range w.memoryRows(t) {
		if m.Status == memory.Active {
			out = append(out, m.Text)
		}
	}
	return out
}

func (w *world) mustDecide(t *testing.T, id uuid.UUID, action string) {
	t.Helper()
	if rec := w.decide(t, id, action); rec.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", action, rec.Code, rec.Body)
	}
}

// request keeps a memory request from a run in a group conversation, said
// by the caller, who is a member.
func (w *world) request(t *testing.T) (req, run, session uuid.UUID) {
	t.Helper()
	run, session = w.run(t, "group")
	if _, err := w.raw.Exec(t.Context(), `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member')`, w.team, w.user); err != nil {
		t.Fatalf("member: %v", err)
	}
	if _, err := w.raw.Exec(t.Context(), `UPDATE users SET name = 'Priya' WHERE id = $1`, w.user); err != nil {
		t.Fatal(err)
	}
	if err := w.raw.QueryRow(t.Context(), `
		INSERT INTO memory_requests (team_id, run_id, session_id, user_id, scope, text)
		VALUES ($1, $2, $3, $4, 'team', 'Prod runs on GKE.') RETURNING id`,
		w.team, run, session, w.user).Scan(&req); err != nil {
		t.Fatalf("request: %v", err)
	}
	return req, run, session
}

// Approving a new memory keeps it as the run's, written by the approver;
// reverting drops it, kept in its history.
func TestAMemoryNewIsKeptAndRevertDropsIt(t *testing.T) {
	w := memoryWorld(t)
	req, run, _ := w.request(t)
	p, err := w.proposeMemory(t, proposals.KindMemoryNew, nil, teamFact("Prod runs on GKE."), &req)
	if err != nil {
		t.Fatal(err)
	}

	w.mustDecide(t, p.ID, "approve")
	rows := w.memoryRows(t)
	if len(rows) != 1 {
		t.Fatalf("memories = %+v, want one", rows)
	}
	var made uuid.UUID
	for id, m := range rows {
		made = id
		if m.Text != "Prod runs on GKE." || m.Status != memory.Active || m.Source != memory.SourceRun {
			t.Errorf("memory = %+v, want the fact active from a run", m)
		}
		if m.FromRun == nil || *m.FromRun != run || m.CreatedBy == nil || *m.CreatedBy != w.user {
			t.Errorf("memory = %+v, want from run %s, written by the approver", m, run)
		}
	}

	w.mustDecide(t, p.ID, "revert")
	if m := w.memoryRows(t)[made]; m.Status != memory.Dropped {
		t.Errorf("after revert the memory is %s, want dropped", m.Status)
	}
	if s := w.status(t, p.ID); s != "reverted" {
		t.Errorf("proposal is %s, want reverted", s)
	}
}

// Approving an edit keeps the old memory as replaced; reverting restores it.
func TestAMemoryEditReplacesAndRevertRestores(t *testing.T) {
	w := memoryWorld(t)
	old := w.remember(t, memory.Owner{Scope: memory.Team}, "Prod runs on GCP.")
	p := w.mustProposeMemory(t, proposals.KindMemoryEdit, before(old), edited(old, "Prod runs on GKE."))

	w.mustDecide(t, p.ID, "approve")
	if got := w.activeTexts(t); len(got) != 1 || got[0] != "Prod runs on GKE." {
		t.Errorf("active = %v, want only the new fact", got)
	}
	if m := w.memoryRows(t)[old.ID]; m.Status != memory.Replaced {
		t.Errorf("old memory is %s, want replaced", m.Status)
	}

	w.mustDecide(t, p.ID, "revert")
	if got := w.activeTexts(t); len(got) != 1 || got[0] != "Prod runs on GCP." {
		t.Errorf("active after revert = %v, want the old fact back", got)
	}
}

// An edit that changes only how a memory is used sends no text change, so
// the memory's text is what says which fact it is.
func TestAnEditThatKeepsTheWordingStillSaysTheFact(t *testing.T) {
	w := memoryWorld(t)
	old := w.remember(t, memory.Owner{Scope: memory.Team}, "Prod runs on GKE.")
	after := edited(old, "Prod runs on GKE.")
	after.Always = !old.Always
	p := w.mustProposeMemory(t, proposals.KindMemoryEdit, before(old), after)

	rec := w.serve(t, "GET", "/improvements/"+p.ID.String(), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get: %d %s", rec.Code, rec.Body)
	}
	var v view
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Changes) != 1 || v.Changes[0].Field != "always" {
		t.Errorf("changes = %+v, want always alone", v.Changes)
	}
	if v.Memory == nil || v.Memory.Text != "Prod runs on GKE." {
		t.Errorf("memory = %+v, want its text though the wording is unchanged", v.Memory)
	}
}

// Approving a drop keeps the memory to restore; reverting restores it.
func TestAMemoryDropDropsAndRevertRestores(t *testing.T) {
	w := memoryWorld(t)
	old := w.remember(t, memory.Owner{Scope: memory.Team}, "Prod runs on GCP.")
	p := w.mustProposeMemory(t, proposals.KindMemoryDrop, before(old), nil)

	w.mustDecide(t, p.ID, "approve")
	if m := w.memoryRows(t)[old.ID]; m.Status != memory.Dropped {
		t.Errorf("memory is %s, want dropped", m.Status)
	}
	w.mustDecide(t, p.ID, "revert")
	if m := w.memoryRows(t)[old.ID]; m.Status != memory.Active {
		t.Errorf("memory after revert is %s, want active", m.Status)
	}
}

// A memory edited by hand since it was proposed is not overwritten: the
// approval is refused and the person's edit stays. A memory a proposal made
// and a person then edited is not taken back by a revert.
func TestAMemoryChangedSinceIsNotOverwritten(t *testing.T) {
	w := memoryWorld(t)
	old := w.remember(t, memory.Owner{Scope: memory.Team}, "Prod runs on GCP.")
	p := w.mustProposeMemory(t, proposals.KindMemoryEdit, before(old), edited(old, "Prod runs on GKE."))
	if _, err := memory.New(w.store).Edit(t.Context(), w.team, old.ID, memory.Draft{Text: "Prod runs on EKS."}, w.user); err != nil {
		t.Fatal(err)
	}

	rec := w.decide(t, p.ID, "approve")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "memory changed") {
		t.Fatalf("approve = %d %s, want 409 saying the memory changed", rec.Code, rec.Body)
	}
	if got := w.activeTexts(t); len(got) != 1 || got[0] != "Prod runs on EKS." {
		t.Errorf("active = %v, want the person's edit kept", got)
	}
	if s := w.status(t, p.ID); s != "waiting" {
		t.Errorf("proposal is %s, want still waiting", s)
	}

	made := w.mustProposeMemory(t, proposals.KindMemoryNew, nil, teamFact("Deploys freeze on Fridays."))
	w.mustDecide(t, made.ID, "approve")
	var id uuid.UUID
	for mid, m := range w.memoryRows(t) {
		if m.Text == "Deploys freeze on Fridays." {
			id = mid
		}
	}
	if _, err := memory.New(w.store).Edit(t.Context(), w.team, id, memory.Draft{Text: "Deploys freeze on Thursdays."}, w.user); err != nil {
		t.Fatal(err)
	}
	if rec := w.decide(t, made.ID, "revert"); rec.Code != http.StatusConflict {
		t.Errorf("revert = %d %s, want 409", rec.Code, rec.Body)
	}
	if got := w.activeTexts(t); !contains(got, "Deploys freeze on Thursdays.") {
		t.Errorf("active = %v, want the person's edit kept", got)
	}
}

func contains(xs []string, x string) bool {
	for _, s := range xs {
		if s == x {
			return true
		}
	}
	return false
}

// Approving an edit of a memory withdraws the other proposals waiting on
// that memory, and leaves a change to the agent waiting: a memory is not the
// agent's harness. A change to the agent leaves its memory proposals too.
func TestApprovingAMemoryChangeWithdrawsOnlyThoseOnTheSameMemory(t *testing.T) {
	w := memoryWorld(t)
	a := w.agent(t, "support-bot")
	old := w.remember(t, memory.Owner{Scope: memory.Agent, AgentID: a.ID}, "Refunds go through Stripe.")
	first := w.mustProposeMemory(t, proposals.KindMemoryEdit, before(old), edited(old, "Refunds go through Adyen."))
	second := w.mustProposeMemory(t, proposals.KindMemoryDrop, before(old), nil)
	other := w.mustProposeMemory(t, proposals.KindMemoryNew, nil,
		&proposals.MemoryState{Scope: "agent", AgentID: &a.ID, Text: "Refunds over $500 need a lead."})
	harness := w.mustPropose(t, w.instructionsChange(t, a))

	w.mustDecide(t, first.ID, "approve")
	if s := w.status(t, second.ID); s != "withdrawn" {
		t.Errorf("the drop of the same memory is %s, want withdrawn", s)
	}
	for _, id := range []uuid.UUID{other.ID, harness.ID} {
		if s := w.status(t, id); s != "waiting" {
			t.Errorf("proposal %s is %s, want still waiting", id, s)
		}
	}

	w.mustDecide(t, harness.ID, "approve")
	if s := w.status(t, other.ID); s != "waiting" {
		t.Errorf("the agent's memory proposal is %s after a change to the agent, want waiting", s)
	}
}

// A group conversation's memory is read only by who may read every
// conversation: without session:read_all it is neither listed, opened nor
// decided.
func TestAConversationsMemoryIsForWhoMayReadEveryConversation(t *testing.T) {
	w := memoryWorld(t)
	_, session := w.run(t, "group")
	p := w.mustProposeMemory(t, proposals.KindMemoryNew, nil,
		&proposals.MemoryState{Scope: "conversation", SessionID: &session, Text: "This thread is about release 3.2."})
	delete(w.holds, readEveryConvo)

	rec := w.serve(t, "GET", "/improvements", nil)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), p.ID.String()) {
		t.Errorf("list = %d %s, want the conversation's proposal left out", rec.Code, rec.Body)
	}
	if rec := w.serve(t, "GET", "/improvements/"+p.ID.String(), nil); rec.Code != http.StatusNotFound {
		t.Errorf("get = %d, want 404", rec.Code)
	}
	if rec := w.decide(t, p.ID, "approve"); rec.Code != http.StatusNotFound {
		t.Errorf("approve = %d, want 404", rec.Code)
	}
	if got := w.activeTexts(t); len(got) != 0 {
		t.Errorf("active = %v, want nothing kept", got)
	}

	w.holds[readEveryConvo] = true
	rec = w.serve(t, "GET", "/improvements", nil)
	if !strings.Contains(rec.Body.String(), p.ID.String()) {
		t.Errorf("list with session:read_all = %s, want the proposal", rec.Body)
	}
	w.mustDecide(t, p.ID, "approve")
	if got := w.activeTexts(t); len(got) != 1 {
		t.Errorf("active = %v, want the conversation's fact", got)
	}
}

// Deciding a memory needs what writing it by hand needs: memory:write, and
// agent:write for an agent's. Rejecting needs neither.
func TestEachMemoryOwnerNeedsItsOwnWrite(t *testing.T) {
	w := memoryWorld(t)
	a := w.agent(t, "support-bot")
	team := w.mustProposeMemory(t, proposals.KindMemoryNew, nil, teamFact("Prod runs on GKE."))
	agent := w.mustProposeMemory(t, proposals.KindMemoryNew, nil,
		&proposals.MemoryState{Scope: "agent", AgentID: &a.ID, Text: "Refunds go through Stripe."})

	w.holds = map[authz.Action]bool{approveAction: true, agentWrite: true}
	if rec := w.decide(t, team.ID, "approve"); rec.Code != http.StatusForbidden {
		t.Errorf("team memory without memory:write = %d, want 403", rec.Code)
	}
	w.holds = map[authz.Action]bool{approveAction: true, memoryWrite: true}
	if rec := w.decide(t, agent.ID, "approve"); rec.Code != http.StatusForbidden {
		t.Errorf("agent memory without agent:write = %d, want 403", rec.Code)
	}
	if got := w.activeTexts(t); len(got) != 0 {
		t.Errorf("active = %v, want nothing kept", got)
	}

	w.mustDecide(t, team.ID, "approve")
	w.holds = map[authz.Action]bool{approveAction: true}
	w.mustDecide(t, agent.ID, "reject")
}

// The view says whose memory it is, who asked and where, and names the
// speaker only while they are a member.
func TestAMemoryProposalSaysWhoAskedAndWhere(t *testing.T) {
	w := memoryWorld(t)
	req, _, session := w.request(t)
	until := "2027-01-31"
	p, err := w.proposeMemory(t, proposals.KindMemoryNew, nil,
		&proposals.MemoryState{Scope: "team", Text: "Prod runs on GKE.", Always: true, ValidUntil: &until}, &req)
	if err != nil {
		t.Fatal(err)
	}

	get := func() view {
		t.Helper()
		rec := w.serve(t, "GET", "/improvements/"+p.ID.String(), nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("get: %d %s", rec.Code, rec.Body)
		}
		var v view
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := get()
	if v.Agent != nil || v.Scope != nil {
		t.Errorf("agent = %+v, scope = %v; want both null for the team's memory", v.Agent, v.Scope)
	}
	if v.Memory == nil || v.Memory.Text != "Prod runs on GKE." || v.Memory.Scope != "team" || v.Memory.Owner != nil || !v.Memory.Always ||
		v.Memory.ValidUntil == nil || *v.Memory.ValidUntil != until {
		t.Errorf("memory = %+v, want the team's, always, until %s", v.Memory, until)
	}
	if v.Speaker == nil || v.Speaker.Name != "Priya" {
		t.Errorf("speaker = %+v, want Priya", v.Speaker)
	}
	if c := v.Conversation; c == nil || c.ID == nil || *c.ID != session || c.Kind != "group" || !c.Readable || c.Channel == nil {
		t.Errorf("conversation = %+v, want the readable group on its channel", c)
	}
	if len(v.Changes) != 3 || v.Changes[0].Field != "text" || v.Changes[1].Field != "always" || v.Changes[2].Field != "valid_until" {
		t.Errorf("changes = %+v, want text, always and valid_until", v.Changes)
	}
	if len(v.Marks) != 1 || v.Marks[0] != proposals.MarkChangesBehaviour {
		t.Errorf("marks = %v, want changes_behaviour for a memory in every prompt", v.Marks)
	}

	if _, err := w.raw.Exec(t.Context(), `DELETE FROM team_members WHERE team_id = $1 AND user_id = $2`, w.team, w.user); err != nil {
		t.Fatal(err)
	}
	if v := get(); v.Speaker != nil {
		t.Errorf("speaker after leaving = %+v, want null", v.Speaker)
	}
}

// Only a memory proposal may have no agent, and a memory proposal is held
// to its own shape when it is stored.
func TestOnlyAMemoryProposalHasNoAgent(t *testing.T) {
	w := memoryWorld(t)
	_, err := w.raw.Exec(t.Context(), `
		INSERT INTO improvement_proposals (team_id, kind, why, hypothesis, scope, before, after)
		VALUES ($1, 'instructions', 'w', 'h', 'invariant', '{}', '{}')`, w.team)
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.ConstraintName != "improvement_proposals_harness" {
		t.Errorf("an agentless instructions proposal = %v, want improvement_proposals_harness", err)
	}

	for name, try := range map[string]func() error{
		"a person's own memory": func() error {
			_, err := w.proposeMemory(t, proposals.KindMemoryNew, nil, &proposals.MemoryState{Scope: "user", Text: "I work in IST."}, nil)
			return err
		},
		"a scope of weakness": func() error {
			return w.store.InTx(t.Context(), func(q *db.Queries) error {
				_, err := proposals.Create(t.Context(), q, proposals.Proposed{
					TeamID: w.team, Kind: proposals.KindMemoryNew, Why: "w", Hypothesis: "h", Scope: "domain",
					After: proposals.Snapshot{Memory: teamFact("Prod runs on GKE.")},
				})
				return err
			})
		},
		"an instructions change with a request": func() error {
			req, _, _ := w.request(t)
			p := w.instructionsChange(t, w.agent(t, "bot-"+uuid.NewString()[:8]))
			p.MemoryRequestID = &req
			_, err := w.propose(t, p)
			return err
		},
	} {
		if err := try(); !proposals.Refused(err) {
			t.Errorf("%s: err = %v, want refused", name, err)
		}
	}
}

// With memory off for the team, an approval is refused and keeps nothing.
func TestMemoryOffRefusesTheApproval(t *testing.T) {
	w := memoryWorld(t)
	p := w.mustProposeMemory(t, proposals.KindMemoryNew, nil, teamFact("Prod runs on GKE."))
	if _, err := w.raw.Exec(t.Context(), `INSERT INTO team_settings (team_id, memory) VALUES ($1, false)`, w.team); err != nil {
		t.Fatal(err)
	}
	rec := w.decide(t, p.ID, "approve")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "memory is off") {
		t.Errorf("approve = %d %s, want 409 saying memory is off", rec.Code, rec.Body)
	}
	if got := w.memoryRows(t); len(got) != 0 {
		t.Errorf("memories = %+v, want none", got)
	}
}

// A revert never takes back a person's change: an edit's revert is refused
// once the memory it made was edited by hand, and a drop's once the dropped
// memory was restored and edited.
func TestARevertLeavesAPersonsChangeAlone(t *testing.T) {
	w := memoryWorld(t)
	svc := memory.New(w.store)
	old := w.remember(t, memory.Owner{Scope: memory.Team}, "Prod runs on GCP.")
	edit := w.mustProposeMemory(t, proposals.KindMemoryEdit, before(old), edited(old, "Prod runs on GKE."))
	w.mustDecide(t, edit.ID, "approve")
	var made uuid.UUID
	for id, m := range w.memoryRows(t) {
		if m.Status == memory.Active {
			made = id
		}
	}
	if _, err := svc.Edit(t.Context(), w.team, made, memory.Draft{Text: "Prod runs on EKS."}, w.user); err != nil {
		t.Fatal(err)
	}
	if rec := w.decide(t, edit.ID, "revert"); rec.Code != http.StatusConflict {
		t.Errorf("edit revert = %d %s, want 409", rec.Code, rec.Body)
	}
	if got := w.activeTexts(t); len(got) != 1 || got[0] != "Prod runs on EKS." {
		t.Errorf("active = %v, want the person's edit", got)
	}

	other := w.remember(t, memory.Owner{Scope: memory.Team}, "Deploys freeze on Fridays.")
	drop := w.mustProposeMemory(t, proposals.KindMemoryDrop, before(other), nil)
	w.mustDecide(t, drop.ID, "approve")
	if _, err := svc.Restore(t.Context(), w.team, other.ID, w.user); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Edit(t.Context(), w.team, other.ID, memory.Draft{Text: "Deploys freeze on Thursdays."}, w.user); err != nil {
		t.Fatal(err)
	}
	if rec := w.decide(t, drop.ID, "revert"); rec.Code != http.StatusConflict {
		t.Errorf("drop revert = %d %s, want 409", rec.Code, rec.Body)
	}
	if got := w.activeTexts(t); !contains(got, "Deploys freeze on Thursdays.") || contains(got, "Deploys freeze on Fridays.") {
		t.Errorf("active = %v, want the person's edit and not the dropped fact", got)
	}
}

// Two approvals at once on one memory: the owner is held first, so one
// applies and the other finds itself withdrawn; neither is a server error,
// and one memory of the chain is active.
func TestTwoApprovalsOnOneMemory(t *testing.T) {
	w := memoryWorld(t)
	for i := range 10 {
		old := w.remember(t, memory.Owner{Scope: memory.Team}, fmt.Sprintf("Fact %d.", i))
		first := w.mustProposeMemory(t, proposals.KindMemoryEdit, before(old), edited(old, fmt.Sprintf("Fact %d, edited.", i)))
		second := w.mustProposeMemory(t, proposals.KindMemoryDrop, before(old), nil)

		codes := make(chan int, 2)
		var wg sync.WaitGroup
		for _, id := range []uuid.UUID{first.ID, second.ID} {
			wg.Go(func() { codes <- w.decide(t, id, "approve").Code })
		}
		wg.Wait()
		close(codes)
		got := map[int]int{}
		for c := range codes {
			got[c]++
		}
		if got[http.StatusOK] != 1 || got[http.StatusConflict] != 1 {
			t.Fatalf("round %d: codes = %v, want one 200 and one 409", i, got)
		}
	}
	if n := len(w.activeTexts(t)); n > 10 {
		t.Errorf("%d active memories, want at most one a chain", n)
	}
}

// The improver reads an agent's record of harness changes: its memory
// proposals, which change no harness, are left out of it, here and on the
// team's other agents.
func TestTheImproversRecordLeavesMemoryOut(t *testing.T) {
	w := memoryWorld(t)
	a, b := w.agent(t, "support-bot"), w.agent(t, "billing-bot")
	harness := w.mustPropose(t, w.instructionsChange(t, a))
	w.mustProposeMemory(t, proposals.KindMemoryNew, nil, &proposals.MemoryState{Scope: "agent", AgentID: &a.ID, Text: "Refunds go through Stripe."})
	applied := w.mustProposeMemory(t, proposals.KindMemoryNew, nil, &proposals.MemoryState{Scope: "agent", AgentID: &a.ID, Text: "Refunds over $500 need a lead."})
	w.mustDecide(t, applied.ID, "approve")

	record, err := w.store.ListAgentProposalRecord(t.Context(), db.ListAgentProposalRecordParams{AgentID: a.ID, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(record) != 1 || record[0].ID != harness.ID {
		t.Errorf("record = %+v, want only the instructions change", record)
	}
	elsewhere, err := w.store.ListTeamAppliedElsewhere(t.Context(), db.ListTeamAppliedElsewhereParams{TeamID: w.team, AgentID: b.ID, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(elsewhere) != 0 {
		t.Errorf("applied elsewhere = %+v, want no memory", elsewhere)
	}
}

// A proposal is approved only against the memory it shows: one whose before
// side is not the stored memory is refused, and changes nothing.
func TestAMemoryNotAsShownIsNotChanged(t *testing.T) {
	w := memoryWorld(t)
	old := w.remember(t, memory.Owner{Scope: memory.Team}, "Prod runs on GCP.")
	shown := before(old)
	shown.Text = "Prod runs on Azure."
	for _, p := range []db.ImprovementProposal{
		w.mustProposeMemory(t, proposals.KindMemoryEdit, shown, edited(old, "Prod runs on GKE.")),
		w.mustProposeMemory(t, proposals.KindMemoryDrop, shown, nil),
	} {
		if rec := w.decide(t, p.ID, "approve"); rec.Code != http.StatusConflict {
			t.Errorf("%s = %d %s, want 409", p.Kind, rec.Code, rec.Body)
		}
	}
	if got := w.activeTexts(t); len(got) != 1 || got[0] != "Prod runs on GCP." {
		t.Errorf("active = %v, want the stored fact untouched", got)
	}
}

// Where a memory was asked for is readable as its conversation is: someone
// else's direct chat stays closed without session:read_all.
func TestADirectConversationIsReadableOnlyToWhoMay(t *testing.T) {
	w := memoryWorld(t)
	run, session := w.run(t, "direct")
	var req uuid.UUID
	if err := w.raw.QueryRow(t.Context(), `
		INSERT INTO memory_requests (team_id, run_id, session_id, scope, text)
		VALUES ($1, $2, $3, 'team', 'Prod runs on GKE.') RETURNING id`, w.team, run, session).Scan(&req); err != nil {
		t.Fatal(err)
	}
	p, err := w.proposeMemory(t, proposals.KindMemoryNew, nil, teamFact("Prod runs on GKE."), &req)
	if err != nil {
		t.Fatal(err)
	}
	conversation := func() conversationView {
		t.Helper()
		rec := w.serve(t, "GET", "/improvements/"+p.ID.String(), nil)
		var v view
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || v.Conversation == nil {
			t.Fatalf("get: %d %s", rec.Code, rec.Body)
		}
		return *v.Conversation
	}
	delete(w.holds, readEveryConvo)
	if c := conversation(); c.Readable || c.ID != nil || c.Channel != nil || c.Kind != "direct" {
		t.Errorf("someone else's direct chat = %+v, want only its kind", c)
	}
	w.holds[readEveryConvo] = true
	if c := conversation(); !c.Readable || c.ID == nil || *c.ID != session || c.Channel == nil {
		t.Errorf("a direct chat with session:read_all = %+v, want it named", c)
	}
}

// Approving a new memory withdraws another waiting to propose the same fact
// to the same owner, and leaves the same fact for another owner waiting.
func TestApprovingAFactWithdrawsTheSameFactProposedAgain(t *testing.T) {
	w := memoryWorld(t)
	a := w.agent(t, "support-bot")
	first := w.mustProposeMemory(t, proposals.KindMemoryNew, nil, teamFact("Prod runs on GKE."))
	again := w.mustProposeMemory(t, proposals.KindMemoryNew, nil, teamFact("Prod runs on GKE."))
	elsewhere := w.mustProposeMemory(t, proposals.KindMemoryNew, nil,
		&proposals.MemoryState{Scope: "agent", AgentID: &a.ID, Text: "Prod runs on GKE."})
	other := w.mustProposeMemory(t, proposals.KindMemoryNew, nil, teamFact("Deploys freeze on Fridays."))

	w.mustDecide(t, first.ID, "approve")
	if s := w.status(t, again.ID); s != "withdrawn" {
		t.Errorf("the same fact proposed again is %s, want withdrawn", s)
	}
	for _, id := range []uuid.UUID{elsewhere.ID, other.ID} {
		if s := w.status(t, id); s != "waiting" {
			t.Errorf("proposal %s is %s, want still waiting", id, s)
		}
	}
}

// Who asked is told to an approver, and to anyone else only when they may
// open the conversation it was asked in or asked it themselves: an applied
// proposal from someone else's direct chat names nobody to a member.
func TestTheSpeakerIsToldOnlyToWhoMayKnow(t *testing.T) {
	w := memoryWorld(t)
	run, session := w.run(t, "direct")
	priya := uuid.New()
	if _, err := w.raw.Exec(t.Context(), `INSERT INTO users (id, issuer, subject, name) VALUES ($1, 'dev', 'priya', 'Priya')`, priya); err != nil {
		t.Fatal(err)
	}
	if _, err := w.raw.Exec(t.Context(), `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member')`, w.team, priya); err != nil {
		t.Fatal(err)
	}
	if _, err := w.raw.Exec(t.Context(), `UPDATE sessions SET user_id = $1 WHERE id = $2`, priya, session); err != nil {
		t.Fatal(err)
	}
	var req uuid.UUID
	if err := w.raw.QueryRow(t.Context(), `
		INSERT INTO memory_requests (team_id, run_id, session_id, user_id, scope, text)
		VALUES ($1, $2, $3, $4, 'team', 'Prod runs on GKE.') RETURNING id`, w.team, run, session, priya).Scan(&req); err != nil {
		t.Fatal(err)
	}
	p, err := w.proposeMemory(t, proposals.KindMemoryNew, nil, teamFact("Prod runs on GKE."), &req)
	if err != nil {
		t.Fatal(err)
	}
	w.mustDecide(t, p.ID, "approve")

	speaker := func() *ref {
		t.Helper()
		rec := w.serve(t, "GET", "/improvements/"+p.ID.String(), nil)
		var v view
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("get: %d %s", rec.Code, rec.Body)
		}
		return v.Speaker
	}
	w.holds = map[authz.Action]bool{}
	if s := speaker(); s != nil {
		t.Errorf("a member who may not open the chat is told the speaker %+v", s)
	}
	w.holds[readEveryConvo] = true
	if s := speaker(); s == nil || s.Name != "Priya" {
		t.Errorf("a member who may open the chat: speaker = %+v, want Priya", s)
	}
	w.holds = map[authz.Action]bool{approveAction: true}
	if s := speaker(); s == nil || s.Name != "Priya" {
		t.Errorf("an approver: speaker = %+v, want Priya", s)
	}

	// The speaker themself, holding nothing, is told it was them.
	if _, err := w.raw.Exec(t.Context(), `UPDATE memory_requests SET user_id = $1 WHERE id = $2`, w.user, req); err != nil {
		t.Fatal(err)
	}
	if _, err := w.raw.Exec(t.Context(), `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member')`, w.team, w.user); err != nil {
		t.Fatal(err)
	}
	w.holds = map[authz.Action]bool{}
	if s := speaker(); s == nil || s.ID != w.user {
		t.Errorf("the speaker themself: speaker = %+v, want them", s)
	}
}

// The same fact is the same text, in every prompt or not, until the same
// day: approving a plain one leaves an always one with an end waiting.
func TestTheSameFactIsTheWholeFact(t *testing.T) {
	w := memoryWorld(t)
	until := "2027-01-31"
	plain := w.mustProposeMemory(t, proposals.KindMemoryNew, nil, teamFact("Prod runs on GKE."))
	always := w.mustProposeMemory(t, proposals.KindMemoryNew, nil, &proposals.MemoryState{Scope: "team", Text: "Prod runs on GKE.", Always: true})
	ending := w.mustProposeMemory(t, proposals.KindMemoryNew, nil, &proposals.MemoryState{Scope: "team", Text: "Prod runs on GKE.", ValidUntil: &until})
	twin := w.mustProposeMemory(t, proposals.KindMemoryNew, nil, &proposals.MemoryState{Scope: "team", Text: "Prod runs on GKE.", Always: true})
	w.mustDecide(t, plain.ID, "approve")
	for _, id := range []uuid.UUID{always.ID, ending.ID, twin.ID} {
		if s := w.status(t, id); s != "waiting" {
			t.Errorf("proposal %s is %s, want still waiting", id, s)
		}
	}

	// Approving the always one withdraws its exact twin, and still leaves
	// the one with an end day.
	w.mustDecide(t, always.ID, "approve")
	if s := w.status(t, twin.ID); s != "withdrawn" {
		t.Errorf("the exact twin is %s, want withdrawn", s)
	}
	if s := w.status(t, ending.ID); s != "waiting" {
		t.Errorf("the one with an end day is %s, want still waiting", s)
	}
}
