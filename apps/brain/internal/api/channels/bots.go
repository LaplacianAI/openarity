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
	AgentHasBotHere(ctx context.Context, arg db.AgentHasBotHereParams) (bool, error)
	// AddBot adds a bot with an id of its own; ChangeBot changes one. Both
	// hold the channel and its number, check what the guard says (the
	// account, the word) and that no other bot on the platform is its user,
	// and run the guard's After before they commit.
	AddBot(ctx context.Context, arg db.CreateAddedBotParams, g store.BotGuard) (db.Bot, error)
	ChangeBot(ctx context.Context, channel uuid.UUID, arg db.UpdateBotParams, g store.BotGuard) (db.Bot, error)
	ListChannelBots(ctx context.Context, arg db.ListChannelBotsParams) ([]db.ListChannelBotsRow, error)
	GetChannelBot(ctx context.Context, arg db.GetChannelBotParams) (db.GetChannelBotRow, error)
	DeleteAddedBot(ctx context.Context, arg db.DeleteAddedBotParams) (int64, error)
	ListChannelBotIDs(ctx context.Context, channelID uuid.UUID) ([]uuid.UUID, error)
	// HoldChannelForBots runs fn with the channel held as a bot's change
	// holds it, against every other.
	HoldChannelForBots(ctx context.Context, channel uuid.UUID, fn func(context.Context) error) error
}

const (
	agentTakenMessage = "another bot in this channel already speaks for that agent"
	botTakenMessage   = "that bot is connected already: a bot has one webhook, so it is connected once, in one channel"
)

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

// botInChannel is the channel in the path and its bot named there.
func (h *handler) botInChannel(w http.ResponseWriter, r *http.Request) (db.Channel, db.GetChannelBotRow, bool) {
	ch, ok := h.botsChannel(w, r)
	if !ok {
		return ch, db.GetChannelBotRow{}, false
	}
	id, err := uuid.Parse(r.PathValue("botID"))
	if err != nil {
		http.Error(w, "bot id must be a uuid", http.StatusBadRequest)
		return ch, db.GetChannelBotRow{}, false
	}
	row, err := h.store.GetChannelBot(r.Context(), db.GetChannelBotParams{ID: id, ChannelID: ch.ID, TeamID: ch.TeamID})
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "not found", http.StatusNotFound)
		return ch, row, false
	}
	if err != nil {
		api.Fail(w, h.logger, api.Caller(r), "failed to read the bot", err)
		return ch, row, false
	}
	return ch, row, true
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

// botFields is what a request says of a bot, checked: nil is not sent.
type botFields struct {
	agent     *db.Agent
	name      *string
	answersIn *string
	word      *string
}

// checkBotFields checks what a bot request names, all but its credentials, for a
// channel: the agent is the team's, the name fits, and where it answers and
// its word are ones the platform takes. Nothing here asks the platform. A
// refusal is written to w.
func (h *handler) checkBotFields(w http.ResponseWriter, r *http.Request, ch db.Channel, req botRequest) (botFields, bool) {
	var f botFields
	if req.AgentID != nil {
		a, ok := h.agentOf(w, r, ch.TeamID, *req.AgentID)
		if !ok {
			return f, false
		}
		f.agent = &a
	}
	if req.Name != nil {
		name, ok := api.Name(*req.Name)
		if !ok {
			http.Error(w, api.NameRule, http.StatusBadRequest)
			return f, false
		}
		f.name = &name
	}
	if !answersInOK(w, ch.Provider, req.AnswersIn) {
		return f, false
	}
	f.answersIn = req.AnswersIn
	word, ok := h.triggerOK(w, ch.Provider, req.TriggerWord)
	f.word = word
	return f, ok
}

// agentFree refuses, before the platform is asked anything, an agent that
// has a bot in the channel already. The key holds the rule; this answers
// it without a network call.
func (h *handler) agentFree(w http.ResponseWriter, r *http.Request, ch db.Channel, agent uuid.UUID) bool {
	has, err := h.store.AgentHasBotHere(r.Context(), db.AgentHasBotHereParams{ChannelID: ch.ID, AgentID: agent})
	switch {
	case err != nil:
		api.Fail(w, h.logger, api.Caller(r), "failed to read the channel's bots", err)
		return false
	case has:
		http.Error(w, agentTakenMessage, http.StatusConflict)
		return false
	}
	return true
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
	// What to ask of the platform's app is told to those who can change it.
	mayFix := api.Can(r, h.logger, h.authz, api.Caller(r), ch.TeamID, writeChannels)
	page, err := api.MapPage(rows, limit,
		func(row db.ListChannelBotsRow) any {
			return channelCursor{CreatedAt: row.Bot.CreatedAt, ID: row.Bot.ID}
		},
		func(row db.ListChannelBotsRow) botView {
			v := h.viewBot(ch, row.Bot, row.AgentName)
			if mayFix {
				v.MissingScopes = row.MissingScopes
			}
			return v
		},
	)
	if err != nil {
		api.Fail(w, h.logger, api.Caller(r), "failed to page bots", err)
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, page)
}

