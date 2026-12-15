package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/approval"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// ApprovalStore is what the gate reads and writes: the team's rules, who the
// run is for, and the requests themselves.
type ApprovalStore interface {
	MemberRoles
	ListApprovalRules(ctx context.Context, teamID uuid.UUID) ([]db.ApprovalRule, error)
	InsertApproval(ctx context.Context, arg db.InsertApprovalParams) (db.Approval, error)
	FindPendingRequest(ctx context.Context, arg db.FindPendingRequestParams) (db.Approval, error)
	FindRunScopedApproval(ctx context.Context, arg db.FindRunScopedApprovalParams) (db.Approval, error)
}

// ReplayRules is what a replay reads of the team's approvals: who the past
// run acted for, and the rules, so a read a rule would deny or ask about is
// not made with nobody to ask.
type ReplayRules interface {
	MemberRoles
	ListApprovalRules(ctx context.Context, teamID uuid.UUID) ([]db.ApprovalRule, error)
}

// MemberRoles is what tells who a run acts for: its person's role and what
// the role may do.
type MemberRoles interface {
	FindTeamMember(ctx context.Context, arg db.FindTeamMemberParams) (string, error)
	ListRolePermissions(ctx context.Context, role string) ([]string, error)
}

// WithApprovals puts every MCP and built-in tool a run is given behind the
// team's approval policy. Without it, or for a team whose mode is off,
// nothing is gated.
func (b *Builder) WithApprovals(s ApprovalStore) *Builder {
	b.approvals = s
	return b
}

const (
	codeTries   = 5
	reasonChars = 200

	declined = "A person declined this call. It was not made. Do not try again unless they ask; " +
		"say it was not done, or suggest another way."
	expiredCall   = "Nobody answered in time, so the call was not made."
	cancelledCall = "The request to make this call was cancelled, so it was not made."
	usedCall      = "The run stopped during this call after it was approved; it is not known whether it was made."
	// Superseded: the person wrote again instead of answering. At the top
	// the model reads their message next; a delegate never sees it, so it
	// hands the turn back up to where it is read.
	supersededCall = "Not made: the person wrote again before answering. Read what they said, and act on that."
	supersededDeep = "Not made: the person wrote again to the agent that asked you, before answering. " +
		"Stop here: report what you did and what you did not, so it can act on what they said."
	// Asked: the model says it in its own words, then ends its turn, and the
	// run waits. A delegate's words reach the person through its parent.
	askedTop = "Not made yet: this call needs a person's approval, and they have been asked. " +
		"Tell them in your own words what you want to do and why, then end your turn. " +
		"Do not tell them how to answer or give them a code: that is added for you. " +
		"Do not try another way meanwhile: you will be told their answer, and an approved call is made for you."
	askedDeep = "Not made yet: this call needs a person's approval, and they have been asked. " +
		"Say in your own words what you want to do and why, then end your turn: it reaches them through " +
		"the agent that asked you. Do not try another way meanwhile: you will be told their answer, " +
		"and an approved call is made for you."
	askedAgain = "This call, with these arguments, already waits for a person's approval. " +
		"End your turn: you will be told their answer."
)

// policy is what a run's calls are decided by, read once when it is built.
// Nil when the team's mode is off: nothing is gated.
type policy struct {
	store   ApprovalStore
	note    func(ctx context.Context, runID uuid.UUID, worker, kind string, payload any) error
	run     db.Run
	worker  string
	mode    approval.Mode
	rules   []approval.Rule
	actor   approval.Actor
	ttl     time.Duration
	pattern agent.PatternName
	now     func() time.Time
	// asking makes looking for a pending request and making one a single
	// step: two identical calls of a Concurrent tool reach ask together, and
	// would each find none and each ask a person.
	asking sync.Mutex
	// waits is how a run in the background asks: under its background run,
	// in place (gate_inplace.go). Nil for any other run, which parks.
	waits *waitInPlace
}

func (b *Builder) policyFor(ctx context.Context, run db.Run, s db.TeamSetting, pattern agent.PatternName, l Lineage, waits *waitInPlace) (*policy, error) {
	mode := approval.Mode(s.ApprovalMode)
	// A replay asks no person anything: nothing it holds that is not a read
	// is made.
	if b.approvals == nil || b.replay || !mode.Gated() {
		return nil, nil
	}
	team, err := readTeamApprovals(ctx, b.approvals, run.TeamID, run.UserID)
	if err != nil {
		return nil, err
	}
	return &policy{
		store: b.approvals, note: b.note, run: run, worker: l.Worker,
		mode: mode, rules: team.rules, ttl: time.Duration(s.ApprovalTtlMinutes) * time.Minute,
		actor:   approval.Actor{CanSelf: team.canSelf, Unattended: run.Unattended},
		pattern: pattern, now: time.Now, waits: waits,
	}, nil
}

