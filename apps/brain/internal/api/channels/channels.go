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
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/secrets"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/dbkeys"
)

const (
	codeUniqueViolation = "23505"

	secretBytes  = 32
	secretPrefix = "oawh_"

	setupReadLimit = 64 << 10
)

// What a taken name is refused with, on connecting a channel and on renaming one.
const channelNameTaken = "a channel with that name already exists"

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
	BotStore
	DeviceStore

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
	CalledByWord(name string) bool
	ReadLive(name string) bool
}

// Models asks a model one small question, for the error of one that does not
// answer: a name that its gateway does not know would only show as a slow answer.
type Models interface {
	Answers(ctx context.Context, model string) error
}

// ModelRefused is what the model gateway says to a name it cannot use.
type ModelRefused string

func (r ModelRefused) Error() string { return string(r) }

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
	// models is nil where this brain has no model gateway to ask.
	models Models
	// secretTimeout bounds a bot's secret read and write with its channel
	// held (defaultSecretTimeout).
	secretTimeout time.Duration
}

func New(
	logger *slog.Logger, s Store, a api.Authorizer, sec Secrets, p Providers, hookBase string,
	allow func(netip.Addr) bool, setup *http.Client, kick Kicker, pairing PairingStore, models Models,
) *api.Router {
	return newHandler(logger, s, a, sec, p, hookBase, allow, setup, kick, pairing, models).routes()
}

func newHandler(
	logger *slog.Logger, s Store, a api.Authorizer, sec Secrets, p Providers, hookBase string,
	allow func(netip.Addr) bool, setup *http.Client, kick Kicker, pairing PairingStore, models Models,
) *handler {
	return &handler{
		logger: logger, store: s, authz: a, secrets: sec, providers: p,
		hookBase: strings.TrimSuffix(hookBase, "/"), allow: allow, setup: setup, kick: kick, pairing: pairing, models: models,
		secretTimeout: defaultSecretTimeout,
	}
}

func (h *handler) routes() *api.Router {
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
	h.routeBots(r)
	h.routeDevices(r)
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
	rows := h.createRows(w, r, teamID, req)
	if rows == nil {
		return
	}

	if !h.signingSecretSent(w, req.Provider, req.SigningSecret, "channel") {
		return
	}
	secret, ok := h.signingSecret(w, req.SigningSecret)
	if !ok {
		return
	}
	got, ok := h.credentials(w, r, req.Provider, req.Credentials)
	if !ok {
		return
	}
	creds := got.creds
	creds[gateway.KeySigning] = secret.value
	if got.who.Account != "" {
		rows.channel.AccountRef = &got.who.Account
	}
	if rows.bot != nil && got.who.Bot != "" {
		rows.bot.BotRef = &got.who.Bot
	}

	row, bot, err := h.store.CreateChannelWithBot(r.Context(), rows.channel, rows.bot)
	if err != nil {
		h.createFailed(w, u, err)
		return
	}

	// Nothing calls a chat read on its stream, so it keeps no secret, and
	// there is no platform to point at it.
	if h.providers.ReadLive(row.Provider) {
		api.WriteJSON(w, h.logger, http.StatusCreated, created{channel: h.view(row, bot), Connected: true})
		return
	}

	// One write: a store that keeps a path as one secret would keep only the
	// last of several.
	if err := h.secrets.PutAll(r.Context(),
		gateway.ChannelSecretPath(teamID, row.ID), creds); err != nil {

		ctx, cancel := detached(r.Context())
		defer cancel()
		if err := h.store.DeleteChannel(ctx, row.ID); err != nil {
			h.logger.Error("channel row left behind with no secret",
				"channel_id", row.ID, "error", err)
		}
		h.logger.Error("failed to store the channel secret",
			"subject", u.Subject, "channel_id", row.ID, "error", err)
		http.Error(w, "the secret store is unavailable", http.StatusServiceUnavailable)
		return
	}

	out := created{channel: h.view(row, bot), Warnings: got.warnings}
	if secret.generated {
		out.SigningSecret = secret.value
	}
	out.Connected, ok = h.connect(w, r, botTarget{row.Provider, row.TeamID, row.ID}, out.HookURL, creds,
		func(ctx context.Context) { h.undo(ctx, row) })
	if !ok {
		return
	}
	api.WriteJSON(w, h.logger, http.StatusCreated, out)
}

