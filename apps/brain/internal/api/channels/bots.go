package channels

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/dbkeys"
)

// BotStore is what the bots of a channel are read and changed through.
type BotStore interface {
	GetAgent(ctx context.Context, id uuid.UUID) (db.Agent, error)
	// AddBot adds a bot with an id of its own; ChangeBot changes one. Both
	// check the account its credentials are in against the channel's, and
	// a word with check, with the channel and its number held.
	AddBot(ctx context.Context, arg db.CreateOwnBotParams, account string, check store.WordCheck) (db.Bot, error)
	ChangeBot(ctx context.Context, channel uuid.UUID, arg db.UpdateBotParams, account string, check store.WordCheck) (db.Bot, error)
	ListChannelBots(ctx context.Context, arg db.ListChannelBotsParams) ([]db.ListChannelBotsRow, error)
	GetChannelBot(ctx context.Context, arg db.GetChannelBotParams) (db.GetChannelBotRow, error)
	DeleteOwnBot(ctx context.Context, arg db.DeleteOwnBotParams) (int64, error)
	ListChannelBotIDs(ctx context.Context, channelID uuid.UUID) ([]uuid.UUID, error)
}

func (h *handler) routeBots(r *api.Router) {
	bots := "/{id}/channels/{channelID}/bots"
	r.Get(bots, h.listBots)
	r.Post(bots, h.addBot)
	r.Get(bots+"/{botID}", h.getBot)
	r.Patch(bots+"/{botID}", h.changeBot)
	r.Delete(bots+"/{botID}", h.removeBot)
}

// botsChannel is the channel in the path, refused unless it is the team's
// and its provider has bots.
func (h *handler) botsChannel(w http.ResponseWriter, r *http.Request) (db.Channel, bool) {
	row, ok := h.channelInTeam(w, r)
	if !ok {
		return row, false
	}
	if !db.HasBots(row.Provider) {
		http.Error(w, "the "+row.Provider+" provider has no bots: the agent comes with each message, or is picked",
			http.StatusBadRequest)
		return row, false
	}
	return row, true
}

// botOf is the channel's bot named in the path.
func (h *handler) botOf(w http.ResponseWriter, r *http.Request, ch db.Channel) (db.GetChannelBotRow, bool) {
	id, err := uuid.Parse(r.PathValue("botID"))
	if err != nil {
		http.Error(w, "bot id must be a uuid", http.StatusBadRequest)
		return db.GetChannelBotRow{}, false
	}
	row, err := h.store.GetChannelBot(r.Context(), db.GetChannelBotParams{ID: id, ChannelID: ch.ID, TeamID: ch.TeamID})
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "not found", http.StatusNotFound)
		return row, false
	}
	if err != nil {
		api.Fail(w, h.logger, api.Caller(r), "failed to read the bot", err)
		return row, false
	}
	return row, true
}

// agentOf is the team's agent named by id, refused (400) when it is not one
// of the team's.
func (h *handler) agentOf(w http.ResponseWriter, r *http.Request, team, id uuid.UUID) (db.Agent, bool) {
	a, err := h.store.GetAgent(r.Context(), id)
	switch {
	case errors.Is(err, pgx.ErrNoRows) || err == nil && a.TeamID != team:
		http.Error(w, api.NotTeamsAgent, http.StatusBadRequest)
		return a, false
	case err != nil:
		api.Fail(w, h.logger, api.Caller(r), "failed to read the agent", err)
		return a, false
	}
	return a, true
}

