package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/harness"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/dbkeys"
)

const codeUniqueViolation = "23505"

var grantConstraints = []string{"agent_mcp_servers_server_in_team", "agent_skills_skill_in_team"}

type Store interface {
	GetAgent(ctx context.Context, id uuid.UUID) (db.Agent, error)
	ListAgentsByTeam(ctx context.Context, arg db.ListAgentsByTeamParams) ([]db.ListAgentsByTeamRow, error)
	ListAgentMCPServers(ctx context.Context, agentID uuid.UUID) ([]db.AgentMcpServer, error)
	ListAgentSkills(ctx context.Context, agentID uuid.UUID) ([]uuid.UUID, error)
	ListAgentDelegates(ctx context.Context, agentID uuid.UUID) ([]uuid.UUID, error)
	ListAgentToolNotes(ctx context.Context, agentID uuid.UUID) ([]db.AgentToolNote, error)
	DeleteAgent(ctx context.Context, id uuid.UUID) error
	ListAgentHolders(ctx context.Context, agentID uuid.UUID) ([]db.ListAgentHoldersRow, error)
	InTx(ctx context.Context, fn func(harness.AgentQueries) error) error
}

type handler struct {
	logger *slog.Logger
	store  Store
	loops  []string
	authz  api.Authorizer
}

type grants struct {
	servers   []harness.ServerGrant
	skills    []uuid.UUID
	delegates []uuid.UUID
	notes     []harness.ToolNote
}

func New(logger *slog.Logger, s Store, loops []string, a api.Authorizer) *api.Router {
	h := &handler{logger: logger, store: s, loops: loops, authz: a}

	r := api.NewRouter("/teams")
	r.Get("/{id}/agents", h.list)
	r.Post("/{id}/agents", h.create)
	r.Get("/{id}/agents/{agentID}", h.get)
	r.Put("/{id}/agents/{agentID}", h.replace)
	r.Delete("/{id}/agents/{agentID}", h.delete)

	return r
}

func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)

	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}

	req, ok := readRequest(w, r, h.loops, nameNow)
	if !ok {
		return
	}
	if req.Kind != "" && req.Kind != harness.KindCustom {
		http.Error(w, "kind must be custom: the other kinds are agents the brain provides", http.StatusBadRequest)
		return
	}

	params, err := harness.Columns(req)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to encode agent", err)
		return
	}
	params.TeamID, params.Kind = teamID, string(harness.KindCustom)

	var row db.Agent
	err = h.store.InTx(r.Context(), func(q harness.AgentQueries) error {
		var err error
		if row, err = q.CreateAgent(r.Context(), params); err != nil {
			return err
		}
		return harness.Grant(r.Context(), q, row, req)
	})
	if h.writeFailed(w, u, err) {
		return
	}

	h.write(w, u, http.StatusCreated, row, requested(req))
}

func (h *handler) replace(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)

	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}

	// Everything but the name is checked before the agent is read; the name
	// once it is known whether it is the agent's own, which is taken as it is,
	// so an agent named before the name rule can be changed without a rename.
	req, ok := readRequest(w, r, h.loops, nameLater)
	if !ok {
		return
	}

	current, ok := h.find(w, r, u, teamID)
	if !ok {
		return
	}
	if req.Name != current.Name {
		if err := harness.Validate(req, h.loops); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if req.Kind != "" && string(req.Kind) != current.Kind {
		http.Error(w, "kind cannot change: this agent is "+current.Kind, http.StatusBadRequest)
		return
	}
	if slices.Contains(req.Delegates, current.ID) {
		http.Error(w, "an agent cannot list itself", http.StatusBadRequest)
		return
	}

	params, err := harness.Columns(req)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to encode agent", err)
		return
	}

	var row db.Agent
	err = h.store.InTx(r.Context(), func(q harness.AgentQueries) error {
		var err error
		if row, err = q.UpdateAgent(r.Context(), harness.UpdateParams(current.ID, params)); err != nil {
			return err
		}
		return harness.Regrant(r.Context(), q, row, req)
	})
	if h.writeFailed(w, u, err) {
		return
	}

	// A replace leaves the notes as they are; the answer shows them.
	notes, err := h.store.ListAgentToolNotes(r.Context(), row.ID)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list agent tool notes", err)
		return
	}
	g := requested(req)
	g.notes = toolNotes(notes)
	h.write(w, u, http.StatusOK, row, g)
}

func (h *handler) get(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)

	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}

	row, ok := h.find(w, r, u, teamID)
	if !ok {
		return
	}

	servers, err := h.store.ListAgentMCPServers(r.Context(), row.ID)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list agent servers", err)
		return
	}
	skills, err := h.store.ListAgentSkills(r.Context(), row.ID)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list agent skills", err)
		return
	}
	delegates, err := h.store.ListAgentDelegates(r.Context(), row.ID)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list agent delegates", err)
		return
	}
	notes, err := h.store.ListAgentToolNotes(r.Context(), row.ID)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list agent tool notes", err)
		return
	}

	g := stored(servers, skills, delegates)
	g.notes = toolNotes(notes)
	h.write(w, u, http.StatusOK, row, g)
}