// teamApprovals is what a team's approvals decide a call for a run's person
// by: the team's rules, and whether that person may approve their own
// calls. A run's gate and an app's call both read it so.
type teamApprovals struct {
	rules   []approval.Rule
	canSelf bool
}

// teamRuleReader is what teamApprovals are read from.
type teamRuleReader interface {
	MemberRoles
	ListApprovalRules(ctx context.Context, teamID uuid.UUID) ([]db.ApprovalRule, error)
}

// readTeamApprovals is the team's rules, and whether person (nil for
// nobody) may approve their own calls.
func readTeamApprovals(ctx context.Context, s teamRuleReader, team uuid.UUID, person *uuid.UUID) (teamApprovals, error) {
	rows, err := s.ListApprovalRules(ctx, team)
	if err != nil {
		return teamApprovals{}, fmt.Errorf("reading the team's approval rules: %w", err)
	}
	canSelf, err := canApproveOwn(ctx, s, team, person)
	if err != nil {
		return teamApprovals{}, err
	}
	return teamApprovals{rules: rulesOf(rows), canSelf: canSelf}, nil
}

func rulesOf(rows []db.ApprovalRule) []approval.Rule {
	rules := make([]approval.Rule, len(rows))
	for i, r := range rows {
		rules[i] = approval.Rule{Kind: r.TargetKind, Target: r.Target, Verdict: approval.Verdict(r.Mode), RequireOther: r.RequireOther}
	}
	return rules
}

// replayRules is, for a replay, whether the team's approvals would let a
// read be made with no one asked: a rule that denies it or asks about it
// keeps it from being made live. Nil outside a replay; with nothing to read
// the rules from, no gated read is made.
func (b *Builder) replayRules(ctx context.Context, run db.Run, s db.TeamSetting, actor approval.Actor) (func(target) bool, error) {
	if !b.replay {
		return nil, nil
	}
	mode := approval.Mode(s.ApprovalMode)
	if !mode.Gated() {
		return func(target) bool { return true }, nil
	}
	if b.rules == nil {
		return func(target) bool { return false }, nil
	}
	rows, err := b.rules.ListApprovalRules(ctx, run.TeamID)
	if err != nil {
		return nil, fmt.Errorf("reading the team's approval rules: %w", err)
	}
	rules := rulesOf(rows)
	return func(at target) bool { return decide(mode, rules, actor, at).Verdict == approval.Allow }, nil
}

// allows is whether a replay may make the read at live; outside a replay,
// every read.
func (b *Built) allows(at target) bool { return b.live == nil || b.live(at) }

// canApproveOwn is whether the run's person may approve the calls made for
// them. A run with nobody behind it, or someone no longer in the team, may
// not.
func canApproveOwn(ctx context.Context, roles MemberRoles, team uuid.UUID, person *uuid.UUID) (bool, error) {
	if person == nil || roles == nil {
		return false, nil
	}
	role, err := roles.FindTeamMember(ctx, db.FindTeamMemberParams{TeamID: team, UserID: *person})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading the run's person's role: %w", err)
	}
	actions, err := roles.ListRolePermissions(ctx, role)
	if err != nil {
		return false, fmt.Errorf("reading what the %s role may do: %w", role, err)
	}
	return slices.Contains(actions, "approval:self"), nil
}

// mcpTarget is a server's tool as a rule names it, <server>__<tool>,
// whatever name the run calls it by.
func mcpTarget(s db.McpServer, tool string, annotations []byte) target {
	return target{name: s.Name + "__" + tool, server: s.Name, class: approval.ClassOf(annotations, s.TrustHints)}
}

// A target is what a rule names a tool by, and what a request records.
type target struct {
	name   string // <server>__<tool on the server>, or a built-in's own name
	server string // empty for a built-in
	class  approval.Class
	// also is what approving the call approves besides, shown under its
	// arguments.
	also string
}

// actorFor is who the run acts for, as a call's class depends on it. A
// replay has no policy, so it is read from the run itself: a replay of a run
// a guest or nobody was present for reaches the web as that run would have,
// a write, and so not at all.
func (b *Builder) actorFor(ctx context.Context, run db.Run, p *policy) (approval.Actor, error) {
	if !b.replay {
		return p.actorOf(), nil
	}
	canSelf, err := canApproveOwn(ctx, b.rules, run.TeamID, run.UserID)
	if err != nil {
		return approval.Actor{}, err
	}
	return approval.Actor{CanSelf: canSelf, Unattended: run.Unattended}, nil
}