func (h *handler) listBots(w http.ResponseWriter, r *http.Request) {
	ch, ok := h.botsChannel(w, r)
	if !ok {
		return
	}
	limit, ok := api.Limit(w, r)
	if !ok {
		return
	}
	params := db.ListChannelBotsParams{ChannelID: ch.ID, TeamID: ch.TeamID, PageSize: limit + 1}
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		var c channelCursor
		if !api.DecodeCursor(w, raw, &c) {
			return
		}
		params.UseCursor, params.AfterCreatedAt, params.AfterID = true, c.CreatedAt, c.ID
	}
	rows, err := h.store.ListChannelBots(r.Context(), params)
	if err != nil {
		api.Fail(w, h.logger, api.Caller(r), "failed to list bots", err)
		return
	}
	page, err := api.MapPage(rows, limit,
		func(row db.ListChannelBotsRow) any {
			return channelCursor{CreatedAt: row.Bot.CreatedAt, ID: row.Bot.ID}
		},
		func(row db.ListChannelBotsRow) bot { return h.botView(ch, row.Bot, row.AgentName) },
	)
	if err != nil {
		api.Fail(w, h.logger, api.Caller(r), "failed to page bots", err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, page)
}

func (h *handler) getBot(w http.ResponseWriter, r *http.Request) {
	ch, ok := h.botsChannel(w, r)
	if !ok {
		return
	}
	row, ok := h.botOf(w, r, ch)
	if !ok {
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, h.botView(ch, row.Bot, row.AgentName))
}

// addBot adds a bot to a channel, with an id, a hook URL and a secret path
// of its own. Everything that needs no network is checked first, then the
// platform is asked about the credentials, and only then is anything
// written; a failure after the row is written takes it away again.
func (h *handler) addBot(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)
	ch, ok := h.botsChannel(w, r)
	if !ok {
		return
	}
	var req botRequest
	if !api.DecodeJSON(w, r, &req) {
		return
	}
	if req.AgentID == nil {
		http.Error(w, "agent_id is required: every bot speaks for an agent", http.StatusBadRequest)
		return
	}
	agent, ok := h.agentOf(w, r, ch.TeamID, *req.AgentID)
	if !ok {
		return
	}
	name := agent.Name
	if req.Name != nil {
		if name, ok = api.Name(*req.Name, maxNameBytes); !ok {
			http.Error(w, "name must be between 1 and 200 characters", http.StatusBadRequest)
			return
		}
	}
	if !answersInOK(w, ch.Provider, req.AnswersIn) {
		return
	}
	word, ok := h.triggerOK(w, ch.Provider, req.TriggerWord)
	if !ok {
		return
	}
	if req.SigningSecret == nil && h.providers.IssuesSigningSecret(ch.Provider) {
		http.Error(w, "signing_secret is required for a "+ch.Provider+" bot: paste the one the "+
			ch.Provider+" app's settings show", http.StatusBadRequest)
		return
	}
	secret, generated, ok := h.signingSecret(w, req.SigningSecret)
	if !ok {
		return
	}
	creds, warnings, who, ok := h.credentials(w, r, ch.Provider, req.Credentials)
	if !ok {
		return
	}
	creds[gateway.KeySigning] = secret

	arg := db.CreateOwnBotParams{
		TeamID: ch.TeamID, ChannelID: ch.ID, AgentID: &agent.ID, Name: name, AnswersIn: req.AnswersIn, TriggerWord: word,
	}
	if who.Bot != "" {
		arg.BotRef = &who.Bot
	}
	made, err := h.store.AddBot(r.Context(), arg, who.Account, h.wordCheck(ch.Provider, word, true))
	if err != nil {
		h.botFailed(w, u, err)
		return
	}
	undo := func(ctx context.Context) {
		// The bots tombstone queues its secret path for the purge.
		if _, err := h.store.DeleteOwnBot(ctx, db.DeleteOwnBotParams{ID: made.ID, ChannelID: ch.ID, TeamID: ch.TeamID}); err != nil {
			h.logger.ErrorContext(ctx, "a bot that could not be connected was left behind", "bot_id", made.ID, "error", err)
		}
	}
	if err := h.secrets.PutAll(r.Context(), gateway.BotSecretPath(ch.TeamID, made.ID), creds); err != nil {
		undo(r.Context())
		h.logger.ErrorContext(r.Context(), "failed to store a bot's secret", "subject", u.Subject, "bot_id", made.ID, "error", err)
		http.Error(w, "the secret store is unavailable", http.StatusServiceUnavailable)
		return
	}

	out := addedBot{bot: h.botView(ch, made, agent.Name), Warnings: warnings}
	if generated {
		out.SigningSecret = secret
	}
	if out.Connected, ok = h.connect(w, r, ch.Provider, made.ID, out.HookURL, creds, undo); !ok {
		return
	}
	api.WriteJSON(w, h.logger, http.StatusCreated, out)
}