func (h *handler) delete(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)

	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}

	row, ok := h.find(w, r, u, teamID)
	if !ok {
		return
	}

	if err := h.store.DeleteAgent(r.Context(), row.ID); err != nil {
		if dbkeys.IsAgentHeld(err) {
			h.refuseHeld(w, r, u, teamID, row.ID)
			return
		}
		api.Fail(w, h.logger, u, "failed to delete agent", err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// refuseHeld answers a delete refused because bots or channels hold the
// agent: a 409 naming them, so the person knows what to give another agent
// first, or, to a caller who may not read channels, saying how many. Ones
// let go between the refusal and the naming leave it naming none, which a
// retry settles.
func (h *handler) refuseHeld(w http.ResponseWriter, r *http.Request, u *auth.User, teamID, agent uuid.UUID) {
	holders, err := h.store.ListAgentHolders(r.Context(), agent)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list what holds an agent", err)
		return
	}
	if len(holders) == 0 {
		http.Error(w, "a bot or a channel held the agent; try again", http.StatusConflict)
		return
	}
	// A caller who may delete an agent but not read channels is told how
	// many hold it, not which.
	if !api.Can(r, h.logger, h.authz, u, teamID, api.ReadChannels) {
		http.Error(w, fmt.Sprintf("the agent is held by %d bots or channels you may not read; someone who may read channels can give them another agent first", len(holders)), http.StatusConflict)
		return
	}
	// Each name is quoted whole, so one holding a quote or a comma still
	// reads as one.
	names := make([]string, len(holders))
	for i, o := range holders {
		names[i] = fmt.Sprintf("channel %q", o.Channel)
		if o.Bot != "" {
			names[i] = fmt.Sprintf("bot %q in %q", o.Bot, o.Channel)
		}
	}
	http.Error(w, "the agent is held by "+strings.Join(names, ", ")+"; give them another agent first", http.StatusConflict)
}

func (h *handler) list(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)

	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}

	limit, ok := api.Limit(w, r)
	if !ok {
		return
	}

	params, ok := page(w, r, teamID, limit)
	if !ok {
		return
	}

	rows, err := h.store.ListAgentsByTeam(r.Context(), params)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list agents", err)
		return
	}

	out, err := api.MapPage(rows, limit,
		func(row db.ListAgentsByTeamRow) any {
			return agentCursor{CreatedAt: row.Agent.CreatedAt, ID: row.Agent.ID}
		},
		viewListed,
	)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to page agents", err)
		return
	}

	api.WriteJSON(w, h.logger, http.StatusOK, out)
}

func (h *handler) find(w http.ResponseWriter, r *http.Request, u *auth.User, teamID uuid.UUID) (db.Agent, bool) {
	id, err := uuid.Parse(r.PathValue("agentID"))
	if err != nil {
		http.Error(w, "agent id must be a uuid", http.StatusBadRequest)
		return db.Agent{}, false
	}

	row, err := h.store.GetAgent(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && row.TeamID != teamID) {
		http.Error(w, "not found", http.StatusNotFound)
		return db.Agent{}, false
	}
	if err != nil {
		api.Fail(w, h.logger, u, "failed to read agent", err)
		return db.Agent{}, false
	}

	return row, true
}

func (h *handler) writeFailed(w http.ResponseWriter, u *auth.User, err error) bool {
	if err == nil {
		return false
	}

	var pgErr *pgconn.PgError
	isPG := errors.As(err, &pgErr)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		http.Error(w, "not found", http.StatusNotFound)
	case isPG && pgErr.Code == codeUniqueViolation:
		http.Error(w, "an agent with that name already exists", http.StatusConflict)
	case isPG && pgErr.ConstraintName == "agent_delegates_delegate_in_team":
		http.Error(w, "a listed delegate is not an agent in this team", http.StatusBadRequest)
	case isPG && pgErr.ConstraintName == "agent_delegates_not_self":
		http.Error(w, "an agent cannot list itself", http.StatusBadRequest)
	case isPG && slices.Contains(grantConstraints, pgErr.ConstraintName):
		http.Error(w, "a granted server or skill does not exist in this team", http.StatusBadRequest)
	default:
		api.Fail(w, h.logger, u, "failed to write agent", err)
	}
	return true
}

func (h *handler) write(w http.ResponseWriter, u *auth.User, status int, row db.Agent, g grants) {
	out, err := view(row, g)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to read agent", err)
		return
	}

	api.WriteJSON(w, h.logger, status, out)
}

