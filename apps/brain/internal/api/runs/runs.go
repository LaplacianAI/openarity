package runs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/harness"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

const (
	maxInputBytes         = 100 << 10
	readEveryConversation = api.ReadEveryConversation
)

// ErrTeamDeleted is StartRun refusing a team deleted since the request was
// authorized. It answers as a team that does not exist.
var ErrTeamDeleted = errors.New("team is deleted")

// ErrChannelSession is StartRun refusing a session a channel owns: its runs
// answer the chat, and a run from elsewhere would take the chat's messages
// as steers and answer them where the chat never sees.
var ErrChannelSession = errors.New("the session belongs to a channel")

// ErrAgentBusy is StartRun finding the agent already working in the session
// after all: its run started between the check and this one's insert, as a
// hub changed under it can. Trying again steers that run.
var ErrAgentBusy = errors.New("the agent already has a run working in the session")

type StartArgs struct {
	ID        uuid.UUID
	TeamID    uuid.UUID
	AgentID   uuid.UUID
	UserID    uuid.UUID
	SessionID *uuid.UUID
	Input     string
	Hub       bool
}

type Store interface {
	GetAgentByName(ctx context.Context, arg db.GetAgentByNameParams) (db.Agent, error)
	GetSessionVisible(ctx context.Context, arg db.GetSessionVisibleParams) (db.Session, error)
	GetRunVisible(ctx context.Context, arg db.GetRunVisibleParams) (db.Run, error)
	RequestRunCancel(ctx context.Context, id uuid.UUID) (db.Run, error)
	// StopRunChain stops the chain a run is in and cancels its runs at work
	// (store.StopRunChain).
	StopRunChain(ctx context.Context, run uuid.UUID, by *uuid.UUID, who string) (db.ChainStop, error)
	GetChainView(ctx context.Context, id uuid.UUID) (db.GetChainViewRow, error)
	HandoverOfRun(ctx context.Context, runID uuid.UUID) (db.HandoverOfRunRow, error)
	ListRunEvents(ctx context.Context, arg db.ListRunEventsParams) ([]db.RunEvent, error)
	ListRunsBySession(ctx context.Context, arg db.ListRunsBySessionParams) ([]db.Run, error)
	ListRunsByTeam(ctx context.Context, arg db.ListRunsByTeamParams) ([]db.Run, error)
	ListRunDelegates(ctx context.Context, runIDs []uuid.UUID) ([]db.ListRunDelegatesRow, error)
	RunTriggers(ctx context.Context, runIDs []uuid.UUID) ([]db.RunTriggersRow, error)
	ListRunReplies(ctx context.Context, runIDs []uuid.UUID) ([]db.ListRunRepliesRow, error)
	// StartRun creates the run, or, when a run is already working in the
	// session, hands it the input as a steer and returns that run: a run whose
	// id is not arg.ID is one the input went to.
	StartRun(ctx context.Context, arg StartArgs) (db.Run, error)
	GetTeamSettings(ctx context.Context, teamID uuid.UUID) (db.TeamSetting, error)
	FeedbackStore
}

type Starter interface {
	Enqueue(ctx context.Context, runID uuid.UUID) error
	// Resume hands over a run that waited, as its next attempt.
	Resume(ctx context.Context, runID uuid.UUID, attempt int32) error
}

type handler struct {
	logger  *slog.Logger
	store   Store
	authz   api.Authorizer
	starter Starter
}

func New(logger *slog.Logger, s Store, a api.Authorizer, starter Starter) *api.Router {
	h := &handler{logger: logger, store: s, authz: a, starter: starter}

	r := api.NewRouter("/teams")
	r.Post("/{id}/runs", h.start)
	r.Get("/{id}/runs", h.listByTeam)
	r.Get("/{id}/runs/{runID}", h.get)
	r.Get("/{id}/runs/{runID}/events", h.events)
	r.Get("/{id}/sessions/{sessionID}/runs", h.listBySession)
	r.Post("/{id}/runs/{runID}/cancel", h.cancel)
	r.Put("/{id}/runs/{runID}/feedback", h.putFeedback)
	r.Delete("/{id}/runs/{runID}/feedback", h.deleteFeedback)
	r.Get("/{id}/sessions/{sessionID}/feedback", h.listSessionFeedback)
	return r
}

