// Package access serves who can have a team's agents use its MCP servers,
// their tools and its sandbox.
package access

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/access"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

type Store interface {
	access.Store
	GetSandboxUsedBy(ctx context.Context, teamID uuid.UUID) (string, error)
	ListServersUsedBy(ctx context.Context, teamID uuid.UUID) ([]db.ListServersUsedByRow, error)
	ListToolsUsedBy(ctx context.Context, teamID uuid.UUID) ([]db.ListToolsUsedByRow, error)
	SetSandboxUsedBy(ctx context.Context, arg db.SetSandboxUsedByParams) error
	SetServerUsedBy(ctx context.Context, arg db.SetServerUsedByParams) (int64, error)
	SetToolUsedBy(ctx context.Context, arg db.SetToolUsedByParams) (int64, error)
	ClearToolUsedBy(ctx context.Context, arg db.ClearToolUsedByParams) (bool, error)
	FindTeamMember(ctx context.Context, arg db.FindTeamMemberParams) (string, error)
}

type handler struct {
	logger *slog.Logger
	store  Store
}

// view is who can use what in a team. May is the levels the person asked
// about, the caller unless another is named, may use.
type view struct {
	Sandbox access.Level   `json:"sandbox"`
	Servers []server       `json:"servers"`
	May     []access.Level `json:"may"`
}

type server struct {
	ID     uuid.UUID    `json:"id"`
	Name   string       `json:"name"`
	UsedBy access.Level `json:"used_by"`
	// Tools is how many it has, and Exceptions those set apart from it.
	Tools      int32       `json:"tools"`
	Exceptions []exception `json:"exceptions"`
	// SecretAlsoOn is the team's other servers that hold a secret of this
	// one's and are for more people than it, or a tool of it, is.
	SecretAlsoOn []string `json:"secret_also_on"`
}

// exception is a tool with a level of its own. Found is whether the server
// still has it: one it dropped keeps its level for when it comes back.
type exception struct {
	Tool   string       `json:"tool"`
	UsedBy access.Level `json:"used_by"`
	Found  bool         `json:"found"`
}

// levelRequest is a level. Raw, as null and nothing at all are not the same:
// one puts a tool back with its server, and the other is a mistake.
type levelRequest struct {
	UsedBy json.RawMessage `json:"used_by"`
}

func New(logger *slog.Logger, s Store) *api.Router {
	h := &handler{logger: logger, store: s}

	r := api.NewRouter("/teams")
	r.Get("/{id}/access", h.get)
	r.Put("/{id}/access/sandbox", h.sandbox)
	r.Put("/{id}/access/servers/{serverID}", h.server)
	r.Put("/{id}/access/servers/{serverID}/tools/{tool}", h.tool)
	return r
}

func (h *handler) get(w http.ResponseWriter, r *http.Request) {
	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}
	who := api.Caller(r).ID
	if raw := r.URL.Query().Get("user_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			http.Error(w, "user_id must be a uuid", http.StatusBadRequest)
			return
		}
		if id != who && !h.inTeam(w, r, teamID, id) {
			return
		}
		who = id
	}
	h.write(w, r, teamID, who)
}

// inTeam is whether someone is in the team, and false once the caller is
// answered: what an id outside it may use, as a super admin's may be
// everything, is not the team's to read.
func (h *handler) inTeam(w http.ResponseWriter, r *http.Request, teamID, who uuid.UUID) bool {
	_, err := h.store.FindTeamMember(r.Context(), db.FindTeamMemberParams{TeamID: teamID, UserID: who})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		http.Error(w, "nobody in this team has that id", http.StatusNotFound)
	case err != nil:
		api.Fail(w, h.logger, api.Caller(r), "failed to read who can use what", err)
	}
	return err == nil
}

// write answers with who can use what as it now is, and what who may.
func (h *handler) write(w http.ResponseWriter, r *http.Request, teamID, who uuid.UUID) {
	v, err := h.read(r.Context(), teamID, who)
	if err != nil {
		api.Fail(w, h.logger, api.Caller(r), "failed to read who can use what", err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, v)
}

func (h *handler) read(ctx context.Context, teamID, who uuid.UUID) (view, error) {
	sandbox, err := h.store.GetSandboxUsedBy(ctx, teamID)
	if err != nil {
		return view{}, err
	}
	servers, err := h.store.ListServersUsedBy(ctx, teamID)
	if err != nil {
		return view{}, err
	}
	apart, err := h.store.ListToolsUsedBy(ctx, teamID)
	if err != nil {
		return view{}, err
	}
	held, err := access.Of(ctx, h.store, teamID, &who)
	if err != nil {
		return view{}, err
	}

	of := map[uuid.UUID][]exception{}
	for _, t := range apart {
		of[t.McpServerID] = append(of[t.McpServerID], exception{Tool: t.Tool, UsedBy: access.Level(t.UsedBy), Found: t.Found})
	}
	also, err := secretsAlsoOn(servers, apart)
	if err != nil {
		return view{}, err
	}
	v := view{Sandbox: access.Level(sandbox), Servers: make([]server, 0, len(servers)), May: []access.Level{}}
	for _, s := range servers {
		v.Servers = append(v.Servers, server{
			ID: s.ID, Name: s.Name, UsedBy: access.Level(s.UsedBy), Tools: s.Tools, Exceptions: append([]exception{}, of[s.ID]...),
			SecretAlsoOn: append([]string{}, also[s.ID]...),
		})
	}
	for _, l := range access.Levels {
		if held.May(l) {
			v.May = append(v.May, l)
		}
	}
	return v, nil
}

// level is the body's, and false once the caller is answered. none is
// whether null may be given.
func level(w http.ResponseWriter, r *http.Request, none bool) (*access.Level, bool) {
	var req levelRequest
	if !api.DecodeJSON(w, r, &req) {
		return nil, false
	}
	if none && string(req.UsedBy) == "null" {
		return nil, true
	}
	var l access.Level
	if json.Unmarshal(req.UsedBy, &l) != nil || !l.Known() {
		says := "used_by is required: everyone, members or admins"
		if none {
			says += ", or null to put the tool back with its server"
		}
		http.Error(w, says, http.StatusBadRequest)
		return nil, false
	}
	return &l, true
}

func (h *handler) sandbox(w http.ResponseWriter, r *http.Request) {
	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}
	l, ok := level(w, r, false)
	if !ok {
		return
	}
	if err := h.store.SetSandboxUsedBy(r.Context(), db.SetSandboxUsedByParams{TeamID: teamID, UsedBy: string(*l)}); err != nil {
		api.Fail(w, h.logger, api.Caller(r), "failed to save who can use the sandbox", err)
		return
	}
	h.write(w, r, teamID, api.Caller(r).ID)
}