// changeBot changes what it is sent and nothing else. New credentials are
// checked with the platform as a new bot's are, must be in the channel's
// account, and replace the old in one write, keeping the signing secret
// unless a new one is sent.
func (h *handler) changeBot(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)
	ch, ok := h.botsChannel(w, r)
	if !ok {
		return
	}
	cur, ok := h.botOf(w, r, ch)
	if !ok {
		return
	}
	var req botRequest
	if !api.DecodeJSON(w, r, &req) {
		return
	}
	if req.empty() {
		http.Error(w, "send agent_id, name, answers_in, trigger_word, credentials, signing_secret or several",
			http.StatusBadRequest)
		return
	}
	arg := db.UpdateBotParams{ID: cur.Bot.ID, TeamID: ch.TeamID, AnswersIn: req.AnswersIn}
	agentName := cur.AgentName
	if req.AgentID != nil {
		a, ok := h.agentOf(w, r, ch.TeamID, *req.AgentID)
		if !ok {
			return
		}
		arg.AgentID, agentName = &a.ID, a.Name
	}
	if req.Name != nil {
		name, ok := api.Name(*req.Name, maxNameBytes)
		if !ok {
			http.Error(w, "name must be between 1 and 200 characters", http.StatusBadRequest)
			return
		}
		arg.Name = &name
	}
	if !answersInOK(w, ch.Provider, req.AnswersIn) {
		return
	}
	word, ok := h.triggerOK(w, ch.Provider, req.TriggerWord)
	if !ok {
		return
	}
	arg.TriggerWord = word

	var creds map[string]string
	var warnings []string
	var who gateway.Identity
	if req.Credentials != nil || req.SigningSecret != nil {
		if creds, warnings, who, ok = h.newCredentials(w, r, ch, cur.Bot.ID, req); !ok {
			return
		}
		if who.Bot != "" {
			arg.BotRef = &who.Bot
		}
	}
	changed, err := h.store.ChangeBot(r.Context(), ch.ID, arg, who.Account, h.wordCheck(ch.Provider, word, false))
	if err != nil {
		h.botFailed(w, u, err)
		return
	}
	out := addedBot{bot: h.botView(ch, changed, agentName), Warnings: warnings}
	if creds != nil {
		if err := h.secrets.PutAll(r.Context(), gateway.BotSecretPath(ch.TeamID, changed.ID), creds); err != nil {
			h.logger.ErrorContext(r.Context(), "failed to store a bot's new secret",
				"subject", u.Subject, "bot_id", changed.ID, "error", err)
			http.Error(w, "the secret store is unavailable; the bot keeps its old credentials", http.StatusServiceUnavailable)
			return
		}
		// Pointed again with the new token; the old credentials are gone, so
		// there is nothing to undo to.
		if out.Connected, ok = h.connect(w, r, ch.Provider, changed.ID, out.HookURL, creds, func(context.Context) {}); !ok {
			return
		}
	}
	api.WriteJSON(w, h.logger, http.StatusOK, out)
}