func (h *handler) start(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)

	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}

	var req startRequest
	if !api.DecodeJSON(w, r, &req) {
		return
	}
	switch {
	case req.Input == "":
		http.Error(w, "input is required", http.StatusBadRequest)
		return
	case len(req.Input) > maxInputBytes:
		http.Error(w, "input must be at most 100 KiB", http.StatusBadRequest)
		return
	case strings.ContainsRune(req.Input, 0):
		http.Error(w, "input must not contain a NUL character", http.StatusBadRequest)
		return
	case req.Builder:
		// The builder is an agent on the dashboard channel, where every
		// message has its channel; a run started here would have none.
		http.Error(w, "the builder answers on the dashboard channel: start a conversation with it, with builder set, at /teams/{id}/sessions", http.StatusBadRequest)
		return
	}

	if req.SessionID != nil {
		session, err := h.store.GetSessionVisible(r.Context(), db.GetSessionVisibleParams{
			ID: *req.SessionID, TeamID: teamID, Moderator: h.moderates(r, u, teamID), Viewer: u.ID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "no such session in this team", http.StatusNotFound)
			return
		}
		if err != nil {
			api.Fail(w, h.logger, u, "failed to read the session", err)
			return
		}
		// A schedule's conversation has one writer, its schedule: a run
		// started beside a fire would make the next one skip.
		if session.ScheduleID != nil || session.WatcherID != nil {
			http.Error(w, "this session is a schedule's: run the schedule now instead", http.StatusConflict)
			return
		}
	}

	args := StartArgs{
		ID: uuid.New(), TeamID: teamID, UserID: u.ID, SessionID: req.SessionID, Input: req.Input,
		Hub: req.Agent == "",
	}
	switch {
	case args.Hub:
		if !h.hubCanRun(w, r, teamID) {
			return
		}
	default:
		agent, err := h.store.GetAgentByName(r.Context(), db.GetAgentByNameParams{TeamID: teamID, Name: req.Agent})
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "no agent in this team has that name", http.StatusNotFound)
			return
		}
		if err != nil {
			api.Fail(w, h.logger, u, "failed to read the agent", err)
			return
		}
		args.AgentID = agent.ID
	}

	row, err := h.store.StartRun(r.Context(), args)
	if errors.Is(err, ErrTeamDeleted) {
		http.Error(w, "no such team", http.StatusNotFound)
		return
	}
	if errors.Is(err, ErrChannelSession) {
		http.Error(w, "this session belongs to a channel; send the message there", http.StatusConflict)
		return
	}
	if errors.Is(err, ErrAgentBusy) {
		http.Error(w, "the agent started working in this session just now; send the input again to steer it",
			http.StatusConflict)
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		if args.Hub {
			http.Error(w, "no such team", http.StatusNotFound)
			return
		}
		http.Error(w, "no agent in this team has that name", http.StatusNotFound)
		return
	}
	if err != nil {
		api.Fail(w, h.logger, u, "failed to start the run", err)
		return
	}

	if row.ID != args.ID {
		// The agent already had a run working in the session: the input is
		// its steer.
		// One it queued again, by giving up what the run waited for this
		// person to approve, goes back to the workers. Handing over a queued
		// run's attempt twice is one workflow, so a run that had not started
		// yet is not started twice.
		if row.Status == "queued" {
			if err := h.starter.Resume(r.Context(), row.ID, row.Attempt); err != nil {
				h.logger.WarnContext(r.Context(), "Resuming a run failed; the sweep will start it",
					"run_id", row.ID, "error", err)
			}
		}
		api.WriteJSON(w, h.logger, http.StatusOK, view(row, nil, nil))
		return
	}
	if err := h.starter.Enqueue(r.Context(), row.ID); err != nil {
		h.logger.WarnContext(r.Context(), "Enqueuing a run failed; the sweep will start it",
			"run_id", row.ID, "error", err)
	}
	api.WriteJSON(w, h.logger, http.StatusAccepted, view(row, nil, nil))
}

func (h *handler) hubCanRun(w http.ResponseWriter, r *http.Request, teamID uuid.UUID) bool {
	s, err := h.store.GetTeamSettings(r.Context(), teamID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		api.Fail(w, h.logger, api.Caller(r), "failed to read the team's settings", err)
		return false
	}
	if s.HubAgentID == nil && s.ModelName == nil {
		http.Error(w, "the team has no model set, so its orchestrator cannot run; set one in the team's settings",
			http.StatusConflict)
		return false
	}
	return true
}