func (h *handler) getBot(w http.ResponseWriter, r *http.Request) {
	ch, cur, ok := h.botInChannel(w, r)
	if !ok {
		return
	}
	api.WriteJSON(w, h.logger, http.StatusOK, h.viewBot(ch, cur.Bot, cur.AgentName))
}

// addBot adds a bot to a channel, with an id, a hook URL and a secret path
// of its own. Everything that needs no network is checked first, then the
// platform is asked about the credentials, then the row is written with its
// secret, committed only once the secret is kept; a platform that will not
// post to it takes it away again.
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
	f, ok := h.checkBotFields(w, r, ch, req)
	if !ok || !h.agentFree(w, r, ch, f.agent.ID) || !h.signingSecretSent(w, ch.Provider, req.SigningSecret, "bot") {
		return
	}
	name := f.agent.Name
	if f.name != nil {
		name = *f.name
	}
	secret, ok := h.signingSecret(w, req.SigningSecret)
	if !ok {
		return
	}
	got, ok := h.credentials(w, r, ch.Provider, req.Credentials)
	if !ok {
		return
	}
	got.creds[gateway.KeySigning] = secret.value

	arg := db.CreateAddedBotParams{
		TeamID: ch.TeamID, ChannelID: ch.ID, AgentID: &f.agent.ID, Name: name, AnswersIn: f.answersIn, TriggerWord: f.word,
	}
	if got.who.Bot != "" {
		arg.BotRef = &got.who.Bot
	}
	write := &secretWrite{provider: ch.Provider, team: ch.TeamID, channel: ch.ID, creds: got.creds, signing: true}
	guard := store.BotGuard{Account: got.who.Account, Check: h.wordCheck(ch.Provider, f.word, true)}
	// A bot of a chat read on its stream has no webhook and no connection to
	// keep a secret for, as its channel has none (create).
	keeps := !h.providers.ReadLive(ch.Provider)
	if keeps {
		guard.After = h.keepSecret(r.Context(), write)
	}
	made, err := h.store.AddBot(r.Context(), arg, guard)
	if err != nil {
		h.undoWrite(r.Context(), write)
		h.botFailed(w, u, err, "the bot was not added")
		return
	}

	t := botTarget{ch.Provider, ch.TeamID, made.ID}
	out := addedBot{botView: h.viewBot(ch, made, f.agent.Name), Warnings: got.warnings}
	if !keeps {
		out.Connected = true
		api.WriteJSON(w, h.logger, http.StatusCreated, out)
		return
	}
	if secret.generated {
		out.SigningSecret = secret.value
	}
	// The bots tombstone queues its secret path for the purge.
	undo := func(ctx context.Context) {
		if _, err := h.dropBot(ctx, ch, made.ID); err != nil {
			h.logger.ErrorContext(ctx, "a bot that could not be connected was left behind", "bot_id", made.ID, "error", err)
		}
	}
	if out.Connected, ok = h.connect(w, r, t, out.HookURL, got.creds, undo); !ok {
		return
	}
	api.WriteJSON(w, h.logger, http.StatusCreated, out)
}

// changeBot changes what it is sent and nothing else. New credentials are
// checked with the platform as a new bot's are, must be in the channel's
// account, and are written, keeping the signing secret unless a new one is
// sent, before the row's change commits. A bot given another platform user
// lets the old one go once the change is in, then the platform is pointed
// at the new.
func (h *handler) changeBot(w http.ResponseWriter, r *http.Request) {
	u := api.Caller(r)
	ch, cur, ok := h.botInChannel(w, r)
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
	f, ok := h.checkBotFields(w, r, ch, req)
	if !ok || !h.newAgentFree(w, r, ch, cur.Bot, f.agent) {
		return
	}
	arg := db.UpdateBotParams{ID: cur.Bot.ID, TeamID: ch.TeamID, AnswersIn: f.answersIn, TriggerWord: f.word, Name: f.name}
	agentName := cur.AgentName
	if f.agent != nil {
		arg.AgentID, agentName = &f.agent.ID, f.agent.Name
	}

	t := botTarget{ch.Provider, ch.TeamID, cur.Bot.ID}
	g := store.BotGuard{Check: h.wordCheck(ch.Provider, f.word, false)}
	var got checked
	var write *secretWrite
	if req.Credentials != nil || req.SigningSecret != nil {
		if got, write, ok = h.newCredentials(w, r, t, ch.ID, req); !ok {
			return
		}
		g.Account, g.After = got.who.Account, h.keepSecret(r.Context(), write)
		if got.who.Bot != "" {
			arg.BotRef = &got.who.Bot
		}
	}
	changed, err := h.store.ChangeBot(r.Context(), ch.ID, arg, g)
	if err != nil {
		if write != nil {
			h.undoWrite(r.Context(), write)
		}
		if errors.Is(err, errNoSigningSecret) {
			http.Error(w, "the bot's kept secret has no signing secret: send signing_secret with the credentials",
				http.StatusBadRequest)
			return
		}
		h.botFailed(w, u, err, "the bot is unchanged")
		return
	}
	out := addedBot{botView: h.viewBot(ch, changed, agentName), Warnings: got.warnings}
	if write != nil {
		h.letOldGo(r.Context(), t, cur.Bot.BotRef, got.who.Bot, write.prev)
		if out.Connected, ok = h.connect(w, r, t, out.HookURL, write.creds, nil); !ok {
			return
		}
	}
	api.WriteJSON(w, h.logger, http.StatusOK, out)
}