// newChannel is the rows a new channel is made of: the channel, and for a
// provider with bots, its first bot.
type newChannel struct {
	channel db.CreateChannelParams
	bot     *db.CreateBotParams
}

// createRows checks what a new channel says of itself, all but its
// credentials, and is the rows it makes: the channel, and for a provider
// with bots, its first bot. A refusal is written to w, and is nil.
func (h *handler) createRows(w http.ResponseWriter, r *http.Request, teamID uuid.UUID, req createRequest) *newChannel {
	name, ok := api.Name(req.Name)
	if !ok {
		http.Error(w, api.NameRule, http.StatusBadRequest)
		return nil
	}
	if _, known := h.providers.Get(req.Provider); !known {
		http.Error(w, "unknown provider", http.StatusBadRequest)
		return nil
	}
	if req.AgentID == nil {
		http.Error(w, "agent_id is required: every channel names the agent that answers it", http.StatusBadRequest)
		return nil
	}
	if !api.RequireTeamAgent(w, r, h.logger, h.store, teamID, *req.AgentID) {
		return nil
	}
	var replyURL *string
	if req.ReplyURL != nil {
		v := strings.TrimSpace(*req.ReplyURL)
		if !h.replyURLOK(w, req.Provider, v) {
			return nil
		}
		replyURL = &v
	}
	if !answersInOK(w, req.Provider, req.AnswersIn) || !h.notifyOK(w, req.Provider, req.NotifyStrangers) {
		return nil
	}
	trigger, ok := h.triggerOK(w, req.Provider, req.TriggerWord)
	if !ok {
		return nil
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
		return &newChannel{channel: params}
	}
	return &newChannel{channel: params, bot: &db.CreateBotParams{AnswersIn: req.AnswersIn, TriggerWord: trigger, AgentID: req.AgentID}}
}

// createFailed answers a channel the database would not make.
func (h *handler) createFailed(w http.ResponseWriter, u *auth.User, err error) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.ConstraintName == oneDeviceChannel {
		http.Error(w, "this team has its app channel already: a team has one, for everyone's devices", http.StatusConflict)
		return
	}
	if errors.As(err, &pgErr) && pgErr.Code == codeUniqueViolation {
		http.Error(w, channelNameTaken, http.StatusConflict)
		return
	}
	if errors.Is(err, store.ErrBotTaken) {
		http.Error(w, botTakenMessage, http.StatusConflict)
		return
	}
	// The keys hold an agent to the channel's own team, should it go after
	// it was read.
	if api.AgentKeyRefused(w, err) {
		return
	}
	api.Fail(w, h.logger, u, "failed to create channel", err)
}

// botTarget is one bot on its platform: where its credentials are kept
// (team and id) and whom to ask.
type botTarget struct {
	provider string
	team, id uuid.UUID
}