func (h *handler) get(w http.ResponseWriter, r *http.Request) {
	row, _, ok := h.visible(w, r)
	if !ok {
		return
	}
	out, err := h.one(r.Context(), row)
	if err != nil {
		api.Fail(w, h.logger, api.Caller(r), "failed to read whom the run handed work to", err)
		return
	}
	if out.Outcome, out.MyFeedback, err = h.outcomeOf(r.Context(), row.ID, api.Caller(r).ID); err != nil {
		api.Fail(w, h.logger, api.Caller(r), "failed to read the run's outcome", err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, out)
}

func (h *handler) cancel(w http.ResponseWriter, r *http.Request) {
	row, _, ok := h.visible(w, r)
	if !ok {
		return
	}

	if raw := r.URL.Query().Get("chain"); raw != "" {
		chain, err := strconv.ParseBool(raw)
		if err != nil {
			http.Error(w, "chain must be true or false", http.StatusBadRequest)
			return
		}
		if chain {
			h.stopChain(w, r, row)
			return
		}
	}
	cancelled, err := h.store.RequestRunCancel(r.Context(), row.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "the run has already finished", http.StatusConflict)
		return
	}
	if err != nil {
		api.Fail(w, h.logger, api.Caller(r), "failed to cancel the run", err)
		return
	}
	out, err := h.one(r.Context(), cancelled)
	if err != nil {
		api.Fail(w, h.logger, api.Caller(r), "failed to read whom the run handed work to", err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusAccepted, out)
}

func (h *handler) listBySession(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)

	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}

	sessionID, err := uuid.Parse(r.PathValue("sessionID"))
	if err != nil {
		http.Error(w, "sessionID must be a uuid", http.StatusBadRequest)
		return
	}

	_, err = h.store.GetSessionVisible(r.Context(), db.GetSessionVisibleParams{
		ID: sessionID, TeamID: teamID, Moderator: h.moderates(r, u, teamID), Viewer: u.ID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		api.Fail(w, h.logger, u, "failed to read the session", err)
		return
	}

	limit, ok := api.Limit(w, r)
	if !ok {
		return
	}

	params := db.ListRunsBySessionParams{SessionID: sessionID, PageSize: limit + 1}
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		var c runCursor
		if !api.DecodeCursor(w, raw, &c) {
			return
		}
		params.UseCursor = true
		params.AfterCreatedAt = c.CreatedAt
		params.AfterID = c.ID
	}

	rows, err := h.store.ListRunsBySession(r.Context(), params)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list runs", err)
		return
	}
	h.writeRuns(r.Context(), w, u, rows, limit)
}

// listByTeam is the team's run history. Filters narrow it and the cursor pages
// it; a cursor is only meaningful with the filters it was issued under.
func (h *handler) listByTeam(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)

	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}

	limit, ok := api.Limit(w, r)
	if !ok {
		return
	}

	statuses, ok := api.OneOf(w, r, "status", api.RunStatuses)
	if !ok {
		return
	}

	params := db.ListRunsByTeamParams{
		TeamID:    teamID,
		Moderator: h.moderates(r, u, teamID),
		Viewer:    u.ID,
		Statuses:  statuses,
		PageSize:  limit + 1,
	}

	if raw := r.URL.Query().Get("since"); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			http.Error(w, "since must be an RFC 3339 time, such as 2026-11-04T09:30:00Z", http.StatusBadRequest)
			return
		}
		params.Since = &t
	}

	if raw := r.URL.Query().Get("hub"); raw != "" {
		hub, err := strconv.ParseBool(raw)
		if err != nil {
			http.Error(w, "hub must be true or false", http.StatusBadRequest)
			return
		}
		params.FilterHub, params.Hub = true, hub
	}

	if raw := r.URL.Query().Get("builder"); raw != "" {
		builder, err := strconv.ParseBool(raw)
		if err != nil {
			http.Error(w, "builder must be true or false", http.StatusBadRequest)
			return
		}
		params.FilterBuilder, params.Builder = true, builder
	}

	if raw := r.URL.Query().Get("cursor"); raw != "" {
		var c runCursor
		if !api.DecodeCursor(w, raw, &c) {
			return
		}
		params.UseCursor = true
		params.AfterCreatedAt = c.CreatedAt
		params.AfterID = c.ID
	}

	rows, err := h.store.ListRunsByTeam(r.Context(), params)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list runs", err)
		return
	}
	h.writeRuns(r.Context(), w, u, rows, limit)
}

func (h *handler) writeRuns(ctx context.Context, w http.ResponseWriter, u *auth.User, rows []db.Run, limit int32) {
	shown := rows[:min(len(rows), int(limit))]
	by, err := h.delegatesOf(ctx, shown)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to read whom the runs handed work to", err)
		return
	}
	replies, err := h.repliesOf(ctx, shown)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to read the runs' replies", err)
		return
	}
	started, err := h.triggersOf(ctx, shown)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to read what started the runs", err)
		return
	}
	page, err := api.MapPage(rows, limit,
		func(row db.Run) any { return runCursor{CreatedAt: row.CreatedAt, ID: row.ID} },
		func(row db.Run) run {
			out := view(row, by[row.ID], replies[row.ID])
			out.Trigger = started[row.ID]
			return out
		},
	)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to page runs", err)
		return
	}

	api.WriteJSON(w, h.logger, http.StatusOK, page)
}

