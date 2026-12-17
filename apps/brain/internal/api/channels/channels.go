package channels

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/authz"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/dbkeys"
)

const (
	maxNameBytes        = 200
	codeUniqueViolation = "23505"

	secretBytes  = 32
	secretPrefix = "oawh_"

	setupReadLimit = 64 << 10
)

// dashboardProvider is the channel every team has for the conversations people
// hold on the dashboard. No adapter serves it: nothing posts to it from outside.
const dashboardProvider = "dashboard"

type Store interface {
	// CreateChannelWithBot makes the channel and, when bot is given, its bot
	// with the channel's id, in one transaction.
	CreateChannelWithBot(ctx context.Context, ch db.CreateChannelParams, bot *db.CreateBotParams) (db.Channel, *db.Bot, error)
	// UpdateChannelAndBot changes the channel and the bot of its id together;
	// the bot is nil for a channel with none.
	UpdateChannelAndBot(ctx context.Context, ch db.UpdateChannelParams, bot db.UpdateBotParams) (db.Channel, *db.Bot, error)
	GetChannel(ctx context.Context, id uuid.UUID) (db.Channel, error)
	GetBot(ctx context.Context, id uuid.UUID) (db.Bot, error)
	// TeamHasAgent, for api.RequireTeamAgent.
	api.TeamAgents
	ListChannelsByTeam(ctx context.Context, arg db.ListChannelsByTeamParams) ([]db.ListChannelsByTeamRow, error)
	DeleteChannel(ctx context.Context, id uuid.UUID) error

	ListPendingSenders(ctx context.Context, arg db.ListPendingSendersParams) ([]db.PendingSender, error)
	ListTeamPendingSenders(ctx context.Context, arg db.ListTeamPendingSendersParams) ([]db.ListTeamPendingSendersRow, error)
	ListChannelSenders(ctx context.Context, arg db.ListChannelSendersParams) ([]db.ListChannelSendersRow, error)
	FindTeamMember(ctx context.Context, arg db.FindTeamMemberParams) (string, error)
	FindChannelSender(ctx context.Context, arg db.FindChannelSenderParams) (uuid.UUID, error)
	ListRolePermissions(ctx context.Context, role string) ([]string, error)
	FindPendingSenderName(ctx context.Context, arg db.FindPendingSenderNameParams) (string, error)
	BindSender(ctx context.Context, arg db.ApproveSenderParams, mayReadAll store.MayReadAll) (db.ApproveSenderRow, error)
	BindSenderAsNew(ctx context.Context, arg db.ApproveSenderAsNewParams, mayGrant store.MayGrant) (db.ApproveSenderAsNewRow, error)
	UnbindSender(ctx context.Context, arg db.RemoveSenderParams) (bool, error)
}

type Secrets interface {
	Get(ctx context.Context, path, key string) (string, error)
	PutAll(ctx context.Context, path string, values map[string]string) error
	Delete(ctx context.Context, path string) error
}

type Providers interface {
	Get(name string) (gateway.Provider, bool)
	Replier(name string) (gateway.Replier, bool)
	Setup(name string) (gateway.Setup, bool)
	Connector(name string) (gateway.Connector, bool)
	Notifier(name string) (gateway.Notifier, bool)
	TakesReplyURL(name string) bool
	RepliesWithEvents(name string) bool
	IssuesSigningSecret(name string) bool
	HoldsConnection(name string) bool
}

// Kicker has a notice sent now; a failed kick is only late, since the sweep
// sends it within a minute.
type Kicker interface {
	KickNotice(ctx context.Context, noticeID int64) error
}

type handler struct {
	logger    *slog.Logger
	store     Store
	authz     api.Authorizer
	secrets   Secrets
	providers Providers
	hookBase  string
	// allow is which addresses a reply URL may name; the sender's dialer
	// asks the same at send time.
	allow func(netip.Addr) bool
	// setup asks a provider about the credentials a channel is connected
	// with. It refuses what a team may not reach and follows no redirect.
	setup   *http.Client
	kick    Kicker
	pairing PairingStore
}