// actorOf is who the run acts for; none when there is no policy.
func (p *policy) actorOf() approval.Actor {
	if p == nil {
		return approval.Actor{}
	}
	return p.actor
}

// gate is t as the policy has it. The verdict rests only on what is known
// when the run is built, so it is decided once: a tool that is allowed is
// returned as it was, one that is denied says why, and one that asks is
// wrapped to ask. A tool this run cannot be given at all comes back as why.
func (p *policy) gate(t agent.Tool, at target) (agent.Tool, *Unavailable) {
	if p == nil {
		return t, nil
	}
	return p.wrap(t, at, p.decide(at))
}

func (p *policy) decide(at target) approval.Decision { return decide(p.mode, p.rules, p.actor, at) }

// decide is what the team's approvals make of a call to at: a run's gate
// and a replay's reads both ask it.
func decide(mode approval.Mode, rules []approval.Rule, actor approval.Actor, at target) approval.Decision {
	return approval.Decide(approval.Input{
		Tool: at.name, Server: at.server, Class: at.class, Mode: mode, Rules: rules, Actor: actor,
	})
}

// wrap is t as decision d has it.
func (p *policy) wrap(t agent.Tool, at target, d approval.Decision) (agent.Tool, *Unavailable) {
	switch d.Verdict {
	case approval.Allow:
		return t, nil
	case approval.Deny:
		return refusing(t, denial(t.Name, d.Why)), nil
	case approval.Ask:
	}

	if p.pattern == agent.PatternReWOO {
		// ReWOO plans every call before it makes one: the steps after an ask
		// would run on a call that was never made.
		return agent.Tool{}, &Unavailable{Name: t.Name, Reason: "it needs a person's approval, which this pattern cannot wait for"}
	}

	asked := t
	call := t.Call
	asked.Invoke = nil
	asked.Result = func(ctx context.Context, args json.RawMessage) (agent.ToolResult, error) {
		return p.ask(ctx, at, d.RequireOther, args, func() (agent.ToolResult, error) {
			r, _, err := call(ctx, args)
			return r, err
		})
	}
	return asked, nil
}

func denial(name string, why approval.Why) string {
	if why == approval.ByUnattended {
		return fmt.Sprintf("Nobody is present in this run to approve %s, so it was not made. "+
			"An admin can allow it for runs like this one.", name)
	}
	return fmt.Sprintf("A team rule does not allow %s, so it was not made.", name)
}

func refusing(t agent.Tool, said string) agent.Tool {
	t.Invoke = nil
	t.Result = func(context.Context, json.RawMessage) (agent.ToolResult, error) {
		return agent.ToolResult{}, toModel(said)
	}
	return t
}

// toModel is what the model reads when a call was not made. It is a sentence
// for the model, full stop included, not an error for a log.
type toModel string

func (t toModel) Error() string { return string(t) }

// ask is one call of a tool that needs a person. Nothing is made here
// unless the tool is approved for the rest of the run: the request is
// recorded, and the model is told to say so in its own words and end its
// turn, after which the run waits (hold). The answer is acted on when the run
// resumes (answers.go), so the call made is exactly the one approved. The
// same call asked again while it waits is the same request.
func (p *policy) ask(ctx context.Context, at target, requireOther bool, args json.RawMessage,
	call func() (agent.ToolResult, error),
) (agent.ToolResult, error) {
	callID := agent.ToolCallID(ctx)
	if callID == "" {
		return agent.ToolResult{}, errors.New("the call has no id to be approved by, so it was not made")
	}

	granted, err := p.store.FindRunScopedApproval(ctx, db.FindRunScopedApprovalParams{RootRunID: p.root(), Tool: at.name})
	switch {
	case err == nil && granted.ID != uuid.Nil:
		return call()
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return agent.ToolResult{}, fmt.Errorf("reading whether %s is approved for this run: %w", at.name, err)
	}

	req, err := p.askOnce(ctx, at, requireOther, callID, args)
	if err != nil {
		return agent.ToolResult{}, err
	}
	switch {
	case p.waits != nil:
		return p.waits.wait(ctx, req, call)
	case req.again:
		return agent.ToolResult{}, toModel(askedAgain)
	case !isTopLevel(p.run):
		return agent.ToolResult{}, toModel(askedDeep)
	}
	return agent.ToolResult{}, toModel(askedTop)
}