// newAgentFree refuses, as agentFree does, a new agent for a bot that has a
// bot in the channel already; the bot's own agent, or none sent, passes.
func (h *handler) newAgentFree(w http.ResponseWriter, r *http.Request, ch db.Channel, b db.Bot, agent *db.Agent) bool {
	if agent == nil || b.AgentID != nil && *b.AgentID == agent.ID {
		return true
	}
	return h.agentFree(w, r, ch, agent.ID)
}

// letOldGo tells the platform to stop posting for a bot's old platform
// user, once its change to another has committed: the old one stops
// posting to this hook whether or not the new one is pointed here. The
// same user, or one not known, is left as it is.
func (h *handler) letOldGo(ctx context.Context, t botTarget, old *string, now string, prev gateway.Credentials) {
	if old == nil || now == "" || *old == now {
		return
	}
	ctx, cancel := detached(ctx)
	defer cancel()
	h.disconnectWith(ctx, t, prev)
}

// newCredentials checks credentials sent to replace a bot's with the
// platform, as a new bot's are, and is the write that keeps them: with a
// new signing secret when one was sent, else the bot's own, read with the
// channel held.
func (h *handler) newCredentials(
	w http.ResponseWriter, r *http.Request, t botTarget, channel uuid.UUID, req botRequest,
) (checked, *secretWrite, bool) {
	if req.Credentials == nil {
		http.Error(w, "send credentials with a new signing_secret: the two are kept together", http.StatusBadRequest)
		return checked{}, nil, false
	}
	got, ok := h.credentials(w, r, t.provider, req.Credentials)
	if !ok {
		return checked{}, nil, false
	}
	write := &secretWrite{provider: t.provider, team: t.team, channel: channel, id: t.id, creds: got.creds, change: true}
	if req.SigningSecret != nil {
		secret, ok := h.signingSecret(w, req.SigningSecret)
		if !ok {
			return checked{}, nil, false
		}
		got.creds[gateway.KeySigning], write.signing = secret.value, true
	}
	return got, write, true
}

// dropBot deletes a bot added after the channel's first: the number deleted.
func (h *handler) dropBot(ctx context.Context, ch db.Channel, id uuid.UUID) (int64, error) {
	return h.store.DeleteAddedBot(ctx, db.DeleteAddedBotParams{ID: id, ChannelID: ch.ID, TeamID: ch.TeamID})
}

