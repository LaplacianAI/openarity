// Package memories is how people read and write what a team's agents
// remember by hand: the team's, an agent's and a group conversation's under
// /memories, and a person's own under /me/memories, which nobody else reads.
// The rules are internal/memory's; this is their HTTP face.
package memories

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/authz"
	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

const (
	// writeTeam is what the team's memory takes by hand; an agent's takes
	// writeAgent, as changing the agent does.
	writeTeam  = authz.Action(memory.WriteAction)
	writeAgent = authz.Action("agent:write")
	// readConversations is what a group conversation's memory takes, to read
	// or write: it says what the conversation settled, and only those who may
	// read every conversation do.
	readConversations = authz.Action("session:read_all")
	maxBody           = 16 << 10
)

var statuses = []string{memory.Active, memory.Replaced, memory.Dropped}

// Reads is what the routes read; writes go through the memory service.
type Reads interface {
	GetMemory(ctx context.Context, arg db.GetMemoryParams) (db.Memory, error)
	ListMemories(ctx context.Context, arg db.ListMemoriesParams) ([]db.Memory, error)
	MemoryHistory(ctx context.Context, arg db.MemoryHistoryParams) ([]db.Memory, error)
}

type handler struct {
	logger  *slog.Logger
	reads   Reads
	authz   api.Authorizer
	service *memory.Service
	now     func() time.Time
}

// New serves the team's memories and each person's own.
func New(logger *slog.Logger, reads Reads, a api.Authorizer, service *memory.Service) *api.Router {
	h := &handler{logger: logger, reads: reads, authz: a, service: service, now: time.Now}

	r := api.NewRouter("/teams")
	r.Get("/{id}/memories", h.list)
	r.Post("/{id}/memories", h.add)
	r.Get("/{id}/memories/{memoryID}", h.get)
	r.Get("/{id}/memories/{memoryID}/history", h.history)
	r.Patch("/{id}/memories/{memoryID}", h.edit)
	r.Delete("/{id}/memories/{memoryID}", h.drop)
	r.Post("/{id}/memories/{memoryID}/restore", h.restore)
	r.Get("/{id}/me/memories", h.listMine)
	r.Post("/{id}/me/memories", h.addMine)
	r.Delete("/{id}/me/memories", h.forget)
	r.Patch("/{id}/me/memories/{memoryID}", h.editMine)
	r.Delete("/{id}/me/memories/{memoryID}", h.deleteMine)
	return r
}

func (h *handler) can(r *http.Request, u *auth.User, team uuid.UUID, action authz.Action) bool {
	ok, err := h.authz.Can(r.Context(), u, action, authz.Resource{TeamID: team})
	if err != nil {
		h.logger.ErrorContext(r.Context(), "failed to check "+string(action), "error", err, "team_id", team)
		return false
	}
	return ok
}

// mayRead is whether the caller may read a scope's memories: a group
// conversation's takes reading every conversation; a person's is never read
// here.
func (h *handler) mayRead(r *http.Request, team uuid.UUID, scope memory.Scope) bool {
	switch scope {
	case memory.Team, memory.Agent:
		return true
	case memory.Conversation:
		return h.can(r, api.Caller(r), team, readConversations)
	case memory.User:
		// Never reached: found and ownerOf refuse a person's own first. Listed
		// so the switch names every scope.
		return false
	default:
		return false
	}
}

// mayWrite is whether the caller may change a scope's memories by hand.
func (h *handler) mayWrite(r *http.Request, team uuid.UUID, scope memory.Scope) bool {
	u := api.Caller(r)
	switch scope {
	case memory.Team:
		return h.can(r, u, team, writeTeam)
	case memory.Agent:
		return h.can(r, u, team, writeAgent)
	case memory.Conversation:
		return h.can(r, u, team, readConversations)
	case memory.User:
		return false
	default:
		return false
	}
}

func (h *handler) list(w http.ResponseWriter, r *http.Request) {
	team, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}
	o, ok := ownerFromQuery(w, r)
	if !ok {
		return
	}
	if !h.mayRead(r, team, o.Scope) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	h.page(w, r, team, o)
}

func (h *handler) listMine(w http.ResponseWriter, r *http.Request) {
	team, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}
	h.page(w, r, team, memory.Owner{Scope: memory.User, UserID: api.Caller(r).ID})
}