// When the name of the agent a body describes is checked: with the rest, or
// later, once it is known whether it is a stored agent's own.
const (
	nameNow   = false
	nameLater = true
)

// readRequest is the agent the body describes, checked; with later, its name
// is left for the caller to check (any name but an empty one passes here).
func readRequest(w http.ResponseWriter, r *http.Request, loops []string, later bool) (harness.Request, bool) {
	var req harness.Request
	if !api.DecodeJSON(w, r, &req) {
		return harness.Request{}, false
	}

	kept := ""
	if later {
		kept = req.Name
	}
	if err := harness.ValidateKeeping(req, loops, kept); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return harness.Request{}, false
	}

	return req, true
}

func requested(req harness.Request) grants {
	g := grants{servers: slices.Clone(req.MCPServers), skills: slices.Clone(req.Skills), delegates: slices.Clone(req.Delegates)}
	slices.SortFunc(g.servers, func(a, b harness.ServerGrant) int { return bytes.Compare(a.ID[:], b.ID[:]) })
	slices.SortFunc(g.skills, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	slices.SortFunc(g.delegates, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return g
}

func stored(rows []db.AgentMcpServer, skills, delegates []uuid.UUID) grants {
	servers := make([]harness.ServerGrant, len(rows))
	for i, row := range rows {
		servers[i] = harness.ServerGrant{ID: row.McpServerID, Allow: row.Allow}
	}
	return grants{servers: servers, skills: skills, delegates: delegates}
}

func page(w http.ResponseWriter, r *http.Request, teamID uuid.UUID, limit int32) (db.ListAgentsByTeamParams, bool) {
	params := db.ListAgentsByTeamParams{TeamID: teamID, PageSize: limit + 1}
	q, ok := api.Query(w, r)
	if !ok {
		return params, false
	}
	params.Q = q

	raw := r.URL.Query().Get("cursor")
	if raw == "" {
		return params, true
	}

	var c agentCursor
	if !api.DecodeCursor(w, raw, &c) {
		return params, false
	}

	params.UseCursor = true
	params.AfterCreatedAt = c.CreatedAt
	params.AfterID = c.ID
	return params, true
}

func view(row db.Agent, g grants) (detail, error) {
	d := detail{
		summary:            viewSummary(row),
		Instructions:       row.Instructions,
		MaxSteps:           row.MaxSteps,
		TokenBudget:        row.TokenBudget,
		SteerContinuations: row.SteerContinuations,
		Parser:             row.Parser,
		MCPServers:         g.servers,
		Skills:             g.skills,
		Delegation:         row.Delegation,
		Delegates:          g.delegates,
		Web:                row.Web,
		Browser:            row.Browser,
		Workspace:          row.Workspace,
		Schedule:           row.Schedule,
		Code:               row.Code,
		ToolNotes:          g.notes,
	}
	if d.ToolNotes == nil {
		d.ToolNotes = []harness.ToolNote{}
	}
	if d.MCPServers == nil {
		d.MCPServers = []harness.ServerGrant{}
	}
	if d.Skills == nil {
		d.Skills = []uuid.UUID{}
	}
	if d.Delegates == nil {
		d.Delegates = []uuid.UUID{}
	}

	if row.OutputSchema != nil {
		var o harness.OutputSchema
		if err := json.Unmarshal(row.OutputSchema, &o); err != nil {
			return detail{}, err
		}
		d.OutputSchema = &o
	}

	if row.ParserModelName != nil {
		d.ParserModel = &harness.ParserModel{Name: *row.ParserModelName, MaxTokens: row.ParserMaxTokens, Temperature: row.ParserTemperature}
	}

	return d, nil
}

func viewSummary(row db.Agent) summary {
	return summary{
		ID: row.ID, TeamID: row.TeamID, Name: row.Name, Description: row.Description,
		Kind:      harness.Kind(row.Kind),
		Model:     harness.ModelRef{Name: row.ModelName, MaxTokens: row.MaxTokens, Temperature: row.Temperature},
		Pattern:   row.Pattern,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}
}

func viewListed(row db.ListAgentsByTeamRow) listed {
	return listed{
		summary:    viewSummary(row.Agent),
		Delegation: row.Agent.Delegation, Web: row.Agent.Web, Browser: row.Agent.Browser,
		Workspace:   row.Agent.Workspace,
		Schedule:    row.Agent.Schedule,
		Code:        row.Agent.Code,
		ServerCount: row.ServerCount, SkillCount: row.SkillCount, DelegateCount: row.DelegateCount,
	}
}

func toolNotes(rows []db.AgentToolNote) []harness.ToolNote {
	out := make([]harness.ToolNote, len(rows))
	for i, n := range rows {
		out[i] = harness.ToolNote{Server: n.McpServerID, Tool: n.Tool, Note: n.Note}
	}
	return out
}
