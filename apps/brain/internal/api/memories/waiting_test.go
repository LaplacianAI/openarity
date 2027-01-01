package memories

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
)

type waitingPage struct {
	Items      []waitingView `json:"items"`
	NextCursor string        `json:"next_cursor"`
}

// waits is a fact waiting for a person, said some days ago.
func (w *world) waits(t *testing.T, user uuid.UUID, scope, text, ago string) uuid.UUID {
	t.Helper()
	var agent *uuid.UUID
	if scope == "agent" {
		agent = &w.agent
	}
	var id uuid.UUID
	w.scan(t, &id, `INSERT INTO memory_requests (team_id, user_id, agent_id, scope, text, source, said_at, status, finished_at)
		VALUES ($1, $2, $3, $4, $5, 'extractor', now() - $6::interval, 'waiting', now()) RETURNING id`, w.team, user, agent, scope, text, ago)
	return id
}

func TestWhatWaitsIsListedToItsPersonAlone(t *testing.T) {
	w := newWorld(t)
	first := w.waits(t, w.person, "user", "Maya is new to databases.", "9 days")
	w.waits(t, w.person, "agent", "The repo is infra-live.", "1 day")
	w.waits(t, w.other, "team", "The Acme contract ends in May.", "1 day")
	if _, err := w.raw.Exec(t.Context(), `INSERT INTO memory_requests (team_id, user_id, scope, text, source, said_at, status, finished_at, same_as)
		VALUES ($1, $2, 'user', 'x', 'extractor', now() - interval '2 days', 'duplicate', now(), $3)`, w.team, w.person, first); err != nil {
		t.Fatal(err)
	}

	page := decode[waitingPage](t, w.serve(t, w.person, "GET", "/me/memories/waiting?limit=1", nil))
	if len(page.Items) != 1 || page.NextCursor == "" {
		t.Fatalf("the first page = %+v, want one and a cursor", page)
	}
	got := page.Items[0]
	if got.Scope != "agent" || got.Agent == nil || *got.Agent != "deployer" || got.Seen != 1 {
		t.Errorf("newest = %+v, want the agent's, by name, seen once", got)
	}
	page = decode[waitingPage](t, w.serve(t, w.person, "GET", "/me/memories/waiting?cursor="+page.NextCursor, nil))
	if len(page.Items) != 1 || page.Items[0].ID != first {
		t.Fatalf("the second page = %+v, want hers alone", page)
	}
	if got = page.Items[0]; got.Seen != 2 || time.Since(got.LastSaidAt) > 3*24*time.Hour || got.Agent != nil || got.Replaces != nil {
		t.Errorf("seen %d times, last %s; want twice, two days ago: %+v", got.Seen, got.LastSaidAt, got)
	}
}

// Shared by someone who may approve it, one press does both; by anyone else it
// waits for an approver.
func TestSharingWaitsForAnApproverUnlessTheyAreOne(t *testing.T) {
	w := newWorld(t)
	id := w.waits(t, w.person, "team", "Deploys freeze on Fridays.", "1 day")
	got := decode[keptView](t, w.serve(t, w.person, "POST", "/me/memories/waiting/"+id.String()+"/keep", map[string]any{}))
	if got.Status != keptShared || got.ProposalID == nil || got.MemoryID != nil {
		t.Fatalf("a member's share = %+v, want it waiting", got)
	}
	want(t, w.serve(t, w.person, "POST", "/me/memories/waiting/"+id.String()+"/keep", map[string]any{}), http.StatusNotFound, "updated already")

	w.holds[approve] = true
	id = w.waits(t, w.person, "team", "Backups run at two.", "1 day")
	got = decode[keptView](t, w.serve(t, w.person, "POST", "/me/memories/waiting/"+id.String()+"/keep", map[string]any{}))
	if got.Status != keptNow || got.MemoryID == nil {
		t.Fatalf("an approver's share = %+v, want it remembered", got)
	}
	var n int
	w.scan(t, &n, `SELECT count(*) FROM memories WHERE id = $1 AND scope = 'team' AND created_by = $2`, *got.MemoryID, w.person)
	if n != 1 {
		t.Error("no such memory of the team's")
	}

	// One they may approve but not write is left for who may.
	w.holds["agent:write"] = false
	id = w.waits(t, w.person, "agent", "The repo is infra-live.", "1 day")
	if got = decode[keptView](t, w.serve(t, w.person, "POST", "/me/memories/waiting/"+id.String()+"/keep", map[string]any{})); got.Status != keptShared {
		t.Errorf("an agent's, by one who may not change agents = %+v, want it waiting", got)
	}
}

