package blueprints

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/access"
	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/authz"
	"github.com/LaplacianAI/openarity/apps/brain/internal/harness"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// uploaded is where a blueprint's skills come from: their bytes are sent.
var uploaded = harness.SkillOrigin{Source: "upload"}

const (
	codeUniqueViolation = "23505"
	maxItems            = 50
	maxRuleTarget       = 200
	// Skills travel as base64, a third larger than their bytes.
	maxBodyBytes = 64 << 20
)

type Store interface {
	Reads
	Proposals
	access.Store
	harness.Reserver
	InTx(ctx context.Context, fn func(Queries) error) error
}

// Queries is every write an apply makes, in one transaction.
type Queries interface {
	harness.AgentQueries
	harness.SkillQueries
	MarkProposalApplied(ctx context.Context, arg db.MarkProposalAppliedParams) (db.Proposal, error)
	SupersedeProposals(ctx context.Context, sessionID uuid.UUID) error
	CreateProposal(ctx context.Context, arg db.CreateProposalParams) (db.Proposal, error)
	CreateMCPServer(ctx context.Context, arg db.CreateMCPServerParams) (db.McpServer, error)
	UpdateMCPServer(ctx context.Context, arg db.UpdateMCPServerParams) (db.McpServer, error)
	CreateApprovalRule(ctx context.Context, arg db.CreateApprovalRuleParams) (db.ApprovalRule, error)
	UpdateApprovalRule(ctx context.Context, arg db.UpdateApprovalRuleParams) (db.ApprovalRule, error)
}

type handler struct {
	logger  *slog.Logger
	store   Store
	authz   api.Authorizer
	objects harness.SkillObjects
	loops   []string
	refresh Refresher
}

func New(logger *slog.Logger, s Store, a api.Authorizer, o harness.SkillObjects, rf Refresher, loops []string) *api.Router {
	h := &handler{logger: logger, store: s, authz: a, objects: o, refresh: rf, loops: loops}

	r := api.NewRouter("/teams")
	r.Get("/{id}/blueprint", h.export)
	r.Post("/{id}/blueprints/plan", h.plan)
	r.Post("/{id}/blueprints/apply", h.apply)
	r.Get("/{id}/proposals", h.listProposals)
	r.Get("/{id}/proposals/{proposalID}", h.getProposal)
	r.Post("/{id}/proposals/{proposalID}/apply", h.applyProposal)

	return r
}

func (h *handler) plan(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)

	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}

	var bp Blueprint
	if !api.DecodeJSONWithin(w, r, &bp, maxBodyBytes) || !withinLimits(w, bp) {
		return
	}

	p, ok := h.planned(w, r, u, teamID, bp)
	if !ok {
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, p.Plan)
}

func (h *handler) apply(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)

	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}

	var req applyRequest
	if !api.DecodeJSONWithin(w, r, &req, maxBodyBytes) || !withinLimits(w, req.Blueprint) {
		return
	}
	if req.PlanDigest == "" {
		http.Error(w, "plan_digest is required: plan first, and apply the plan you were shown", http.StatusBadRequest)
		return
	}

	p, ok := h.planned(w, r, u, teamID, req.Blueprint)
	switch {
	case !ok:
		return
	case len(p.Refusals) > 0:
		api.WriteJSON(w, h.logger, http.StatusUnprocessableEntity, p.Plan)
		return
	case p.Digest != req.PlanDigest:
		api.WriteJSON(w, h.logger, http.StatusConflict, p.Plan)
		return
	}

	err := h.write(r.Context(), teamID, &p, nil)
	h.extendAnswerDeadline(w, r, err)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == codeUniqueViolation {
		http.Error(w, "the team changed while this was applied: plan again", http.StatusConflict)
		return
	}
	if err != nil {
		api.Fail(w, h.logger, u, "failed to apply blueprint", err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, h.applied(r.Context(), &p))
}

func withinLimits(w http.ResponseWriter, bp Blueprint) bool {
	if len(bp.MCPServers) > maxItems || len(bp.Skills) > maxItems || len(bp.Agents) > maxItems ||
		bp.Approvals != nil && len(bp.Approvals.Rules) > maxItems {
		http.Error(w, fmt.Sprintf("a blueprint holds at most %d of each kind", maxItems), http.StatusBadRequest)
		return false
	}
	return true
}

func (h *handler) planned(w http.ResponseWriter, r *http.Request, u *auth.User, teamID uuid.UUID, bp Blueprint) (planned, bool) {
	m := may{}
	for k, perm := range permissionOf {
		ok, err := h.authz.Can(r.Context(), u, authz.Action(perm), authz.Resource{TeamID: teamID})
		if err != nil {
			api.Fail(w, h.logger, u, "failed to check "+perm, err)
			return planned{}, false
		}
		m[k] = ok
	}

	t, err := load(r.Context(), h.store, teamID)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to read the team", err)
		return planned{}, false
	}
	return planOf(t, bp, h.loops, m), true
}