func New(
	logger *slog.Logger, s Store, a api.Authorizer, sec Secrets, p Providers, hookBase string,
	allow func(netip.Addr) bool, setup *http.Client, kick Kicker, pairing PairingStore,
) *api.Router {
	h := &handler{
		logger: logger, store: s, authz: a, secrets: sec, providers: p,
		hookBase: strings.TrimSuffix(hookBase, "/"), allow: allow, setup: setup, kick: kick, pairing: pairing,
	}

	r := api.NewRouter("/teams")
	r.Get("/{id}/channels", h.list)
	r.Post("/{id}/channels", h.create)
	r.Patch("/{id}/channels/{channelID}", h.update)
	r.Delete("/{id}/channels/{channelID}", h.delete)
	r.Post("/{id}/channels/{channelID}/pairing", h.pair)
	r.Get("/{id}/channels/{channelID}/pairing", h.getPairing)

	senders := "/{id}/channels/{channelID}/senders"
	r.Get(senders+"/pending", h.listPending)
	r.Get(senders, h.listSenders)
	r.Get("/{id}/senders/pending", h.listTeamPending)
	r.Post(senders, h.approve)
	r.Delete(senders, h.removeSender)

	return r
}

func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)

	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}

	var req createRequest
	if !api.DecodeJSON(w, r, &req) {
		return
	}
	// Everything checked before the credentials, which ask the provider: a
	// request refused here never reaches it.
	params, botParams, ok := h.createRows(w, r, teamID, req)
	if !ok {
		return
	}

	// Slack signs with the secret its app settings show, so one the brain
	// made would refuse every delivery.
	if req.SigningSecret == nil && h.providers.IssuesSigningSecret(req.Provider) {
		http.Error(w, "signing_secret is required for a "+req.Provider+" channel: paste the one the "+
			req.Provider+" app's settings show", http.StatusBadRequest)
		return
	}
	secret, generated, ok := h.signingSecret(w, req)
	if !ok {
		return
	}
	creds, warnings, ok := h.credentials(w, r, req)
	if !ok {
		return
	}
	creds[gateway.KeySigning] = secret

	row, bot, err := h.store.CreateChannelWithBot(r.Context(), params, botParams)
	if err != nil {
		h.createFailed(w, u, err)
		return
	}

	// One write: a store that keeps a path as one secret would keep only the
	// last of several.
	if err := h.secrets.PutAll(r.Context(),
		gateway.ChannelSecretPath(teamID, row.ID), creds); err != nil {

		if err := h.store.DeleteChannel(r.Context(), row.ID); err != nil {
			h.logger.Error("channel row left behind with no secret",
				"channel_id", row.ID, "error", err)
		}
		h.logger.Error("failed to store the channel secret",
			"subject", u.Subject, "channel_id", row.ID, "error", err)
		http.Error(w, "the secret store is unavailable", http.StatusServiceUnavailable)
		return
	}

	out := created{channel: h.view(row, bot), Warnings: warnings}
	if generated {
		out.SigningSecret = secret
	}
	out.Connected, ok = h.connect(w, r, row, out.HookURL, creds)
	if !ok {
		return
	}
	api.WriteJSON(w, h.logger, http.StatusCreated, out)
}