// removeBot removes a bot, then tells its platform to stop posting to it,
// with the credentials read before the row went. The channel's first bot
// carries the channel's id, its hook URL and secret path, so it goes only
// with the channel.
func (h *handler) removeBot(w http.ResponseWriter, r *http.Request) {
	ch, cur, ok := h.botInChannel(w, r)
	if !ok {
		return
	}
	if cur.Bot.ID == ch.ID {
		http.Error(w, cur.Bot.Name+" is the channel's first bot and carries its hook URL: change its agent instead, "+
			"or delete the channel", http.StatusConflict)
		return
	}
	t := botTarget{ch.Provider, ch.TeamID, cur.Bot.ID}
	creds, held := h.botCreds(r.Context(), t)
	n, err := h.dropBot(r.Context(), ch, cur.Bot.ID)
	switch {
	case err != nil:
		api.Fail(w, h.logger, api.Caller(r), "failed to remove the bot", err)
		return
	case n == 0:
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if held {
		ctx, cancel := detached(r.Context())
		defer cancel()
		h.disconnectWith(ctx, t, creds)
	}
	w.WriteHeader(http.StatusNoContent)
}

// leaving is a bot about to go, with the credentials to tell its platform.
type leaving struct {
	t     botTarget
	creds gateway.Credentials
}

// botsLeaving reads, before a channel goes, the credentials of each of its
// bots its platform can be told to stop posting to. Best effort: a bot
// added between this and the delete is not told, nor one whose credentials
// cannot be read (logged); its platform's posts are refused at the webhook.
func (h *handler) botsLeaving(ctx context.Context, ch db.Channel) []leaving {
	if _, can := h.providers.Connector(ch.Provider); !can {
		return nil
	}
	ids, err := h.store.ListChannelBotIDs(ctx, ch.ID)
	if err != nil {
		h.logger.WarnContext(ctx, "could not list a channel's bots to disconnect them", "channel_id", ch.ID, "error", err)
		return nil
	}
	var out []leaving
	for _, id := range ids {
		t := botTarget{ch.Provider, ch.TeamID, id}
		if creds, ok := h.botCreds(ctx, t); ok {
			out = append(out, leaving{t, creds})
		}
	}
	return out
}

// disconnectAll tells each platform to stop posting to bots gone, within
// one bound for them all, whether or not the caller still waits.
func (h *handler) disconnectAll(ctx context.Context, gone []leaving) {
	if len(gone) == 0 {
		return
	}
	ctx, cancel := detached(ctx)
	defer cancel()
	for _, b := range gone {
		h.disconnectWith(ctx, b.t, b.creds)
	}
}

// wordCheck is the rule a bot's word on a linked number keeps: at most one
// bot of the channel answers without a word, no two words one message could
// both hold, and on a number other channels link too, a word of its own.
// nil where the provider is not called by words. adding is whether a word
// left out means none (a new bot) rather than unchanged.
func (h *handler) wordCheck(provider string, word *string, adding bool) store.WordCheck {
	if !h.providers.CalledByWord(provider) || word == nil && !adding {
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

// botFailed answers a bot the database would not add or change; unchanged
// says what is left as it was when the secret store refused.
func (h *handler) botFailed(w http.ResponseWriter, u *auth.User, err error, unchanged string) {
	if api.AgentKeyRefused(w, err) {
		return
	}
	var shared *errWordShared
	var other *store.OtherAccountError
	var secret *secretStoreError
	switch {
	case errors.As(err, &secret):
		h.logger.Error("failed to keep a bot's secret", "subject", u.Subject, "error", secret.err)
		http.Error(w, "the secret store is unavailable; "+unchanged, http.StatusServiceUnavailable)
	case errors.As(err, &shared):
		http.Error(w, shared.Error(), http.StatusConflict)
	case errors.As(err, &other):
		http.Error(w, fmt.Sprintf("the token is for another workspace (%s), not this channel's (%s): connect it as its own channel",
			other.Bot, other.Channel), http.StatusUnprocessableEntity)
	case errors.Is(err, store.ErrBotTaken):
		http.Error(w, botTakenMessage, http.StatusConflict)
	case errors.Is(err, store.ErrProviderHasNoBots):
		http.Error(w, "this channel's provider has no bots", http.StatusBadRequest)
	case dbkeys.IsChannelAgentTaken(err):
		http.Error(w, agentTakenMessage, http.StatusConflict)
	case dbkeys.IsChannelWordTaken(err):
		http.Error(w, "another bot in this channel is already called by that word", http.StatusConflict)
	case errors.Is(err, pgx.ErrNoRows):
		http.Error(w, "not found", http.StatusNotFound)
	default:
		api.Fail(w, h.logger, u, "failed to save the bot", err)
	}
}

// viewBot is a bot as the API shows it.
func (h *handler) viewBot(ch db.Channel, b db.Bot, agentName string) botView {
	out := botView{
		ID: b.ID, ChannelID: b.ChannelID, TeamID: b.TeamID, Provider: ch.Provider, Name: b.Name, AgentName: agentName,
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

// botView is one bot of a channel, as the API shows it: an identity on the
// platform that speaks for one agent.
type botView struct {
	ID        uuid.UUID `json:"id"`
	ChannelID uuid.UUID `json:"channel_id"`
	TeamID    uuid.UUID `json:"team_id"`
	// Provider is its channel's: the platform it is a bot on.
	Provider  string    `json:"provider"`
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
	// MissingScopes is what its app lacks to say who is in the chats it was
	// asked of, only in the list and for those who may change the channel.
	MissingScopes []string `json:"missing_scopes,omitempty"`
}

// addedBot is a bot just added or changed: a generated signing secret, shown
// once, whether the platform was pointed at it, and what to know about the
// platform's account.
type addedBot struct {
	botView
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