// connect points the platform at a bot just made or given new credentials,
// for a platform that can be told where to post. A bot the platform was not
// pointed at is one nothing ever reaches, so a refusal calls undo, when
// given, to take back what was made, rather than leaving it to look
// connected. With no public https address there is nothing to point at:
// the bot stays, and the person is shown the step instead.
func (h *handler) connect(
	w http.ResponseWriter, r *http.Request, t botTarget, hookURL string, creds map[string]string,
	undo func(context.Context),
) (connected, ok bool) {
	c, can := h.providers.Connector(t.provider)
	if !can {
		return false, true
	}
	// An address the platform cannot post to, none at all included, is the
	// adapter's to refuse: Telegram posts only to https.
	out, err := c.ConnectRequest(hookURL, creds)
	if err != nil {
		h.logger.InfoContext(r.Context(), "the platform is left for the person to point at the bot",
			"bot_id", t.id, "provider", t.provider, "reason", err)
		return false, true
	}
	refused := func(why string) {
		if undo == nil {
			http.Error(w, why+"; the bot keeps its new credentials, so send them again to retry", http.StatusBadGateway)
			return
		}
		ctx, cancel := detached(r.Context())
		defer cancel()
		undo(ctx)
		http.Error(w, why+", so nothing was made; try again", http.StatusBadGateway)
	}
	// Asked whether or not the caller still waits: a bot whose old user was
	// let go, or whose row is kept, is pointed here all the same.
	ctx, cancel := detached(r.Context())
	defer cancel()
	status, body, err := h.ask(ctx, out)
	if err != nil {
		h.logger.WarnContext(r.Context(), "could not reach a platform to point it at a bot",
			"bot_id", t.id, "provider", t.provider, "error", err)
		refused("could not reach " + t.provider + " to point it here")
		return false, false
	}
	if err := c.Answered(status, body); err != nil {
		refused(t.provider + " would not post here: " + err.Error())
		return false, false
	}
	return true, true
}

// undoTimeout bounds taking back what a refused request made, which runs
// whether or not its caller is still waiting.
const undoTimeout = 10 * time.Second