// createRows checks what a new channel says of itself, all but its
// credentials, and is the rows it makes: the channel, and for a provider
// with bots, its first bot. A refusal is written to w.
func (h *handler) createRows(
	w http.ResponseWriter, r *http.Request, teamID uuid.UUID, req createRequest,
) (db.CreateChannelParams, *db.CreateBotParams, bool) {
	name, ok := api.Name(req.Name, maxNameBytes)
	if !ok {
		http.Error(w, "name must be between 1 and 200 characters", http.StatusBadRequest)
		return db.CreateChannelParams{}, nil, false
	}
	if _, known := h.providers.Get(req.Provider); !known {
		http.Error(w, "unknown provider", http.StatusBadRequest)
		return db.CreateChannelParams{}, nil, false
	}
	if req.AgentID == nil {
		http.Error(w, "agent_id is required: every channel names the agent that answers it", http.StatusBadRequest)
		return db.CreateChannelParams{}, nil, false
	}
	if !api.RequireTeamAgent(w, r, h.logger, h.store, teamID, *req.AgentID) {
		return db.CreateChannelParams{}, nil, false
	}
	var replyURL *string
	if req.ReplyURL != nil {
		v := strings.TrimSpace(*req.ReplyURL)
		if !h.replyURLOK(w, req.Provider, v) {
			return db.CreateChannelParams{}, nil, false
		}
		replyURL = &v
	}
	if !answersInOK(w, req.Provider, req.AnswersIn) || !h.notifyOK(w, req.Provider, req.NotifyStrangers) {
		return db.CreateChannelParams{}, nil, false
	}
	trigger, ok := h.triggerOK(w, req.Provider, req.TriggerWord)
	if !ok {
		return db.CreateChannelParams{}, nil, false
	}

	params := db.CreateChannelParams{TeamID: teamID, Provider: req.Provider, Name: name, ReplyUrl: replyURL}
	if req.NotifyStrangers != nil {
		params.NotifyStrangers = pgtype.Bool{Bool: *req.NotifyStrangers, Valid: true}
	}
	// A provider with bots names its agent on its bot; any other here is
	// custom, which names it as its default. The dashboard channel is never
	// made here: it has no adapter, so it was refused as an unknown provider.
	if !db.HasBots(req.Provider) {
		params.DefaultAgentID = req.AgentID
		return params, nil, true
	}
	return params, &db.CreateBotParams{AnswersIn: req.AnswersIn, TriggerWord: trigger, AgentID: req.AgentID}, true
}

// createFailed answers a channel the database would not make.
func (h *handler) createFailed(w http.ResponseWriter, u *auth.User, err error) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == codeUniqueViolation {
		http.Error(w, "a channel with that name already exists", http.StatusConflict)
		return
	}
	// The keys hold an agent to the channel's own team, should it go after
	// it was read.
	if api.AgentKeyRefused(w, err) {
		return
	}
	api.Fail(w, h.logger, u, "failed to create channel", err)
}

// connect points the provider at a new channel, for a provider that can be
// told where to post. A channel the provider was not pointed at is one nothing
// ever reaches, so a refusal takes the channel away again rather than leaving
// it to look connected. With no public https address there is nothing to point
// at: the channel stays, and the person is shown the step instead.
func (h *handler) connect(
	w http.ResponseWriter, r *http.Request, row db.Channel, hookURL string, creds map[string]string,
) (connected, ok bool) {
	c, can := h.providers.Connector(row.Provider)
	if !can {
		return false, true
	}
	// An address the provider cannot post to, none at all included, is the
	// adapter's to refuse: Telegram posts only to https.
	out, err := c.ConnectRequest(hookURL, creds)
	if err != nil {
		h.logger.InfoContext(r.Context(), "the provider is left for the person to point at the channel",
			"channel_id", row.ID, "provider", row.Provider, "reason", err)
		return false, true
	}

	status, body, err := h.ask(r.Context(), out)
	if err != nil {
		h.undo(r.Context(), row)
		h.logger.WarnContext(r.Context(), "could not reach a provider to connect a channel",
			"channel_id", row.ID, "provider", row.Provider, "error", err)
		http.Error(w, "could not reach "+row.Provider+" to point it at the channel, so the channel was not created; try again",
			http.StatusBadGateway)
		return false, false
	}
	if err := c.Answered(status, body); err != nil {
		h.undo(r.Context(), row)
		http.Error(w, row.Provider+" would not post to the channel, so it was not created: "+err.Error(),
			http.StatusBadGateway)
		return false, false
	}
	return true, true
}