func (h *handler) page(w http.ResponseWriter, r *http.Request, team uuid.UUID, o memory.Owner) {
	u := api.Caller(r)
	asked, ok := api.OneOf(w, r, "status", statuses)
	if !ok {
		return
	}
	if len(asked) == 0 {
		asked = []string{memory.Active}
	}
	limit, ok := api.Limit(w, r)
	if !ok {
		return
	}
	q, ok := api.Query(w, r)
	if !ok {
		return
	}
	agent, session, user := o.IDs()
	p := db.ListMemoriesParams{
		TeamID: team, Scope: string(o.Scope), AgentID: agent, SessionID: session, UserID: user,
		Statuses: asked, PageSize: limit + 1,
	}
	if q != "" {
		p.Q = &q
	}
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		var c cursor
		if !api.DecodeCursor(w, raw, &c) {
			return
		}
		p.UseCursor, p.AfterCreatedAt, p.AfterID = true, c.CreatedAt, c.ID
	}
	rows, err := h.reads.ListMemories(r.Context(), p)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list memories", err)
		return
	}
	today := memory.Today(h.now())
	out, err := api.MapPage(rows, limit,
		func(m db.Memory) any { return cursor{CreatedAt: m.CreatedAt, ID: m.ID} },
		func(m db.Memory) view { return viewOf(m, today.Time) })
	if err != nil {
		api.Fail(w, h.logger, u, "failed to page memories", err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, out)
}

type cursor struct {
	CreatedAt time.Time `json:"created_at"`
	ID        uuid.UUID `json:"id"`
}

func (h *handler) add(w http.ResponseWriter, r *http.Request) {
	team, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}
	var req addRequest
	if !api.DecodeJSONWithin(w, r, &req, maxBody) {
		return
	}
	o, ok := ownerOf(w, req)
	if !ok {
		return
	}
	if !h.mayWrite(r, team, o.Scope) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	until, ok := dateOf(w, req.ValidUntil)
	if !ok {
		return
	}
	m, err := h.service.Add(r.Context(), team, o, memory.Draft{Text: req.Text, Always: req.Always, ValidUntil: until}, api.Caller(r).ID)
	if err != nil {
		h.answer(w, r, "failed to add a memory", err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusCreated, viewOf(m, memory.Today(h.now()).Time))
}

func (h *handler) addMine(w http.ResponseWriter, r *http.Request) {
	team, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}
	var req mineRequest
	if !api.DecodeJSONWithin(w, r, &req, maxBody) {
		return
	}
	until, ok := dateOf(w, req.ValidUntil)
	if !ok {
		return
	}
	u := api.Caller(r)
	o := memory.Owner{Scope: memory.User, UserID: u.ID}
	m, err := h.service.Add(r.Context(), team, o, memory.Draft{Text: req.Text, Always: req.Always, ValidUntil: until}, u.ID)
	if err != nil {
		h.answer(w, r, "failed to add a memory", err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusCreated, viewOf(m, memory.Today(h.now()).Time))
}

// found is the team's memory the path names, when the caller may read it, or
// the response already written. A person's own is never found here.
func (h *handler) found(w http.ResponseWriter, r *http.Request) (uuid.UUID, db.Memory, bool) {
	team, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return uuid.Nil, db.Memory{}, false
	}
	id, ok := memoryID(w, r)
	if !ok {
		return uuid.Nil, db.Memory{}, false
	}
	m, err := h.reads.GetMemory(r.Context(), db.GetMemoryParams{TeamID: team, ID: id})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && memory.Scope(m.Scope) == memory.User) {
		http.Error(w, "memory not found", http.StatusNotFound)
		return uuid.Nil, db.Memory{}, false
	}
	if err != nil {
		api.Fail(w, h.logger, api.Caller(r), "failed to read a memory", err)
		return uuid.Nil, db.Memory{}, false
	}
	if !h.mayRead(r, team, memory.Scope(m.Scope)) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return uuid.Nil, db.Memory{}, false
	}
	return team, m, true
}