// detached is a context for cleaning up after ctx's request: its values, not
// its cancellation, which a caller hanging up would otherwise pass on.
func detached(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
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

// readSecret reads a bot's secret, every key its platform's adapter keeps,
// the signing secret among them.
func (h *handler) readSecret(ctx context.Context, t botTarget) (gateway.Credentials, error) {
	p, known := h.providers.Get(t.provider)
	if !known {
		return nil, fmt.Errorf("no provider %q", t.provider)
	}
	path := gateway.BotSecretPath(t.team, t.id)
	creds := gateway.Credentials{}
	for _, k := range p.Keys() {
		v, err := h.secrets.Get(ctx, path, k)
		switch {
		case errors.Is(err, secrets.ErrNotFound):
			// Absent, as reconnecting reads it: a key a bot was connected
			// without is not one to put back or disconnect with.
			continue
		case err != nil:
			return nil, fmt.Errorf("read %s of bot %s: %w", k, t.id, err)
		}
		creds[k] = v
	}
	return creds, nil
}

// botCreds reads a bot's credentials for telling the platform to stop
// posting to it. false when there is no platform to tell or they cannot be
// read (logged).
func (h *handler) botCreds(ctx context.Context, t botTarget) (gateway.Credentials, bool) {
	if _, can := h.providers.Connector(t.provider); !can {
		return nil, false
	}
	creds, err := h.readSecret(ctx, t)
	if err != nil {
		h.logger.WarnContext(ctx, "could not read a bot's credentials to disconnect it", "bot_id", t.id, "error", err)
		return nil, false
	}
	return creds, true
}

// disconnectWith tells the platform to stop posting to the bot these
// credentials are. It is best effort: the person asked for the bot to go,
// and a platform still posting is refused at the webhook as an unknown bot.
// Callers pass a detached context, so a caller hanging up still tells it.
func (h *handler) disconnectWith(ctx context.Context, t botTarget, creds gateway.Credentials) {
	c, can := h.providers.Connector(t.provider)
	if !can {
		return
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
		h.logger.WarnContext(ctx, "could not disconnect a bot from its platform",
			"bot_id", t.id, "provider", t.provider, "error", err)
	}
}

// signingSecretSent refuses, for a platform that issues its own signing
// secret (Slack), a request that sends none: one the brain made would refuse
// every delivery. It refuses one sent for a provider that keeps none. what is
// what is being connected, a channel or a bot.
func (h *handler) signingSecretSent(w http.ResponseWriter, provider string, given *string, what string) bool {
	if given != nil && h.providers.ReadLive(provider) {
		http.Error(w, "the "+provider+" provider keeps no secret, so it takes no signing_secret", http.StatusBadRequest)
		return false
	}
	if given != nil || !h.providers.IssuesSigningSecret(provider) {
		return true
	}
	http.Error(w, "signing_secret is required for a "+provider+" "+what+": paste the one the "+
		provider+" app's settings show", http.StatusBadRequest)
	return false
}

// signing is a signing secret, and whether the brain generated it, so it is
// shown once.
type signing struct {
	value     string
	generated bool
}

// signingSecret is the signing secret sent, else one generated. A refusal is
// written to w.
func (h *handler) signingSecret(w http.ResponseWriter, given *string) (signing, bool) {
	if given == nil {
		secret, err := newSecret()
		if err != nil {
			h.logger.Error("failed to generate a signing secret", "error", err)
			http.Error(w, "internal server error", http.StatusInternalServerError)
			return signing{}, false
		}
		return signing{value: secret, generated: true}, true
	}
	supplied := strings.TrimSpace(*given)
	if supplied == "" {
		http.Error(w, "signing_secret must not be empty; omit it to have one generated", http.StatusBadRequest)
		return signing{}, false
	}
	return signing{value: supplied}, true
}

// credentials is what a channel is connected with besides its signing secret:
// the keys its provider asks a person for, completed from the provider's own
// API, Telegram's bot from getMe. A provider that asks for nothing takes
// nothing, so a key it would never read is not stored.
func (h *handler) credentials(
	w http.ResponseWriter, r *http.Request, provider string, given map[string]string,
) (checked, bool) {
	s, asks := h.providers.Setup(provider)
	if !asks {
		if len(given) > 0 {
			http.Error(w, "the "+provider+" provider takes no credentials", http.StatusBadRequest)
			return checked{}, false
		}
		return checked{creds: map[string]string{}}, true
	}

	supplied := gateway.Credentials{}
	for k := range given {
		if !slices.Contains(s.Supplied(), k) {
			http.Error(w, "credentials."+k+" is not something a "+provider+" bot takes", http.StatusBadRequest)
			return checked{}, false
		}
	}
	for _, k := range s.Supplied() {
		v := strings.TrimSpace(given[k])
		if v == "" {
			http.Error(w, "credentials."+k+" is required for a "+provider+" bot", http.StatusBadRequest)
			return checked{}, false
		}
		supplied[k] = v
	}

	out, err := s.SetupRequest(supplied)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return checked{}, false
	}
	status, body, err := h.ask(r.Context(), out)
	if err != nil {
		h.logger.WarnContext(r.Context(), "could not reach a provider to check a bot's credentials",
			"provider", provider, "error", err)
		http.Error(w, "could not reach "+provider+" to check the credentials; try again", http.StatusBadGateway)
		return checked{}, false
	}
	completed, warnings, err := s.Complete(status, body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return checked{}, false
	}
	var who gateway.Identity
	if id, ok := s.(gateway.Identifier); ok {
		who = id.Identity(completed)
	}

	// Only keys the provider declares, and never the signing secret: what a
	// provider's answer says cannot widen what the bot holds.
	p, _ := h.providers.Get(provider)
	creds := map[string]string{}
	for k, v := range completed {
		if k != gateway.KeySigning && slices.Contains(p.Keys(), k) {
			creds[k] = v
		}
	}
	maps.Copy(creds, supplied)
	return checked{creds: creds, warnings: warnings, who: who}, true
}

// checked is credentials a platform accepted: what to keep, what the person
// should know about the account, and who the bot is.
type checked struct {
	creds    map[string]string
	warnings []string
	who      gateway.Identity
}

// ask sends a provider's setup request. The URL can hold a credential, as a
// bot token does, so an error never quotes it.
func (h *handler) ask(ctx context.Context, out gateway.OutboundRequest) (int, []byte, error) {
	return askPlatform(ctx, h.setup, out)
}