// undo removes a channel that was created and could not be connected: its row
// and the secret written for it.
func (h *handler) undo(ctx context.Context, row db.Channel) {
	if err := h.store.DeleteChannel(ctx, row.ID); err != nil {
		h.logger.ErrorContext(ctx, "an unconnected channel was left behind", "channel_id", row.ID, "error", err)
	}
	if err := h.secrets.Delete(ctx, gateway.ChannelSecretPath(row.TeamID, row.ID)); err != nil {
		h.logger.ErrorContext(ctx, "an unconnected channel's secret was left behind", "channel_id", row.ID, "error", err)
	}
}

// disconnect tells the provider to stop posting to a channel that is going.
// It is best effort: the person asked for the channel to go, and a provider
// still posting is refused at the webhook as an unknown channel.
func (h *handler) disconnect(ctx context.Context, row db.Channel) {
	c, can := h.providers.Connector(row.Provider)
	p, known := h.providers.Get(row.Provider)
	if !can || !known {
		return
	}
	// The channel's own bot's hook. A bot added with an id of its own is
	// deleted with the channel, its secret purged, and its hook refused.
	path := gateway.ChannelSecretPath(row.TeamID, row.ID)
	creds := gateway.Credentials{}
	for _, k := range p.Keys() {
		v, err := h.secrets.Get(ctx, path, k)
		if err != nil {
			h.logger.WarnContext(ctx, "could not read a channel's credentials to disconnect it",
				"channel_id", row.ID, "key", k, "error", err)
			return
		}
		creds[k] = v
	}
	out, err := c.DisconnectRequest(creds)
	if err == nil {
		var status int
		var body []byte
		if status, body, err = h.ask(ctx, out); err == nil {
			err = c.Answered(status, body)
		}
	}
	if err != nil {
		h.logger.WarnContext(ctx, "could not disconnect a channel from its provider",
			"channel_id", row.ID, "provider", row.Provider, "error", err)
	}
}

func (h *handler) signingSecret(w http.ResponseWriter, req createRequest) (string, bool, bool) {
	if req.SigningSecret == nil {
		secret, err := newSecret()
		if err != nil {
			h.logger.Error("failed to generate a signing secret", "error", err)
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return "", false, false
		}
		return secret, true, true
	}
	supplied := strings.TrimSpace(*req.SigningSecret)
	if supplied == "" {
		http.Error(w, "signing_secret must not be empty; omit it to have one generated", http.StatusBadRequest)
		return "", false, false
	}
	return supplied, false, true
}

// credentials is what a channel is connected with besides its signing secret:
// the keys its provider asks a person for, completed from the provider's own
// API, Telegram's bot from getMe. A provider that asks for nothing takes
// nothing, so a key it would never read is not stored.
func (h *handler) credentials(
	w http.ResponseWriter, r *http.Request, req createRequest,
) (map[string]string, []string, bool) {
	s, asks := h.providers.Setup(req.Provider)
	if !asks {
		if len(req.Credentials) > 0 {
			http.Error(w, "the "+req.Provider+" provider takes no credentials", http.StatusBadRequest)
			return nil, nil, false
		}
		return map[string]string{}, nil, true
	}

	supplied := gateway.Credentials{}
	for k := range req.Credentials {
		if !slices.Contains(s.Supplied(), k) {
			http.Error(w, "credentials."+k+" is not something a "+req.Provider+" channel takes", http.StatusBadRequest)
			return nil, nil, false
		}
	}
	for _, k := range s.Supplied() {
		v := strings.TrimSpace(req.Credentials[k])
		if v == "" {
			http.Error(w, "credentials."+k+" is required for a "+req.Provider+" channel", http.StatusBadRequest)
			return nil, nil, false
		}
		supplied[k] = v
	}

	out, err := s.SetupRequest(supplied)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return nil, nil, false
	}
	status, body, err := h.ask(r.Context(), out)
	if err != nil {
		h.logger.WarnContext(r.Context(), "could not reach a provider to set up a channel",
			"provider", req.Provider, "error", err)
		http.Error(w, "could not reach "+req.Provider+" to check the credentials; try again", http.StatusBadGateway)
		return nil, nil, false
	}
	completed, warnings, err := s.Complete(status, body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return nil, nil, false
	}

	// Only keys the provider declares, and never the signing secret: what a
	// provider's answer says cannot widen what the channel holds.
	p, _ := h.providers.Get(req.Provider)
	creds := map[string]string{}
	for k, v := range completed {
		if k != gateway.KeySigning && slices.Contains(p.Keys(), k) {
			creds[k] = v
		}
	}
	maps.Copy(creds, supplied)
	return creds, warnings, true
}