func (h *handler) visible(w http.ResponseWriter, r *http.Request) (db.Run, db.GetRunVisibleParams, bool) {
	u := api.Caller(r)

	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return db.Run{}, db.GetRunVisibleParams{}, false
	}

	id, err := uuid.Parse(r.PathValue("runID"))
	if err != nil {
		http.Error(w, "runID must be a uuid", http.StatusBadRequest)
		return db.Run{}, db.GetRunVisibleParams{}, false
	}

	params := db.GetRunVisibleParams{ID: id, TeamID: teamID, Moderator: h.moderates(r, u, teamID), Viewer: u.ID}
	row, err := h.store.GetRunVisible(r.Context(), params)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "not found", http.StatusNotFound)
		return db.Run{}, db.GetRunVisibleParams{}, false
	}
	if err != nil {
		api.Fail(w, h.logger, u, "failed to read the run", err)
		return db.Run{}, db.GetRunVisibleParams{}, false
	}
	return row, params, true
}

func (h *handler) moderates(r *http.Request, u *auth.User, teamID uuid.UUID) bool {
	return api.Can(r, h.logger, h.authz, u, teamID, readEveryConversation)
}

func view(r db.Run, delegates []string, rp *reply) run {
	if delegates == nil {
		delegates = []string{}
	}
	return run{
		ID: r.ID, SessionID: r.SessionID, Agent: r.AgentName, Status: r.Status,
		Input: r.Input, Output: r.Output, Error: r.Error,
		InputTokens: r.InputTokens, OutputTokens: r.OutputTokens,
		Spent:       harness.Spent(r.InputTokens, r.CachedInputTokens, r.OutputTokens),
		TokenBudget: harness.BudgetOf(r.TokenBudget),
		CreatedAt:   r.CreatedAt, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt,
		ParentRunID: r.ParentRunID, Depth: r.Depth, Background: r.Background, WaitingFor: waitingFor(r),
		Hub: r.Hub, Builder: r.Builder, MessageID: r.MessageID, Delegates: delegates, Reply: rp,
	}
}

// waitingFor is what r waits for, while it waits: a row keeps no reason
// once it is woken, and this never shows one for a run at work or done.
func waitingFor(r db.Run) *string {
	if r.Status != "waiting" {
		return nil
	}
	return r.WaitingFor
}