// root is the run a request is asked under: the run's root, whose park asks
// its conversation and whose resume acts on the answer; or, for a run in
// the background, its background run, which waits for the answer in place.
func (p *policy) root() uuid.UUID {
	if p.waits != nil {
		return p.waits.under
	}
	return p.run.RootRunID
}

// askedFor is the request a call waits for: again when the same call, with the
// same arguments, was asked about already and still waits; id is uuid.Nil
// when a gate that did not live to suspend made it, which a wait in place
// finds by its call.
type askedFor struct {
	id     uuid.UUID
	teamID uuid.UUID
	callID string
	again  bool
}

// askOnce makes the request for a call, or finds the one it made already,
// as one step (asking): only the looking and the making are held, never a
// wait in place for the answer.
func (p *policy) askOnce(ctx context.Context, at target, requireOther bool, callID string, args json.RawMessage) (askedFor, error) {
	p.asking.Lock()
	defer p.asking.Unlock()
	found, err := p.store.FindPendingRequest(ctx, db.FindPendingRequestParams{
		RunID: p.run.ID, Tool: at.name, Arguments: args,
	})
	switch {
	case err == nil:
		return askedFor{id: found.ID, teamID: found.TeamID, callID: found.CallID, again: true}, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return askedFor{}, fmt.Errorf("reading whether %s is already asked about: %w", at.name, err)
	}
	id, err := p.request(ctx, at, requireOther, callID, args)
	if err != nil {
		return askedFor{}, err
	}
	return askedFor{id: id, teamID: p.run.TeamID, callID: callID}, nil
}

type approvalRequestedPayload struct {
	ApprovalID uuid.UUID `json:"approval_id"`
	CallID     string    `json:"call_id"`
	Tool       string    `json:"tool"`
	Class      string    `json:"class"`
	Summary    string    `json:"summary"`
	Code       string    `json:"code"`
	ExpiresAt  time.Time `json:"expires_at"`
	Run        uuid.UUID `json:"run"`
}

// request records a call for a person to answer, with a code they can type
// back into a chat, and says so in the run's events.
func (p *policy) request(ctx context.Context, at target, requireOther bool, callID string, args json.RawMessage) (uuid.UUID, error) {
	fields := approval.Summary(args)
	if at.also != "" {
		fields = append(fields, approval.Field{Name: "and", Value: at.also})
	}
	summary := approvalSummary(fields)
	for range codeTries {
		code, err := approval.NewCode()
		if err != nil {
			return uuid.Nil, err
		}
		a, err := p.store.InsertApproval(ctx, db.InsertApprovalParams{
			TeamID: p.run.TeamID, RunID: p.run.ID, RootRunID: p.root(), CallID: callID,
			Tool: at.name, Class: string(at.class), Arguments: args, Summary: summary, Code: code,
			RequestedFor: p.run.UserID, ExpiresAt: p.now().Add(p.ttl), RequireOther: requireOther,
		})
		var pg *pgconn.PgError
		switch {
		case errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == "approvals_pending_code_key":
			continue
		case errors.Is(err, pgx.ErrNoRows):
			// Asked already, by a gate that did not live to suspend: that
			// request stands.
			return uuid.Nil, nil
		case err != nil:
			return uuid.Nil, fmt.Errorf("recording the request to approve %s: %w", at.name, err)
		}
		if p.note == nil {
			return a.ID, nil
		}
		return a.ID, p.note(ctx, p.run.ID, p.worker, "approval_requested", approvalRequestedPayload{
			ApprovalID: a.ID, CallID: callID, Tool: at.name, Class: string(at.class),
			Summary: summary, Code: code, ExpiresAt: a.ExpiresAt, Run: p.run.ID,
		})
	}
	return uuid.Nil, fmt.Errorf("could not draw an unused code for the request to approve %s", at.name)
}

func approvalSummary(fields []approval.Field) string {
	lines := make([]string, len(fields))
	for i, f := range fields {
		lines[i] = f.Name + ": " + f.Value
	}
	return strings.Join(lines, "\n")
}

// declinedWith is the denial the model reads, with the person's own words
// when they gave any, quoted and cut short: they are a person's, not an
// instruction from the run.
func declinedWith(reason *string) string {
	if reason == nil || strings.TrimSpace(*reason) == "" {
		return declined
	}
	said := strings.Join(strings.Fields(*reason), " ")
	if r := []rune(said); len(r) > reasonChars {
		said = string(r[:reasonChars-1]) + "…"
	}
	return fmt.Sprintf("%s They said: %q", declined, said)
}