// ask sends a provider's setup request. The URL can hold a credential, as a
// bot token does, so an error never quotes it.
func (h *handler) ask(ctx context.Context, out gateway.OutboundRequest) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, out.URL, bytes.NewReader(out.Body))
	if err != nil {
		return 0, nil, errors.New("the provider's setup request is malformed")
	}
	req.Header = out.Header.Clone()
	resp, err := h.setup.Do(req) //nolint:gosec // G704: the client's dialer refuses what the team may not reach
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, setupReadLimit))
	if err != nil {
		return 0, nil, err
	}
	return resp.StatusCode, body, nil
}

func newSecret() (string, error) {
	buf := make([]byte, secretBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return secretPrefix + base64.RawURLEncoding.EncodeToString(buf), nil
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

	params, ok := h.page(w, r, teamID, limit)
	if !ok {
		return
	}
	params.Moderator = h.readsEveryConversation(r, u, teamID)
	params.Viewer = u.ID

	rows, err := h.store.ListChannelsByTeam(r.Context(), params)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to list channels", err)
		return
	}
	if ids := botless(rows, limit); len(ids) > 0 {
		h.logger.ErrorContext(r.Context(), "channels: channels listed without their bot", "team_id", teamID, "channel_ids", ids)
	}

	page, err := api.MapPage(rows, limit,
		func(row db.ListChannelsByTeamRow) any {
			return channelCursor{CreatedAt: row.Channel.CreatedAt, ID: row.Channel.ID}
		},
		h.viewListed,
	)
	if err != nil {
		api.Fail(w, h.logger, u, "failed to page channels", err)
		return
	}

	api.WriteJSON(w, h.logger, http.StatusOK, page)
}

func (h *handler) page(w http.ResponseWriter, r *http.Request, teamID uuid.UUID, limit int32) (db.ListChannelsByTeamParams, bool) {
	params := db.ListChannelsByTeamParams{TeamID: teamID, PageSize: limit + 1}

	raw := r.URL.Query().Get("cursor")
	if raw == "" {
		return params, true
	}

	var c channelCursor
	if !api.DecodeCursor(w, raw, &c) {
		return params, false
	}

	params.UseCursor = true
	params.AfterCreatedAt = c.CreatedAt
	params.AfterID = c.ID
	return params, true
}

// The reply modes: a run's answer alone, or each of its steps and then it.
const (
	replyFinal  = "final"
	replyEvents = "events"
)

// update sets where the channel's replies go, or with null stops them, and
// what they are.
func (h *handler) update(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)

	row, ok := h.channelInTeam(w, r)
	if !ok {
		return
	}

	var req updateRequest
	if !api.DecodeJSON(w, r, &req) {
		return
	}
	params, botParams, ok := h.updateRows(w, r, row, req)
	if !ok {
		return
	}
	var updated db.Channel
	var bot *db.Bot
	var err error
	if botParams.TriggerWord != nil {
		// A word on a number other channels link must stay one each, so the
		// change is checked with the number held.
		updated, bot, err = h.pairing.UpdateChannelOnItsNumber(r.Context(), params, botParams, sharedWordCheck(*botParams.TriggerWord))
	} else {
		updated, bot, err = h.store.UpdateChannelAndBot(r.Context(), params, botParams)
	}
	if err != nil {
		h.updateFailed(w, u, err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, h.view(updated, bot))
}