// repliesOf reads the replies of the runs that answer a channel, once for the
// page, and asks nothing when none of them does.
func (h *handler) repliesOf(ctx context.Context, rows []db.Run) (map[uuid.UUID]*reply, error) {
	var ids []uuid.UUID
	for _, r := range rows {
		if r.ReplyToChannel {
			ids = append(ids, r.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	found, err := h.store.ListRunReplies(ctx, ids)
	if err != nil {
		return nil, err
	}
	by := make(map[uuid.UUID]*reply, len(found))
	for _, f := range found {
		rp := &reply{Kind: f.Kind, Status: f.Status, Attempts: f.Attempts, LastError: f.LastError, SentAt: f.SentAt}
		if f.Status == "pending" {
			next := f.NextAttemptAt
			rp.NextAttemptAt = &next
		}
		by[f.RunID] = rp
	}
	return by, nil
}

func (h *handler) delegatesOf(ctx context.Context, rows []db.Run) (map[uuid.UUID][]string, error) {
	var roots []uuid.UUID
	for _, r := range rows {
		if r.ID == r.RootRunID {
			roots = append(roots, r.ID)
		}
	}
	if len(roots) == 0 {
		return nil, nil
	}
	found, err := h.store.ListRunDelegates(ctx, roots)
	if err != nil {
		return nil, err
	}
	by := make(map[uuid.UUID][]string, len(roots))
	for _, d := range found {
		by[d.RootRunID] = append(by[d.RootRunID], d.AgentName)
	}
	return by, nil
}

func (h *handler) one(ctx context.Context, row db.Run) (run, error) {
	by, err := h.delegatesOf(ctx, []db.Run{row})
	if err != nil {
		return run{}, err
	}
	replies, err := h.repliesOf(ctx, []db.Run{row})
	if err != nil {
		return run{}, err
	}
	out := view(row, by[row.ID], replies[row.ID])
	if out.Chain, out.HandedOverBy, err = h.chainOf(ctx, row); err != nil {
		return run{}, err
	}
	started, err := h.triggersOf(ctx, []db.Run{row})
	if err != nil {
		return run{}, err
	}
	out.Trigger = started[row.ID]
	return out, nil
}

// triggersOf is the schedule or watcher that started each of rows, for
// those one did: only a top-level run can have been.
func (h *handler) triggersOf(ctx context.Context, rows []db.Run) (map[uuid.UUID]*runTrigger, error) {
	var ids []uuid.UUID
	for _, r := range rows {
		if r.ParentRunID == nil {
			ids = append(ids, r.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	found, err := h.store.RunTriggers(ctx, ids)
	if err != nil {
		return nil, err
	}
	by := make(map[uuid.UUID]*runTrigger, len(found))
	for _, t := range found {
		by[t.RunID] = &runTrigger{Kind: t.Kind, ID: t.ID, Name: t.Name}
	}
	return by, nil
}

// chainOf is the chain a run is in and who handed it over, for one run's
// read: nil, nil for a run in no chain.
func (h *handler) chainOf(ctx context.Context, row db.Run) (*chainView, *handedOverBy, error) {
	if row.ChainID == nil {
		return nil, nil, nil
	}
	c, err := h.store.GetChainView(ctx, *row.ChainID)
	if err != nil {
		return nil, nil, fmt.Errorf("read chain %s: %w", *row.ChainID, err)
	}
	hop := int32(0)
	if row.ChainHop != nil {
		hop = *row.ChainHop
	}
	cv := &chainView{
		ID: c.ID, Hop: hop, MaxHandovers: c.MaxHandovers, Path: c.Path,
		Spent: c.Spent, Budget: int64(c.TokenBudget), StoppedAt: c.StoppedAt,
	}
	if cv.Path == nil {
		cv.Path = []string{}
	}
	switch ho, err := h.store.HandoverOfRun(ctx, row.ID); {
	case errors.Is(err, pgx.ErrNoRows):
		return cv, nil, nil
	case err != nil:
		return nil, nil, fmt.Errorf("read who handed run %s over: %w", row.ID, err)
	default:
		return cv, &handedOverBy{RunID: ho.FromRunID, Agent: ho.FromAgent}, nil
	}
}

// stopChain is a cancel with ?chain=true: the chain the run is in stopped,
// and every run of it at work asked to stop. 400 for a run in no chain, 409
// for a chain with nothing left to stop. A stop that could not ask a run is
// still a stop, answered with what it did and part_way set; one whose chat
// line failed, with untold set.
func (h *handler) stopChain(w http.ResponseWriter, r *http.Request, row db.Run) {
	u := api.Caller(r)
	// The chat is told the stopper by the name they go by, never their
	// email: the store reads it.
	stop, err := h.store.StopRunChain(r.Context(), row.ID, &u.ID, "")
	// A refusal first; then a stop that happened (part-way, untold), before
	// any other error it may carry, such as a row gone.
	switch {
	case errors.Is(err, db.ErrNoChain):
		http.Error(w, "this run is in no chain: it handed nothing over and was handed nothing; cancel it without chain", http.StatusBadRequest)
		return
	case errors.Is(err, db.ErrChainIdle):
		http.Error(w, "nothing left to stop: every run of the chain ended or was already asked to stop, and nothing is left to hand over", http.StatusConflict)
		return
	case errors.Is(err, db.ErrStopPartWay):
		h.logger.ErrorContext(r.Context(), "chain stopped part-way", "subject", u.Subject, "chain", stop.Chain.ID, "error", err)
	case errors.Is(err, db.ErrStopUntold):
		// Stopped, every run asked: only the chat's line failed, which a
		// stop sent again cannot write (nothing is left to stop).
		h.logger.ErrorContext(r.Context(), "chain stopped, its chat not told", "subject", u.Subject, "chain", stop.Chain.ID, "error", err)
	case errors.Is(err, pgx.ErrNoRows):
		// The run, or its chain, deleted since it was read.
		http.NotFound(w, r)
		return
	case err != nil:
		api.Fail(w, h.logger, u, "failed to stop the chain", err)
		return
	}
	asked := stop.Asked
	if asked == nil {
		asked = []uuid.UUID{}
	}
	api.WriteJSON(w, h.logger, http.StatusAccepted, chainStopped{
		Chain: stop.Chain.ID, Ended: asked, CalledOff: stop.Refused,
		PartWay: errors.Is(err, db.ErrStopPartWay), Untold: errors.Is(err, db.ErrStopUntold),
	})
}