// askPlatform sends a request a platform's adapter built, with client, and
// reads at most setupReadLimit of the answer.
func askPlatform(ctx context.Context, client *http.Client, out gateway.OutboundRequest) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, out.URL, bytes.NewReader(out.Body))
	if err != nil {
		return 0, nil, errors.New("the provider's setup request is malformed")
	}
	req.Header = out.Header.Clone()
	resp, err := client.Do(req) //nolint:gosec // G704: the client's dialer refuses what the team may not reach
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
	edit := h.updateRows(w, r, row, req)
	if edit == nil {
		return
	}
	var updated db.Channel
	var bot *db.Bot
	var err error
	if word := edit.bot.TriggerWord; word != nil {
		// A word on a number other channels link must stay one each, so the
		// change is checked with the number held.
		updated, bot, err = h.pairing.UpdateChannelOnItsNumber(r.Context(), edit.channel, edit.bot,
			h.wordCheck(row.Provider, word, false))
	} else {
		updated, bot, err = h.store.UpdateChannelAndBot(r.Context(), edit.channel, edit.bot)
	}
	if err != nil {
		h.updateFailed(w, u, err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, h.view(updated, bot))
}

// channelEdit is what an edit changes: the channel, and its bot.
type channelEdit struct {
	channel db.UpdateChannelParams
	bot     db.UpdateBotParams
}

// updateRows checks a channel's edit and is the changes it makes: to the
// channel, and to its bot. A refusal is written to w, and is nil.
func (h *handler) updateRows(w http.ResponseWriter, r *http.Request, row db.Channel, req updateRequest) *channelEdit {
	if req.empty() {
		http.Error(w, "send name, reply_url, notify_strangers, reply_mode, answers_in, trigger_word, agent_id, fast_model or several",
			http.StatusBadRequest)
		return nil
	}
	name, ok := h.renameOK(w, row, req.Name)
	if !ok {
		return nil
	}
	if req.AgentID != nil {
		if row.Provider == dashboardProvider {
			http.Error(w, "the dashboard channel names no agent: each conversation on it is started with one",
				http.StatusBadRequest)
			return nil
		}
		if !api.RequireTeamAgent(w, r, h.logger, h.store, row.TeamID, *req.AgentID) {
			return nil
		}
	}
	if !answersInOK(w, row.Provider, req.AnswersIn) {
		return nil
	}
	trigger, ok := h.triggerOK(w, row.Provider, req.TriggerWord)
	if !ok {
		return nil
	}
	if m := req.ReplyMode; m != nil {
		if *m != replyFinal && *m != replyEvents {
			http.Error(w, `reply_mode is "final" or "events"`, http.StatusBadRequest)
			return nil
		}
		if !h.providers.RepliesWithEvents(row.Provider) {
			http.Error(w, "the "+row.Provider+" provider sends no steps, so it takes no reply_mode",
				http.StatusBadRequest)
			return nil
		}
	}
	if !h.notifyOK(w, row.Provider, req.NotifyStrangers) {
		return nil
	}
	// "" stops replies as null does: a client generated from the spec cannot
	// always send a null for a required field.
	if v := req.ReplyURL.Value; v != nil && *v == "" {
		req.ReplyURL.Value = nil
	}
	if v := req.ReplyURL.Value; v != nil && !h.replyURLOK(w, row.Provider, *v) {
		return nil
	}

	// Last, as it asks the model: nothing else of the edit is refused after it.
	fast, ok := h.fastModelOK(w, r, row, req.FastModel)
	if !ok {
		return nil
	}

	params := db.UpdateChannelParams{
		ID: row.ID, TeamID: row.TeamID, Name: name, SetReplyUrl: req.ReplyURL.Set, ReplyUrl: req.ReplyURL.Value,
		ReplyMode: req.ReplyMode, SetFastModel: req.FastModel.Set, FastModel: fast,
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
	return &channelEdit{channel: params, bot: botParams}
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
	case dbkeys.IsChannelNameTaken(err):
		http.Error(w, channelNameTaken, http.StatusConflict)
	case errors.Is(err, pgx.ErrNoRows):
		http.Error(w, "not found", http.StatusNotFound)
	default:
		api.Fail(w, h.logger, u, "failed to update channel", err)
	}
}

