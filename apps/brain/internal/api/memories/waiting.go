package memories

import (
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/authz"
	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/proposals"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// What was found in the caller's private chats, and waits for them. Every
// route here is about the caller alone: another person's is not found, for an
// admin too.

// approve is what deciding a memory the team would share takes.
const approve = authz.Action("improvement:approve")

func (h *handler) listWaiting(w http.ResponseWriter, r *http.Request) {
	team, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}
	limit, ok := api.Limit(w, r)
	if !ok {
		return
	}
	var after *cursor
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		after = &cursor{}
		if !api.DecodeCursor(w, raw, after) {
			return
		}
	}
	u := api.Caller(r)
	rows, err := h.reads.ListWaitingFacts(r.Context(), db.ListWaitingFactsParams{
		TeamID: team, UserID: u.ID, PageSize: limit + 1,
		UseCursor: after != nil, AfterCreatedAt: after.at(), AfterID: after.id(),
	})
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list what waits for the caller", err)
		return
	}
	out, err := api.MapPage(rows, limit,
		func(f db.ListWaitingFactsRow) any { return cursor{CreatedAt: f.CreatedAt, ID: f.ID} }, waitingOf)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to page what waits for the caller", err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, out)
}

func waitingOf(f db.ListWaitingFactsRow) waitingView {
	v := waitingView{
		ID: f.ID, Scope: f.Scope, Text: f.Text, SessionID: f.SessionID, Seen: f.Times, LastSaidAt: f.LastAt,
	}
	if memory.Scope(f.Scope) == memory.Agent {
		v.AgentID, v.Agent = f.AgentID, &f.Agent
	}
	if f.ValidUntil.Valid {
		s := f.ValidUntil.Time.Format(time.DateOnly)
		v.ValidUntil = &s
	}
	if f.Changes != nil && f.ChangesText != "" {
		v.Replaces = &replacing{ID: *f.Changes, Text: f.ChangesText}
	}
	return v
}

// keep is the caller's yes. One for the team is proposed to its approvers, and
// approved at once when the caller is one.
func (h *handler) keep(w http.ResponseWriter, r *http.Request) {
	team, id, ok := h.suggestion(w, r)
	if !ok {
		return
	}
	var req keepRequest
	if !api.DecodeJSONWithin(w, r, &req, maxBody) {
		return
	}
	u := api.Caller(r)
	got, err := h.answers.Keep(r.Context(), team, u.ID, id, req.Text)
	if err != nil {
		h.answer(w, r, "failed to keep a suggestion", err)
		return
	}
	v := keptView{Status: keptNow, MemoryID: got.Memory, ProposalID: got.Proposal}
	switch {
	case got.Known:
		v.Status = keptKnown
	case got.Proposal != nil:
		v.Status = keptShared
		if h.can(r, u, team, approve) && h.mayWrite(r, team, got.Scope) {
			h.approveOwn(r, team, &v)
		}
	}
	api.WriteJSON(w, h.logger, http.StatusOK, v)
}

// approveOwn approves what the caller just shared. Failing leaves it where
// it is: in Improvements, for anyone who may approve it.
func (h *handler) approveOwn(r *http.Request, team uuid.UUID, v *keptView) {
	u := api.Caller(r)
	done, err := h.decider.Decide(r.Context(), team, *v.ProposalID, u.ID, proposals.ActionApprove)
	if err != nil {
		h.logger.WarnContext(r.Context(), "A shared fact is left for an approver",
			"team_id", team, "improvement_id", *v.ProposalID, "error", err)
		return
	}
	v.Status = keptNow
	if p, err := proposals.Decode(done); err == nil {
		v.MemoryID = p.After.CreatedMemory
	}
}

func (h *handler) decline(w http.ResponseWriter, r *http.Request) {
	team, id, ok := h.suggestion(w, r)
	if !ok {
		return
	}
	if err := h.answers.Decline(r.Context(), team, api.Caller(r).ID, id); err != nil {
		h.answer(w, r, "failed to decline a suggestion", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) suggestion(w http.ResponseWriter, r *http.Request) (team, id uuid.UUID, ok bool) {
	if team, ok = api.RequireTeam(w, r, h.logger); !ok {
		return uuid.Nil, uuid.Nil, false
	}
	id, err := uuid.Parse(r.PathValue("requestID"))
	if err != nil {
		http.Error(w, "suggestion id must be a uuid", http.StatusBadRequest)
		return uuid.Nil, uuid.Nil, false
	}
	return team, id, true
}

func (h *handler) learning(w http.ResponseWriter, r *http.Request) {
	team, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}
	h.writeLearning(w, r, team)
}

func (h *handler) setLearning(w http.ResponseWriter, r *http.Request) {
	team, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}
	var req learningRequest
	if !api.DecodeJSONWithin(w, r, &req, maxBody) {
		return
	}
	if req.Mine == nil {
		http.Error(w, "mine is required: whether agents learn from your private chats", http.StatusBadRequest)
		return
	}
	u := api.Caller(r)
	if _, err := h.reads.SetMyLearning(r.Context(), db.SetMyLearningParams{TeamID: team, UserID: u.ID, Mine: *req.Mine}); err != nil {
		api.Fail(w, h.logger, u, "failed to save whether the caller's chats are learned from", err)
		return
	}
	h.writeLearning(w, r, team)
}

func (h *handler) writeLearning(w http.ResponseWriter, r *http.Request, team uuid.UUID) {
	u := api.Caller(r)
	got, err := h.reads.GetLearning(r.Context(), db.GetLearningParams{TeamID: team, UserID: u.ID, Keeps: memory.WriteAction})
	if errors.Is(err, pgx.ErrNoRows) {
		// A super admin who is not in the team has no chats in it to learn from.
		http.Error(w, "you are not a member of this team", http.StatusNotFound)
		return
	}
	if err != nil {
		api.Fail(w, h.logger, u, "failed to read whether the caller's chats are learned from", err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, learning{Team: got.Team, Mine: got.Mine})
}
