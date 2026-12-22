package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// chainStore is what the two chain reads answer, and what they were asked.
type chainStore struct {
	chains      []db.ListSessionChainsRow
	chainsErr   error
	handovers   []db.ListChainHandoversRow
	handedErr   error
	chainArgs   []db.ListSessionChainsParams
	handedAsked [][]uuid.UUID
}

func (c *chainStore) ListSessionChains(_ context.Context, arg db.ListSessionChainsParams) ([]db.ListSessionChainsRow, error) {
	c.chainArgs = append(c.chainArgs, arg)
	return c.chains, c.chainsErr
}

func (c *chainStore) ListChainHandovers(_ context.Context, ids []uuid.UUID) ([]db.ListChainHandoversRow, error) {
	c.handedAsked = append(c.handedAsked, ids)
	return c.handovers, c.handedErr
}

func (f *fixture) sessionChains() string { return f.session() + "/chains" }

// A conversation's chains are served newest first, each with its own
// hand-overs, by the newest 50 of this conversation.
func TestAConversationsChainsAreServedWithTheirHandovers(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	newer, older := uuid.New(), uuid.New()
	run, from, by := uuid.New(), uuid.New(), uuid.New()
	stopped := time.Unix(1755412400, 0).UTC()
	succeeded, spent, off := "succeeded", "the chain's budget is spent", db.ReasonChainStopped
	f.store.chains = []db.ListSessionChainsRow{
		{ID: newer, MaxHandovers: 5, TokenBudget: 1000, Spent: 40, Path: []string{"scout", "ledger"}, NewestRunID: &run, AtWork: true, Stoppable: true},
		{ID: older, MaxHandovers: 3, TokenBudget: 2000, StoppedAt: &stopped, StoppedBy: &by},
	}
	f.store.handovers = []db.ListChainHandoversRow{
		{ID: uuid.New(), ChainID: older, FromAgent: "scout", ToAgent: "courier", Hop: 1, State: "refused", Reason: &spent},
		{ID: uuid.New(), ChainID: older, FromAgent: "scout", ToAgent: "ledger", Hop: 1, State: "refused", Reason: &off},
		{ID: uuid.New(), ChainID: newer, FromRunID: &from, FromAgent: "scout", ToAgent: "ledger", Hop: 1, State: "started", RunID: &run, RunStatus: &succeeded},
	}

	rec := f.get(t, f.sessionChains())
	if rec.Code != http.StatusOK {
		t.Fatalf("chains = %d: %s", rec.Code, rec.Body)
	}
	var page api.Page[chain]
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 || page.Items[0].ID != newer || page.Items[1].ID != older {
		t.Fatalf("chains = %+v, want the newer then the older", page.Items)
	}
	a, b := page.Items[0], page.Items[1]
	if !a.AtWork || !a.Stoppable || a.RunID == nil || *a.RunID != run || a.Spent != 40 || a.Budget != 1000 ||
		a.MaxHandovers != 5 || !slices.Equal(a.Path, []string{"scout", "ledger"}) {
		t.Errorf("the chain at work = %+v", a)
	}
	if len(a.Handovers) != 1 || a.Handovers[0].ToAgent != "ledger" || a.Handovers[0].FromRunID == nil || *a.Handovers[0].FromRunID != from ||
		a.Handovers[0].RunID == nil || *a.Handovers[0].RunID != run || a.Handovers[0].RunStatus == nil || *a.Handovers[0].RunStatus != succeeded {
		t.Errorf("its hand-overs = %+v", a.Handovers)
	}
	if b.AtWork || b.Stoppable || b.StoppedAt == nil || !b.StoppedAt.Equal(stopped) || b.StoppedBy == nil || *b.StoppedBy != by || b.Path == nil {
		t.Errorf("the stopped chain = %+v", b)
	}
	if len(b.Handovers) != 2 || b.CalledOff != 1 || a.CalledOff != 0 || b.Handovers[0].State != "refused" || b.Handovers[0].Reason == nil || *b.Handovers[0].Reason != spent {
		t.Errorf("its hand-overs = %+v", b.Handovers)
	}
	if got := f.store.chainArgs[0]; got.SessionID != f.sessionID || got.Newest != maxChains {
		t.Errorf("asked for %+v, want this conversation's newest %d", got, maxChains)
	}
	if !slices.Equal(f.store.handedAsked[0], []uuid.UUID{newer, older}) {
		t.Errorf("hand-overs read of %v, want both chains", f.store.handedAsked)
	}
}

// A conversation nothing was handed over in answers an empty list, and its
// hand-overs are never read. A chain with none serves an empty list too.
func TestAConversationWithNoChainsServesAnEmptyList(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if rec := f.get(t, f.sessionChains()); rec.Code != http.StatusOK || rec.Body.String() != "{\"items\":[]}\n" {
		t.Errorf("chains = %d %q, want an empty list", rec.Code, rec.Body)
	}
	if len(f.store.handedAsked) != 0 {
		t.Errorf("read the hand-overs of no chains: %v", f.store.handedAsked)
	}

	f.store.chains = []db.ListSessionChainsRow{{ID: uuid.New()}}
	var raw struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(f.get(t, f.sessionChains()).Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if string(raw.Items[0]["handovers"]) != "[]" || string(raw.Items[0]["path"]) != "[]" {
		t.Errorf("a bare chain = %s, want [] for its path and its hand-overs", raw.Items[0])
	}
}

// Chains are read exactly where the conversation is: another team's, and
// somebody else's direct one, are not found, and nothing of them is read.
func TestChainsAreReadOnlyWhereTheConversationIs(t *testing.T) {
	t.Parallel()
	stranger := uuid.New()
	for name, tc := range map[string]struct {
		set  func(*fixture)
		want int
	}{
		"another team's":            {func(f *fixture) { f.store.sessions[0].TeamID = uuid.New() }, http.StatusNotFound},
		"somebody else's":           {func(f *fixture) { f.store.sessions[0].UserID = &stranger }, http.StatusNotFound},
		"somebody else's, an admin": {func(f *fixture) { f.store.sessions[0].UserID = &stranger; f.authz.moderator = true }, http.StatusOK},
		"none such":                 {func(f *fixture) { f.store.sessions = nil }, http.StatusNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			tc.set(f)
			if rec := f.get(t, f.sessionChains()); rec.Code != tc.want {
				t.Errorf("chains = %d, want %d", rec.Code, tc.want)
			}
			if read := len(f.store.chainArgs) > 0; read != (tc.want == http.StatusOK) {
				t.Errorf("chains read: %v", read)
			}
		})
	}
}

func TestChainsThatCannotBeReadAreAnError(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]func(*fixture){
		"the chains": func(f *fixture) { f.store.chainsErr = errAny },
		"the hand-overs": func(f *fixture) {
			f.store.chains = []db.ListSessionChainsRow{{ID: uuid.New()}}
			f.store.handedErr = errAny
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			set(f)
			if rec := f.get(t, f.sessionChains()); rec.Code != http.StatusInternalServerError {
				t.Errorf("chains = %d, want 500", rec.Code)
			}
		})
	}
}