// updateRows checks a channel's edit and is the changes it makes: to the
// channel, and to its bot. A refusal is written to w.
func (h *handler) updateRows(
	w http.ResponseWriter, r *http.Request, row db.Channel, req updateRequest,
) (db.UpdateChannelParams, db.UpdateBotParams, bool) {
	if req.empty() {
		http.Error(w, "send reply_url, notify_strangers, reply_mode, answers_in, trigger_word, agent_id or several",
			http.StatusBadRequest)
		return db.UpdateChannelParams{}, db.UpdateBotParams{}, false
	}
	if req.AgentID != nil {
		if row.Provider == dashboardProvider {
			http.Error(w, "the dashboard channel names no agent: each conversation on it is started with one",
				http.StatusBadRequest)
			return db.UpdateChannelParams{}, db.UpdateBotParams{}, false
		}
		if !api.RequireTeamAgent(w, r, h.logger, h.store, row.TeamID, *req.AgentID) {
			return db.UpdateChannelParams{}, db.UpdateBotParams{}, false
		}
	}
	if !answersInOK(w, row.Provider, req.AnswersIn) {
		return db.UpdateChannelParams{}, db.UpdateBotParams{}, false
	}
	trigger, ok := h.triggerOK(w, row.Provider, req.TriggerWord)
	if !ok {
		return db.UpdateChannelParams{}, db.UpdateBotParams{}, false
	}
	if m := req.ReplyMode; m != nil {
		if *m != replyFinal && *m != replyEvents {
			http.Error(w, `reply_mode is "final" or "events"`, http.StatusBadRequest)
			return db.UpdateChannelParams{}, db.UpdateBotParams{}, false
		}
		if !h.providers.RepliesWithEvents(row.Provider) {
			http.Error(w, "the "+row.Provider+" provider sends no steps, so it takes no reply_mode",
				http.StatusBadRequest)
			return db.UpdateChannelParams{}, db.UpdateBotParams{}, false
		}
	}
	if !h.notifyOK(w, row.Provider, req.NotifyStrangers) {
		return db.UpdateChannelParams{}, db.UpdateBotParams{}, false
	}
	// "" stops replies as null does: a client generated from the spec cannot
	// always send a null for a required field.
	if v := req.ReplyURL.Value; v != nil && *v == "" {
		req.ReplyURL.Value = nil
	}
	if v := req.ReplyURL.Value; v != nil && !h.replyURLOK(w, row.Provider, *v) {
		return db.UpdateChannelParams{}, db.UpdateBotParams{}, false
	}

	params := db.UpdateChannelParams{
		ID: row.ID, TeamID: row.TeamID, SetReplyUrl: req.ReplyURL.Set, ReplyUrl: req.ReplyURL.Value,
		ReplyMode: req.ReplyMode,
	}
	if req.NotifyStrangers != nil {
		params.NotifyStrangers = pgtype.Bool{Bool: *req.NotifyStrangers, Valid: true}
	}
	botParams := db.UpdateBotParams{AnswersIn: req.AnswersIn, TriggerWord: trigger}
	// The agent that answers: the bot's, or a custom channel's default (the
	// dashboard channel was refused above). Only a dashboard conversation
	// keeps the agent it began with, so the next message in any chat here is
	// the new agent's; a run the old one has at work finishes as it would.
	switch {
	case req.AgentID == nil:
		// Not sent, or null: the agent stays as it is.
	case db.HasBots(row.Provider):
		botParams.AgentID = req.AgentID
	default:
		params.DefaultAgentID = req.AgentID
	}
	return params, botParams, true
}