// mine is the caller's own memory the path names, or the response already
// written: another person's is not found, never forbidden.
func (h *handler) mine(w http.ResponseWriter, r *http.Request) (uuid.UUID, db.Memory, bool) {
	team, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return uuid.Nil, db.Memory{}, false
	}
	id, ok := memoryID(w, r)
	if !ok {
		return uuid.Nil, db.Memory{}, false
	}
	m, err := h.reads.GetMemory(r.Context(), db.GetMemoryParams{TeamID: team, ID: id})
	u := api.Caller(r)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (m.UserID == nil || *m.UserID != u.ID)) {
		http.Error(w, "memory not found", http.StatusNotFound)
		return uuid.Nil, db.Memory{}, false
	}
	if err != nil {
		api.Fail(w, h.logger, u, "failed to read a memory", err)
		return uuid.Nil, db.Memory{}, false
	}
	return team, m, true
}

func (h *handler) get(w http.ResponseWriter, r *http.Request) {
	_, m, ok := h.found(w, r)
	if !ok {
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, viewOf(m, memory.Today(h.now()).Time))
}

func (h *handler) history(w http.ResponseWriter, r *http.Request) {
	team, m, ok := h.found(w, r)
	if !ok {
		return
	}
	rows, err := h.reads.MemoryHistory(r.Context(), db.MemoryHistoryParams{TeamID: team, ID: m.ID})
	if err != nil {
		api.Fail(w, h.logger, api.Caller(r), "failed to read a memory's history", err)
		return
	}
	today := memory.Today(h.now()).Time
	out := make([]view, 0, len(rows))
	for _, row := range rows {
		out = append(out, viewOf(row, today))
	}
	api.WriteJSON(w, h.logger, http.StatusOK, out)
}

func (h *handler) edit(w http.ResponseWriter, r *http.Request) {
	team, m, ok := h.found(w, r)
	if !ok {
		return
	}
	if !h.mayWrite(r, team, memory.Scope(m.Scope)) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	h.change(w, r, team, m)
}

func (h *handler) editMine(w http.ResponseWriter, r *http.Request) {
	team, m, ok := h.mine(w, r)
	if !ok {
		return
	}
	h.change(w, r, team, m)
}

