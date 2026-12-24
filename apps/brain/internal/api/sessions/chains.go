package sessions

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// maxChains is how many of a conversation's chains are read: its newest, and
// beside them any older one still at work, which can still be stopped. A client marks the hand-overs of the turns near the end of a conversation;
// one in an older chain keeps what its event said.
const maxChains = 50

// chain is a chain of hand-overs as a reader of its conversation sees it.
type chain struct {
	ID           uuid.UUID `json:"id"`
	MaxHandovers int32     `json:"max_handovers"`
	Path         []string  `json:"path"`
	Spent        int64     `json:"spent"`
	Budget       int64     `json:"budget"`
	// AtWork is a run of it still going, or a hand-over still to deliver.
	AtWork bool `json:"at_work"`
	// Stoppable is whether a person has anything left to stop: false for
	// a chain at work whose runs were all asked to stop already.
	Stoppable bool `json:"stoppable"`
	// RunID is the chain's newest run, which a stop names it by; null once
	// its runs were deleted.
	RunID     *uuid.UUID `json:"run_id"`
	StoppedAt *time.Time `json:"stopped_at"`
	// StoppedBy is the person who stopped it, null when they are not known.
	StoppedBy *uuid.UUID `json:"stopped_by"`
	// CalledOff is how many hand-overs on their way its stop called off.
	CalledOff int64      `json:"called_off"`
	Handovers []handover `json:"handovers"`
}

// handover is one hand-over of a chain and what became of it.
type handover struct {
	ID        uuid.UUID  `json:"id"`
	FromRunID *uuid.UUID `json:"from_run_id"`
	FromAgent string     `json:"from_agent"`
	ToAgent   string     `json:"to_agent"`
	Hop       int32      `json:"hop"`
	State     string     `json:"state"`
	// Reason is why it was refused; null for any other state.
	Reason *string `json:"reason"`
	// RunID is the run it started or joined, and RunStatus how that stands.
	RunID     *uuid.UUID `json:"run_id"`
	RunStatus *string    `json:"run_status"`
}

// listChains answers a conversation's newest chains, newest first, to
// whoever may read the conversation: their runs are its runs. Bounded, so a
// page with no cursor.
func (h *handler) listChains(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)

	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}
	session, ok := h.visible(w, r, teamID)
	if !ok {
		return
	}

	rows, err := h.store.ListSessionChains(r.Context(), db.ListSessionChainsParams{SessionID: session.ID, Newest: maxChains})
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list the conversation's chains", err)
		return
	}
	if len(rows) == 0 {
		api.WriteJSON(w, h.logger, http.StatusOK, api.Page[chain]{Items: []chain{}})
		return
	}

	ids := make([]uuid.UUID, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	handed, err := h.store.ListChainHandovers(r.Context(), ids)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list the chains' hand-overs", err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, api.Page[chain]{Items: chainViews(rows, handed)})
}

func chainViews(rows []db.ListSessionChainsRow, handed []db.ListChainHandoversRow) []chain {
	by := make(map[uuid.UUID][]handover, len(rows))
	off := map[uuid.UUID]int64{}
	for _, ho := range handed {
		if ho.Reason != nil && *ho.Reason == db.ReasonChainStopped {
			off[ho.ChainID]++
		}
		by[ho.ChainID] = append(by[ho.ChainID], handover{
			ID: ho.ID, FromRunID: ho.FromRunID, FromAgent: ho.FromAgent, ToAgent: ho.ToAgent,
			Hop: ho.Hop, State: ho.State, Reason: ho.Reason, RunID: ho.RunID, RunStatus: ho.RunStatus,
		})
	}
	out := make([]chain, len(rows))
	for i, c := range rows {
		out[i] = chain{
			ID: c.ID, MaxHandovers: c.MaxHandovers, Path: c.Path, Spent: c.Spent, Budget: int64(c.TokenBudget),
			AtWork: c.AtWork, Stoppable: c.Stoppable, RunID: c.NewestRunID,
			StoppedAt: c.StoppedAt, StoppedBy: c.StoppedBy, CalledOff: off[c.ID], Handovers: by[c.ID],
		}
		if out[i].Path == nil {
			out[i].Path = []string{}
		}
		if out[i].Handovers == nil {
			out[i].Handovers = []handover{}
		}
	}
	return out
}