// updateFailed answers an edit the database refused. A channel of a
// provider with bots always has its own: one missing is a fault
// (store.ErrNoBot, nothing changed), never a channel to show as answering
// everything.
func (h *handler) updateFailed(w http.ResponseWriter, u *auth.User, err error) {
	var shared *errWordShared
	switch {
	case errors.As(err, &shared):
		http.Error(w, shared.Error(), http.StatusConflict)
	case api.AgentKeyRefused(w, err):
	case dbkeys.IsChannelAgentTaken(err):
		http.Error(w, "another bot in this channel already speaks for that agent", http.StatusConflict)
	case dbkeys.IsChannelWordTaken(err):
		http.Error(w, "another bot in this channel is already called by that word", http.StatusConflict)
	case errors.Is(err, pgx.ErrNoRows):
		http.Error(w, "not found", http.StatusNotFound)
	default:
		api.Fail(w, h.logger, u, "failed to update channel", err)
	}
}

func (h *handler) replyURLOK(w http.ResponseWriter, provider, raw string) bool {
	if _, ok := h.providers.Replier(provider); !ok {
		http.Error(w, "the "+provider+" provider sends no replies, so it takes no reply_url", http.StatusBadRequest)
		return false
	}
	if !h.providers.TakesReplyURL(provider) {
		http.Error(w, "the "+provider+" provider replies in the conversation itself, so it takes no reply_url",
			http.StatusBadRequest)
		return false
	}
	if err := checkReplyURL(raw, h.allow); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

func (h *handler) delete(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)

	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}

	channelID, err := uuid.Parse(r.PathValue("channelID"))
	if err != nil {
		http.Error(w, "channel id must be a uuid", http.StatusBadRequest)
		return
	}

	row, err := h.store.GetChannel(r.Context(), channelID)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if err != nil {
		api.Fail(w, h.logger, u, "failed to read channel", err)
		return
	}

	if row.TeamID != teamID {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	// Every team has its dashboard channel for as long as it has a dashboard:
	// the conversations people have there are its sessions.
	if row.Provider == dashboardProvider {
		http.Error(w, "the dashboard channel is every team's, and cannot be deleted", http.StatusConflict)
		return
	}

	h.disconnect(r.Context(), row)
	if err := h.store.DeleteChannel(r.Context(), channelID); err != nil {
		api.Fail(w, h.logger, u, "failed to delete channel", err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// answersInOK refuses a place a channel cannot answer, when one was sent.
func answersInOK(w http.ResponseWriter, provider string, v *string) bool {
	if v == nil {
		return true
	}
	// A channel with no bot answers everything it is sent: there is nothing
	// to keep the setting on.
	if !db.HasBots(provider) {
		http.Error(w, "the "+provider+" provider answers everything it is sent, so it takes no answers_in",
			http.StatusBadRequest)
		return false
	}
	if gateway.AnswersIn(*v).Valid() {
		return true
	}
	http.Error(w, `answers_in is "everywhere", "groups" or "direct"`, http.StatusBadRequest)
	return false
}

// triggerOK refuses a trigger word for a provider that cannot be called by
// one, and a word nobody could type as one. The word comes back trimmed, ""
// when it is taken away, nil when none was sent.
func (h *handler) triggerOK(w http.ResponseWriter, provider string, v *string) (*string, bool) {
	if v == nil {
		return nil, true
	}
	if !h.providers.HoldsConnection(provider) {
		http.Error(w, "the "+provider+" provider is not called by a word, so it takes no trigger_word", http.StatusBadRequest)
		return nil, false
	}
	word := strings.TrimSpace(*v)
	if word != "" && !gateway.ValidTriggerWord(word) {
		http.Error(w, fmt.Sprintf("trigger_word is one word of at most %d characters, with a letter or digit in it, such as @Fduv",
			gateway.TriggerWordMax), http.StatusBadRequest)
		return nil, false
	}
	return &word, true
}

// notifyOK refuses notify_strangers for a provider that sends no notices.
func (h *handler) notifyOK(w http.ResponseWriter, provider string, v *bool) bool {
	if v == nil {
		return true
	}
	if _, ok := h.providers.Notifier(provider); ok {
		return true
	}
	http.Error(w, "the "+provider+" provider sends no notices, so it takes no notify_strangers", http.StatusBadRequest)
	return false
}

// view is a channel as the API shows it, with the settings of its bot, the
// one with its id; a channel with none (custom, the dashboard) answers
// everywhere and has no word.
func (h *handler) view(row db.Channel, bot *db.Bot) channel {
	c := channel{ID: row.ID, TeamID: row.TeamID, Provider: row.Provider, Name: row.Name}
	if row.ReplyUrl != nil {
		c.ReplyURL = *row.ReplyUrl
	}
	_, c.CanReply = h.providers.Replier(row.Provider)
	_, c.CanNotify = h.providers.Notifier(row.Provider)
	c.NotifyStrangers = c.CanNotify && row.NotifyStrangers
	c.TakesReplyURL = h.providers.TakesReplyURL(row.Provider)
	c.CanShowEvents = h.providers.RepliesWithEvents(row.Provider)
	c.CanPair = h.providers.HoldsConnection(row.Provider)
	a := gateway.AnsweringOf(bot)
	c.AnswersIn = string(a.Where)
	// A word calls a number that is someone's own, which only a linked
	// device is: the adapter that holds its connection sees the owner's own.
	c.CanTriggerWord = c.CanPair
	c.AgentID = row.DefaultAgentID
	if bot != nil {
		c.TriggerWord, c.AgentID = bot.TriggerWord, bot.AgentID
	}
	c.ReplyMode = replyFinal
	if c.CanShowEvents {
		c.ReplyMode = row.ReplyMode
	}
	if h.hookBase == "" {
		return c
	}

	p, ok := h.providers.Get(row.Provider)
	if !ok || len(p.Routes()) == 0 {
		return c
	}
	c.HookURL = h.hookBase + "/hooks/" + row.Provider + "/" + row.ID.String() + p.Routes()[0].Suffix
	return c
}

func (h *handler) viewListed(row db.ListChannelsByTeamRow) listedChannel {
	return listedChannel{
		channel: h.view(row.Channel, listedBot(row)), LastMessageAt: row.LastMessageAt, Sessions24h: row.Sessions24h,
	}
}

// botless are the channels of rows that hold bots and have none: a fault,
// as the hook and the edit treat it (a 500 each). The list still shows
// them, so one broken row hides none of the others, and says them once per
// page: the row read past limit, to see whether a next page exists, is said
// on the page that shows it.
func botless(rows []db.ListChannelsByTeamRow, limit int32) []uuid.UUID {
	var ids []uuid.UUID
	for _, row := range rows[:min(len(rows), int(limit))] {
		if listedBot(row) == nil && db.HasBots(row.Channel.Provider) {
			ids = append(ids, row.Channel.ID)
		}
	}
	return ids
}

// readsEveryConversation is whether the caller counts direct sessions they are
// not in. A failed check counts less and says so in the log, as the summary does.
func (h *handler) readsEveryConversation(r *http.Request, u *auth.User, teamID uuid.UUID) bool {
	ok, err := h.authz.Can(r.Context(), u, authz.Action("session:read_all"), authz.Resource{TeamID: teamID})
	if err != nil {
		h.logger.ErrorContext(r.Context(), "failed to check session:read_all", "error", err, "team_id", teamID)
		return false
	}
	return ok
}

// listedBot is the bot settings a listed channel was read with, nil for a
// channel with no bot.
func listedBot(row db.ListChannelsByTeamRow) *db.Bot {
	if row.BotID == nil || row.BotAnswersIn == nil {
		return nil
	}
	return &db.Bot{
		ID: *row.BotID, ChannelID: row.Channel.ID, TeamID: row.Channel.TeamID, AgentID: row.BotAgentID,
		AnswersIn: *row.BotAnswersIn, TriggerWord: row.BotTriggerWord,
	}
}