// newCredentials is a bot's credentials after a change: what was sent,
// checked with the platform, and the signing secret it has unless a new one
// was sent.
func (h *handler) newCredentials(
	w http.ResponseWriter, r *http.Request, ch db.Channel, id uuid.UUID, req botRequest,
) (map[string]string, []string, gateway.Identity, bool) {
	var who gateway.Identity
	if req.Credentials == nil {
		http.Error(w, "send credentials with a new signing_secret: the two are kept together", http.StatusBadRequest)
		return nil, nil, who, false
	}
	creds, warnings, who, ok := h.credentials(w, r, ch.Provider, req.Credentials)
	if !ok {
		return nil, nil, who, false
	}
	if req.SigningSecret != nil {
		secret, _, ok := h.signingSecret(w, req.SigningSecret)
		if !ok {
			return nil, nil, who, false
		}
		creds[gateway.KeySigning] = secret
		return creds, warnings, who, true
	}
	old, err := h.secrets.Get(r.Context(), gateway.BotSecretPath(ch.TeamID, id), gateway.KeySigning)
	if err != nil {
		api.Fail(w, h.logger, api.Caller(r), "failed to read the bot's signing secret", err)
		return nil, nil, who, false
	}
	creds[gateway.KeySigning] = old
	return creds, warnings, who, true
}