func TestAnswersAreTheirOwn(t *testing.T) {
	w := newWorld(t)
	w.holds[approve] = true
	path := "/me/memories/waiting/" + w.waits(t, w.person, "user", "Maya is new to databases.", "1 day").String()
	want(t, w.serve(t, w.other, "POST", path+"/keep", map[string]any{}), http.StatusNotFound, "never yours")
	want(t, w.serve(t, w.other, "POST", path+"/decline", nil), http.StatusNotFound, "never yours")
	want(t, w.serve(t, w.person, "POST", "/me/memories/waiting/x/keep", map[string]any{}), http.StatusBadRequest, "uuid")
	want(t, w.serve(t, w.person, "POST", path+"/keep", map[string]any{"text": ""}), http.StatusBadRequest, "needs some text")
	want(t, w.serve(t, w.person, "POST", path+"/decline", nil), http.StatusNoContent, "")
	if page := decode[waitingPage](t, w.serve(t, w.person, "GET", "/me/memories/waiting", nil)); len(page.Items) != 0 {
		t.Errorf("declined, it is still listed: %+v", page.Items)
	}
}

// A person's own switch is theirs; back on, it says from when.
func TestLearningFromYourOwnChats(t *testing.T) {
	w := newWorld(t)
	if got := decode[learning](t, w.serve(t, w.person, "GET", "/me/memories/learning", nil)); got.Team || !got.Mine {
		t.Errorf("before the team turned it on = %+v, want only theirs", got)
	}
	if _, err := w.raw.Exec(t.Context(), `INSERT INTO team_settings (team_id, memory_learn, memory_learn_since) VALUES ($1, true, now())`, w.team); err != nil {
		t.Fatal(err)
	}
	want(t, w.serve(t, w.person, "PUT", "/me/memories/learning", map[string]any{}), http.StatusBadRequest, "mine is required")
	since := func(user uuid.UUID) (on bool, at time.Time) {
		if err := w.raw.QueryRow(t.Context(), `SELECT memory_learn, memory_learn_since FROM team_members WHERE user_id = $1`, user).Scan(&on, &at); err != nil {
			t.Fatal(err)
		}
		return on, at
	}
	if got := decode[learning](t, w.serve(t, w.person, "PUT", "/me/memories/learning", map[string]any{"mine": false})); !got.Team || got.Mine {
		t.Errorf("turned off = %+v", got)
	}
	if on, _ := since(w.other); !on {
		t.Error("another person's was turned off too")
	}
	_, joined := since(w.person)
	w.serve(t, w.person, "PUT", "/me/memories/learning", map[string]any{"mine": true})
	on, at := since(w.person)
	if !on || !at.After(joined) {
		t.Fatalf("back on: %t since %v, want later than %v", on, at, joined)
	}
	w.serve(t, w.person, "PUT", "/me/memories/learning", map[string]any{"mine": true})
	if _, again := since(w.person); !again.Equal(at) {
		t.Error("left on, its time moved")
	}
	// A guest's chats are not read, and it does not say they are.
	if _, err := w.raw.Exec(t.Context(), `UPDATE team_members SET role = 'guest' WHERE user_id = $1`, w.person); err != nil {
		t.Fatal(err)
	}
	if got := decode[learning](t, w.serve(t, w.person, "GET", "/me/memories/learning", nil)); got.Team {
		t.Errorf("a guest's = %+v, want it to say none is read", got)
	}
}