func (h *handler) server(w http.ResponseWriter, r *http.Request) {
	teamID, id, ok := h.serverOf(w, r)
	if !ok {
		return
	}
	l, ok := level(w, r, false)
	if !ok {
		return
	}
	n, err := h.store.SetServerUsedBy(r.Context(), db.SetServerUsedByParams{ID: id, TeamID: teamID, UsedBy: string(*l)})
	h.saved(w, r, teamID, n > 0, err, "the server")
}

// tool sets one of a server's tools apart from it, or, given null, back with
// it.
func (h *handler) tool(w http.ResponseWriter, r *http.Request) {
	teamID, id, ok := h.serverOf(w, r)
	if !ok {
		return
	}
	l, ok := level(w, r, true)
	if !ok {
		return
	}
	name := r.PathValue("tool")
	if l == nil {
		// One with no level of its own is back with its server already.
		known, err := h.store.ClearToolUsedBy(r.Context(), db.ClearToolUsedByParams{ServerID: id, TeamID: teamID, Tool: name})
		h.saved(w, r, teamID, known, err, "the tool")
		return
	}
	n, err := h.store.SetToolUsedBy(r.Context(), db.SetToolUsedByParams{ServerID: id, TeamID: teamID, Tool: name, UsedBy: string(*l)})
	h.saved(w, r, teamID, n > 0, err, "the tool")
}

func (h *handler) serverOf(w http.ResponseWriter, r *http.Request) (teamID, id uuid.UUID, ok bool) {
	if teamID, ok = api.RequireTeam(w, r, h.logger); !ok {
		return uuid.Nil, uuid.Nil, false
	}
	id, err := uuid.Parse(r.PathValue("serverID"))
	if err != nil {
		http.Error(w, "MCP server id must be a uuid", http.StatusBadRequest)
		return uuid.Nil, uuid.Nil, false
	}
	return teamID, id, true
}

func (h *handler) saved(w http.ResponseWriter, r *http.Request, teamID uuid.UUID, found bool, err error, what string) {
	switch {
	case err != nil:
		api.Fail(w, h.logger, api.Caller(r), fmt.Sprintf("failed to save who can use %s", what), err)
	case !found:
		http.Error(w, "not found", http.StatusNotFound)
	default:
		h.write(w, r, teamID, api.Caller(r).ID)
	}
}

// secretsAlsoOn is, for each server, the others that hold a secret of its
// and are, or have a tool that is, for more people than it, or than the
// strictest of its tools, is.
// An agent reaches the same account through them: whoever sets a level is
// told, as two servers may share one on purpose.
func secretsAlsoOn(servers []db.ListServersUsedByRow, apart []db.ListToolsUsedByRow) (map[uuid.UUID][]string, error) {
	strictest, widest := map[uuid.UUID]access.Level{}, map[uuid.UUID]access.Level{}
	holds := map[string][]db.ListServersUsedByRow{}
	secrets := map[uuid.UUID]map[string]bool{}
	for _, s := range servers {
		strictest[s.ID], widest[s.ID] = access.Level(s.UsedBy), access.Level(s.UsedBy)
		refs, err := access.Refs(s.AuthSecretRef, s.OauthClientSecretRef, s.Env)
		if err != nil {
			return nil, fmt.Errorf("reading what reaches %s: %w", s.Name, err)
		}
		secrets[s.ID] = map[string]bool{}
		for _, ref := range refs {
			if p := access.PathOf(ref); !secrets[s.ID][p] {
				secrets[s.ID][p] = true
				holds[p] = append(holds[p], s)
			}
		}
	}
	for _, t := range apart {
		l := access.Level(t.UsedBy)
		if strictest[t.McpServerID].Wider(l) {
			strictest[t.McpServerID] = l
		}
		if l.Wider(widest[t.McpServerID]) {
			widest[t.McpServerID] = l
		}
	}
	out := map[uuid.UUID][]string{}
	for _, s := range servers {
		for p := range secrets[s.ID] {
			for _, other := range holds[p] {
				if other.ID != s.ID && widest[other.ID].Wider(strictest[s.ID]) {
					out[s.ID] = append(out[s.ID], other.Name)
				}
			}
		}
		slices.Sort(out[s.ID])
		out[s.ID] = slices.Compact(out[s.ID])
	}
	return out, nil
}