// write makes a plan's changes: changed skills' files first, reserved so the
// reaper takes them if nothing commits, then every row in one transaction.
// Agents are written before any grant, so one may delegate to another the
// same blueprint creates.
//
// also, when given, runs last in the same transaction: an error from it rolls
// the whole apply back.
func (h *handler) write(ctx context.Context, teamID uuid.UUID, p *planned, also func(Queries) error) error {
	keys := make([][]string, len(p.skills))
	for i, s := range p.skills {
		k, err := harness.ReserveSkillFiles(ctx, h.store, h.objects, teamID, s.dir.Files)
		if err != nil {
			return err
		}
		keys[i] = k
	}

	ids := map[Kind]map[string]uuid.UUID{KindMCPServer: {}, KindSkill: {}, KindAgent: {}, KindRule: {}}
	for _, c := range p.Changes {
		if c.ID != nil {
			ids[c.Kind][c.Name] = *c.ID
		}
	}

	return h.store.InTx(ctx, func(q Queries) error {
		p.written = nil
		if err := writeServers(ctx, q, teamID, p, ids); err != nil {
			return err
		}
		if err := writeSkills(ctx, q, teamID, p, keys, ids); err != nil {
			return err
		}
		if err := writeAgents(ctx, q, p, ids); err != nil {
			return err
		}
		if err := writeRules(ctx, q, teamID, p, ids); err != nil {
			return err
		}
		if also == nil {
			return nil
		}
		return also(q)
	})
}

func writeServers(ctx context.Context, q Queries, teamID uuid.UUID, p *planned, ids map[Kind]map[string]uuid.UUID) error {
	for _, s := range p.servers {
		f := s.fields
		var row db.McpServer
		var err error
		if s.id == uuid.Nil {
			row, err = q.CreateMCPServer(ctx, db.CreateMCPServerParams{
				TeamID: teamID, Name: f.Name, Url: f.URL, Command: f.Command, Env: f.Env,
				AuthSecretRef: f.AuthSecretRef, Bare: f.Bare, Vars: f.Vars, Egress: f.Egress,
			})
		} else {
			row, err = q.UpdateMCPServer(ctx, db.UpdateMCPServerParams{
				ID: s.id, Name: f.Name, Url: f.URL, Command: f.Command, Env: f.Env,
				AuthSecretRef: f.AuthSecretRef, Bare: f.Bare, Vars: f.Vars, Egress: f.Egress,
			})
		}
		if err != nil {
			return err
		}
		p.made(s.change, row.ID, ids)
		p.written = append(p.written, row)
	}
	return nil
}

// applied is what an apply answers once it has committed: what it changed,
// and what the servers it wrote said their tools are.
func (h *handler) applied(ctx context.Context, p *planned) applied {
	return applied{Changes: p.Changes, Discovered: discoverWritten(ctx, h.logger, h.refresh, p.written, applyWindow)}
}

// extendAnswerDeadline gives an apply's answer its time from now, once the
// write has returned, so the skill files and the transaction, which may
// themselves have run past the server's write timeout, do not spend it.
// Every write is followed by it. A write that committed is answered after
// its discovery, within applyWindow; one that failed only needs writing. An
// apply refused before it writes keeps the server's own deadline.
func (h *handler) extendAnswerDeadline(w http.ResponseWriter, r *http.Request, written error) {
	d := api.WriteBudget
	if written == nil {
		d += applyWindow
	}
	api.ExtendWriteDeadline(w, r, h.logger, d)
}

func writeSkills(ctx context.Context, q Queries, teamID uuid.UUID, p *planned, keys [][]string, ids map[Kind]map[string]uuid.UUID) error {
	for i, s := range p.skills {
		var row db.Skill
		var err error
		if s.id == uuid.Nil {
			row, err = harness.CreateSkill(ctx, q, teamID, s.dir, uploaded, keys[i])
		} else {
			row, err = harness.ReplaceSkill(ctx, q, s.id, s.dir, uploaded, keys[i])
		}
		if err != nil {
			return err
		}
		p.made(s.change, row.ID, ids)
	}
	return nil
}

func writeAgents(ctx context.Context, q Queries, p *planned, ids map[Kind]map[string]uuid.UUID) error {
	rows := make([]db.Agent, len(p.agents))
	for i, a := range p.agents {
		var err error
		if a.id == uuid.Nil {
			rows[i], err = q.CreateAgent(ctx, a.params)
		} else {
			rows[i], err = q.UpdateAgent(ctx, harness.UpdateParams(a.id, a.params))
		}
		if err != nil {
			return err
		}
		p.made(a.change, rows[i].ID, ids)
	}

	// What was just written, then what the team already held; never a
	// stand-in, which is only for planning.
	idOf := func(k Kind, name string) (uuid.UUID, bool) {
		if id, ok := ids[k][name]; ok {
			return id, true
		}
		return p.team.existing(k, name)
	}
	for i, a := range p.agents {
		req, err := resolve(a.spec, idOf)
		if err != nil {
			return err
		}
		if err := harness.Regrant(ctx, q, rows[i], req); err != nil {
			return err
		}
	}
	return nil
}

func writeRules(ctx context.Context, q Queries, teamID uuid.UUID, p *planned, ids map[Kind]map[string]uuid.UUID) error {
	for _, r := range p.rules {
		var row db.ApprovalRule
		var err error
		if r.id == uuid.Nil {
			row, err = q.CreateApprovalRule(ctx, db.CreateApprovalRuleParams{
				TeamID: teamID, TargetKind: r.kind, Target: r.target, Mode: r.mode, RequireOther: r.other,
			})
		} else {
			row, err = q.UpdateApprovalRule(ctx, db.UpdateApprovalRuleParams{
				ID: r.id, TeamID: teamID, Mode: r.mode, RequireOther: r.other,
			})
		}
		if err != nil {
			return err
		}
		p.made(r.change, row.ID, ids)
	}
	return nil
}

// made records the id a write gave a change.
func (p *planned) made(change int, id uuid.UUID, ids map[Kind]map[string]uuid.UUID) {
	c := &p.Changes[change]
	c.ID = &id
	ids[c.Kind][c.Name] = id
}