// removeBot removes a bot, after telling its platform to stop posting. The
// channel's first bot carries the channel's id, its hook URL and secret
// path, so it goes only with the channel.
func (h *handler) removeBot(w http.ResponseWriter, r *http.Request) {
	ch, ok := h.botsChannel(w, r)
	if !ok {
		return
	}
	cur, ok := h.botOf(w, r, ch)
	if !ok {
		return
	}
	if cur.Bot.ID == ch.ID {
		http.Error(w, cur.Bot.Name+" is the channel's first bot and carries its hook URL: change its agent instead, "+
			"or delete the channel", http.StatusConflict)
		return
	}
	h.disconnect(r.Context(), ch.Provider, ch.TeamID, cur.Bot.ID)
	n, err := h.store.DeleteOwnBot(r.Context(), db.DeleteOwnBotParams{ID: cur.Bot.ID, ChannelID: ch.ID, TeamID: ch.TeamID})
	switch {
	case err != nil:
		api.Fail(w, h.logger, api.Caller(r), "failed to remove the bot", err)
	case n == 0:
		http.Error(w, "not found", http.StatusNotFound)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// disconnectAll tells the platform to stop posting to each of a channel's
// bots, before the channel and its bots go.
func (h *handler) disconnectAll(ctx context.Context, ch db.Channel) {
	if _, can := h.providers.Connector(ch.Provider); !can {
		return
	}
	ids, err := h.store.ListChannelBotIDs(ctx, ch.ID)
	if err != nil {
		h.logger.WarnContext(ctx, "could not list a channel's bots to disconnect them", "channel_id", ch.ID, "error", err)
		return
	}
	for _, id := range ids {
		h.disconnect(ctx, ch.Provider, ch.TeamID, id)
	}
}

// wordCheck is the rule a bot's word on a linked number keeps: at most one
// bot of the channel answers without a word, no two words one message could
// both hold, and on a number other channels link too, a word of its own.
// nil where the provider is not called by words. adding is whether a word
// left out means none (a new bot) rather than unchanged.
func (h *handler) wordCheck(provider string, word *string, adding bool) store.WordCheck {
	if !h.providers.HoldsConnection(provider) || word == nil && !adding {
		return nil
	}
	w := ""
	if word != nil {
		w = *word
	}
	shared := sharedWordCheck(w)
	return func(siblings []db.Bot, sharers []db.ListWhatsAppSharersRow) error {
		for _, b := range siblings {
			other := deref(b.TriggerWord)
			switch {
			case w == "" && other == "":
				return &errWordShared{why: b.Name + " already answers every message without a word; give this bot one"}
			case gateway.WordsOverlap(w, other):
				return &errWordShared{why: fmt.Sprintf("%s answers %s; one message could hold both words, so pick another",
					b.Name, other)}
			}
		}
		return shared(sharers)
	}
}

// botFailed answers a bot the database would not add or change.
func (h *handler) botFailed(w http.ResponseWriter, u *auth.User, err error) {
	var shared *errWordShared
	var other *store.OtherAccountError
	switch {
	case errors.As(err, &shared):
		http.Error(w, shared.Error(), http.StatusConflict)
	case errors.As(err, &other):
		http.Error(w, fmt.Sprintf("the token is for another workspace (%s), not this channel's (%s): connect it as its own channel",
			other.Bot, other.Channel), http.StatusUnprocessableEntity)
	case errors.Is(err, store.ErrNoBots):
		http.Error(w, "this channel's provider has no bots", http.StatusBadRequest)
	case api.AgentKeyRefused(w, err):
	case dbkeys.IsChannelAgentTaken(err):
		http.Error(w, "another bot in this channel already speaks for that agent", http.StatusConflict)
	case dbkeys.IsChannelWordTaken(err):
		http.Error(w, "another bot in this channel is already called by that word", http.StatusConflict)
	case errors.Is(err, pgx.ErrNoRows):
		http.Error(w, "not found", http.StatusNotFound)
	default:
		api.Fail(w, h.logger, u, "failed to save the bot", err)
	}
}

// botView is a bot as the API shows it.
func (h *handler) botView(ch db.Channel, b db.Bot, agentName string) bot {
	out := bot{
		ID: b.ID, ChannelID: b.ChannelID, TeamID: b.TeamID, Name: b.Name, AgentName: agentName,
		AnswersIn: b.AnswersIn, TriggerWord: b.TriggerWord, BotRef: b.BotRef, First: b.ID == ch.ID,
		CreatedAt: b.CreatedAt,
	}
	if b.AgentID != nil {
		out.AgentID = *b.AgentID
	}
	if h.hookBase == "" {
		return out
	}
	if p, ok := h.providers.Get(ch.Provider); ok && len(p.Routes()) > 0 {
		out.HookURL = h.hookBase + "/hooks/" + ch.Provider + "/" + b.ID.String() + p.Routes()[0].Suffix
	}
	return out
}

// bot is one bot of a channel: an identity on the platform that speaks for
// one agent.
type bot struct {
	ID        uuid.UUID `json:"id"`
	ChannelID uuid.UUID `json:"channel_id"`
	TeamID    uuid.UUID `json:"team_id"`
	Name      string    `json:"name"`
	AgentID   uuid.UUID `json:"agent_id"`
	AgentName string    `json:"agent_name"`
	AnswersIn string    `json:"answers_in"`
	// TriggerWord is the word a message must hold to ask it; null is none.
	TriggerWord *string `json:"trigger_word"`
	// BotRef is its own user on the platform, null until known.
	BotRef  *string `json:"bot_ref"`
	HookURL string  `json:"hook_url,omitempty"`
	// First is the channel's first bot, which has the channel's id and goes
	// only with it.
	First     bool      `json:"first"`
	CreatedAt time.Time `json:"created_at"`
}

// addedBot is a bot just added or changed: a generated signing secret, shown
// once, whether the platform was pointed at it, and what to know about the
// platform's account.
type addedBot struct {
	bot
	SigningSecret string   `json:"signing_secret,omitempty"`
	Connected     bool     `json:"connected"`
	Warnings      []string `json:"warnings,omitempty"`
}

// botRequest adds a bot, or changes what it names of one.
type botRequest struct {
	AgentID       *uuid.UUID        `json:"agent_id"`
	Name          *string           `json:"name"`
	AnswersIn     *string           `json:"answers_in"`
	TriggerWord   *string           `json:"trigger_word"`
	Credentials   map[string]string `json:"credentials"`
	SigningSecret *string           `json:"signing_secret"`
}

func (r botRequest) empty() bool {
	return r.AgentID == nil && r.Name == nil && r.AnswersIn == nil && r.TriggerWord == nil &&
		r.Credentials == nil && r.SigningSecret == nil
}