// change edits m by what the request sends, the rest kept as it is.
func (h *handler) change(w http.ResponseWriter, r *http.Request, team uuid.UUID, m db.Memory) {
	var req editRequest
	if !api.DecodeJSONWithin(w, r, &req, maxBody) {
		return
	}
	d := memory.DraftOf(m)
	if req.Text != nil {
		d.Text = *req.Text
	}
	if req.Always != nil {
		d.Always = *req.Always
	}
	if req.ValidUntil.Set {
		until, ok := dateOf(w, req.ValidUntil.Value)
		if !ok {
			return
		}
		d.ValidUntil = until
	}
	out, err := h.service.Edit(r.Context(), team, m.ID, d, api.Caller(r).ID)
	if err != nil {
		h.answer(w, r, "failed to edit a memory", err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, viewOf(out, memory.Today(h.now()).Time))
}

func (h *handler) drop(w http.ResponseWriter, r *http.Request) {
	team, m, ok := h.found(w, r)
	if !ok {
		return
	}
	if !h.mayWrite(r, team, memory.Scope(m.Scope)) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if err := h.service.Drop(r.Context(), team, m.ID, api.Caller(r).ID); err != nil {
		h.answer(w, r, "failed to drop a memory", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) restore(w http.ResponseWriter, r *http.Request) {
	team, m, ok := h.found(w, r)
	if !ok {
		return
	}
	if !h.mayWrite(r, team, memory.Scope(m.Scope)) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	out, err := h.service.Restore(r.Context(), team, m.ID, api.Caller(r).ID)
	if err != nil {
		h.answer(w, r, "failed to restore a memory", err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, viewOf(out, memory.Today(h.now()).Time))
}

func (h *handler) deleteMine(w http.ResponseWriter, r *http.Request) {
	team, m, ok := h.mine(w, r)
	if !ok {
		return
	}
	if err := h.service.Delete(r.Context(), team, m.ID, api.Caller(r).ID); err != nil {
		h.answer(w, r, "failed to delete a memory", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) forget(w http.ResponseWriter, r *http.Request) {
	team, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}
	n, err := h.service.Forget(r.Context(), team, api.Caller(r).ID)
	if err != nil {
		h.answer(w, r, "failed to forget memories", err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, forgotten{Deleted: n})
}

// answer writes a refusal as the status it is, or a failure as a 500.
func (h *handler) answer(w http.ResponseWriter, r *http.Request, msg string, err error) {
	switch memory.KindOf(err) {
	case memory.Invalid:
		http.Error(w, err.Error(), http.StatusBadRequest)
	case memory.NotFound:
		http.Error(w, err.Error(), http.StatusNotFound)
	case memory.Conflict, memory.Limit, memory.Off:
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		api.Fail(w, h.logger, api.Caller(r), msg, err)
	}
}

// ownerFromQuery is the owner a list asks for: the team's unless it names an
// agent or a conversation.
func ownerFromQuery(w http.ResponseWriter, r *http.Request) (memory.Owner, bool) {
	q := r.URL.Query()
	req := addRequest{Scope: q.Get("scope")}
	for name, into := range map[string]**uuid.UUID{"agent": &req.AgentID, "session": &req.SessionID} {
		raw := q.Get(name)
		if raw == "" {
			continue
		}
		id, err := uuid.Parse(raw)
		if err != nil {
			http.Error(w, name+" must be a uuid", http.StatusBadRequest)
			return memory.Owner{}, false
		}
		*into = &id
	}
	if req.Scope == "" {
		switch {
		case req.AgentID != nil:
			req.Scope = string(memory.Agent)
		case req.SessionID != nil:
			req.Scope = string(memory.Conversation)
		default:
			req.Scope = string(memory.Team)
		}
	}
	return ownerOf(w, req)
}

// ownerOf is the owner a request names, held to its scope: one id, the one
// the scope takes. A person's own memory is never named here.
func ownerOf(w http.ResponseWriter, req addRequest) (memory.Owner, bool) {
	scope, ok := memory.ParseScope(req.Scope)
	if !ok || scope == memory.User {
		http.Error(w, "scope must be team, agent or conversation; a person's own memory is under /me/memories", http.StatusBadRequest)
		return memory.Owner{}, false
	}
	o := memory.Owner{Scope: scope}
	switch scope {
	case memory.Agent:
		if req.AgentID == nil || req.SessionID != nil {
			http.Error(w, "an agent's memory names agent_id, and no session_id", http.StatusBadRequest)
			return memory.Owner{}, false
		}
		o.AgentID = *req.AgentID
	case memory.Conversation:
		if req.SessionID == nil || req.AgentID != nil {
			http.Error(w, "a conversation's memory names session_id, and no agent_id", http.StatusBadRequest)
			return memory.Owner{}, false
		}
		o.SessionID = *req.SessionID
	case memory.Team, memory.User:
		fallthrough
	default:
		if req.AgentID != nil || req.SessionID != nil {
			http.Error(w, "the team's memory names no agent_id or session_id", http.StatusBadRequest)
			return memory.Owner{}, false
		}
	}
	return o, true
}

func memoryID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("memoryID"))
	if err != nil {
		http.Error(w, "memory id must be a uuid", http.StatusBadRequest)
		return uuid.Nil, false
	}
	return id, true
}

// dateOf reads a YYYY-MM-DD date, or nil for none.
func dateOf(w http.ResponseWriter, raw *string) (*time.Time, bool) {
	if raw == nil {
		return nil, true
	}
	t, err := time.Parse(time.DateOnly, *raw)
	if err != nil {
		http.Error(w, "valid_until must be a date, YYYY-MM-DD", http.StatusBadRequest)
		return nil, false
	}
	return &t, true
}

func viewOf(m db.Memory, today time.Time) view {
	v := view{
		ID: m.ID, Scope: m.Scope, AgentID: m.AgentID, SessionID: m.SessionID,
		Text: m.Text, Always: m.Always, Status: m.Status, Replaces: m.Replaces, Source: m.Source,
		CreatedBy: m.CreatedBy, CreatedAt: m.CreatedAt, ChangedBy: m.ChangedBy, ChangedAt: m.ChangedAt, UsedAt: m.UsedAt,
	}
	if m.ValidUntil.Valid {
		s := m.ValidUntil.Time.Format(time.DateOnly)
		v.ValidUntil = &s
		v.Ended = m.ValidUntil.Time.Before(today)
	}
	return v
}