// renameOK is a new name checked by the rules a channel is connected with,
// trimmed; nil when none was sent. The dashboard's channel is the team's own
// and keeps its name.
func (h *handler) renameOK(w http.ResponseWriter, row db.Channel, given *string) (*string, bool) {
	if given == nil {
		return nil, true
	}
	if row.Provider == dashboardProvider {
		http.Error(w, "the dashboard channel keeps its name", http.StatusBadRequest)
		return nil, false
	}
	name, ok := api.Name(*given)
	if !ok {
		http.Error(w, api.NameRule, http.StatusBadRequest)
		return nil, false
	}
	return &name, true
}

// answersWithin is how long a model may take to answer as it is chosen. One that is
// to be fast is slow at more than a few seconds.
const answersWithin = 10 * time.Second

// fastModelOK is a fast model's name, checked and asked once, or nil for none.
func (h *handler) fastModelOK(w http.ResponseWriter, r *http.Request, row db.Channel, given nullableString) (*string, bool) {
	if !given.Set {
		return nil, true
	}
	if row.Provider != db.DeviceProvider {
		http.Error(w, "the "+row.Provider+" provider has no computers to work, so it takes no fast_model", http.StatusBadRequest)
		return nil, false
	}
	if given.Value == nil || strings.TrimSpace(*given.Value) == "" {
		return nil, true
	}
	name, ok := api.Name(*given.Value)
	if !ok {
		http.Error(w, "fast_model: "+api.NameRule, http.StatusBadRequest)
		return nil, false
	}
	if h.models == nil || row.FastModel != nil && *row.FastModel == name {
		return &name, true
	}
	ctx, cancel := context.WithTimeout(r.Context(), answersWithin)
	defer cancel()
	err := h.models.Answers(ctx, name)
	var no ModelRefused
	switch {
	case err == nil:
		return &name, true
	case errors.As(err, &no):
		http.Error(w, fmt.Sprintf("%q was not saved: %s", name, no), http.StatusBadRequest)
	case ctx.Err() != nil:
		http.Error(w, fmt.Sprintf("%q was not saved: it did not answer within %s", name, answersWithin), http.StatusBadGateway)
	default:
		h.logger.WarnContext(r.Context(), "a fast model could not be asked", "model", name, "error", err)
		http.Error(w, fmt.Sprintf("%q was not saved: the model gateway did not answer. Try again", name), http.StatusBadGateway)
	}
	return nil, false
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

	// Read before the delete, told after it: a delete that fails leaves
	// every bot connected.
	gone := h.botsLeaving(r.Context(), row)
	if err := h.store.DeleteChannel(r.Context(), channelID); err != nil {
		api.Fail(w, h.logger, u, "failed to delete channel", err)
		return
	}
	h.disconnectAll(r.Context(), gone)

	w.WriteHeader(http.StatusNoContent)
}

// answersInOK refuses a place a channel cannot answer, when one was sent.
func answersInOK(w http.ResponseWriter, provider string, v *string) bool {
	if v == nil {
		return true
	}
	// A channel with no bot answers everything it is sent: there is nothing
	// to keep the setting on. So does the app's, where every chat is direct.
	if !db.HasBots(provider) || db.ReadLive(provider) {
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
	if !h.providers.CalledByWord(provider) {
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
	c.CanTriggerWord = h.providers.CalledByWord(row.Provider)
	c.AgentID = row.DefaultAgentID
	if bot != nil {
		c.TriggerWord, c.AgentID = bot.TriggerWord, bot.AgentID
	}
	c.TakesFastModel, c.FastModel = row.Provider == db.DeviceProvider, row.FastModel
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
		BotCount: row.BotCount, BotAgents: nonNil(row.BotAgents),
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
	return api.Can(r, h.logger, h.authz, u, teamID, api.ReadEveryConversation)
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

// nonNil is list, or an empty one: a JSON array, never null.
func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
