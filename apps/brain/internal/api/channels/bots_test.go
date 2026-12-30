package channels

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/custom"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/slack"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/telegram"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/whatsapp"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// --- the fake store's bots ---

// GetAgent is any agent of the team of the fake's first channel, named after
// its id, unless the fake marks it foreign.
func (f *fakeStore) GetAgent(_ context.Context, id uuid.UUID) (db.Agent, error) {
	if f.foreign[id] {
		return db.Agent{ID: id, TeamID: uuid.New(), Name: "elsewhere"}, nil
	}
	if len(f.channels) == 0 {
		return db.Agent{}, pgx.ErrNoRows
	}
	return db.Agent{ID: id, TeamID: f.channels[0].TeamID, Name: "agent-" + id.String()[:4]}, nil
}

// botsOf is a channel's bots, oldest first, its own one included.
func (f *fakeStore) botsOf(channel uuid.UUID) []*db.Bot {
	f.bot(channel)
	var out []*db.Bot
	for _, b := range f.bots {
		if b.ChannelID == channel {
			out = append(out, b)
		}
	}
	slices.SortFunc(out, func(a, b *db.Bot) int {
		if a.ID == channel {
			return -1
		}
		if b.ID == channel {
			return 1
		}
		return a.CreatedAt.Compare(b.CreatedAt)
	})
	return out
}

// hold is what the store does for a bot added or changed with the channel
// held, as far as the API needs it: the error a test set (f.botErr, which
// the store's own tests decide), else the word check run on the channel's
// other bots and the sharers a test set, else nothing.
func (f *fakeStore) hold(channel, team, except uuid.UUID, check store.WordCheck) error {
	if f.onHold != nil {
		f.onHold()
	}
	var ch *db.Channel
	for i := range f.channels {
		if f.channels[i].ID == channel && f.channels[i].TeamID == team {
			ch = &f.channels[i]
		}
	}
	switch {
	case ch == nil:
		return pgx.ErrNoRows
	case f.botErr != nil:
		return f.botErr
	case check == nil:
		return nil
	}
	var siblings []db.Bot
	for _, b := range f.botsOf(channel) {
		if b.ID != except {
			siblings = append(siblings, *b)
		}
	}
	return check(siblings, f.botSharers)
}

// commit runs the guard's After, then fails as f.commitErr says: a commit
// that fails after After did its work, onCommitFail running first.
func (f *fakeStore) commit(g store.BotGuard, b db.Bot) error {
	if g.After != nil {
		if err := g.After(b); err != nil {
			return err
		}
	}
	if f.commitErr != nil && f.onCommitFail != nil {
		f.onCommitFail()
	}
	return f.commitErr
}

// HoldChannelForBots runs fn: the fake holds nothing, and counts the holds.
func (f *fakeStore) HoldChannelForBots(ctx context.Context, _ uuid.UUID, fn func(context.Context) error) error {
	f.holds++
	return fn(ctx)
}

func (f *fakeStore) AgentHasBotHere(_ context.Context, arg db.AgentHasBotHereParams) (bool, error) {
	for _, b := range f.botsOf(arg.ChannelID) {
		if b.AgentID != nil && *b.AgentID == arg.AgentID {
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeStore) AddBot(_ context.Context, arg db.CreateAddedBotParams, g store.BotGuard) (db.Bot, error) {
	f.botAccounts = append(f.botAccounts, g.Account)
	if err := f.hold(arg.ChannelID, arg.TeamID, uuid.Nil, g.Check); err != nil {
		return db.Bot{}, err
	}
	b := &db.Bot{
		ID: uuid.New(), TeamID: arg.TeamID, ChannelID: arg.ChannelID, AgentID: arg.AgentID, Name: arg.Name,
		BotRef: arg.BotRef, AnswersIn: "everywhere", CreatedAt: time.Now(),
	}
	if arg.AnswersIn != nil {
		b.AnswersIn = *arg.AnswersIn
	}
	if arg.TriggerWord != nil && *arg.TriggerWord != "" {
		b.TriggerWord = arg.TriggerWord
	}
	if err := f.commit(g, *b); err != nil {
		return db.Bot{}, err
	}
	f.keep(b)
	f.added = append(f.added, arg)
	return *b, nil
}

func (f *fakeStore) ChangeBot(_ context.Context, channel uuid.UUID, arg db.UpdateBotParams, g store.BotGuard) (db.Bot, error) {
	f.botAccounts = append(f.botAccounts, g.Account)
	if err := f.hold(channel, arg.TeamID, arg.ID, g.Check); err != nil {
		return db.Bot{}, err
	}
	cur, ok := f.bots[arg.ID]
	if !ok || cur.ChannelID != channel {
		return db.Bot{}, pgx.ErrNoRows
	}
	b := *cur
	if arg.AgentID != nil {
		b.AgentID = arg.AgentID
	}
	if arg.Name != nil {
		b.Name = *arg.Name
	}
	if arg.BotRef != nil {
		b.BotRef = arg.BotRef
	}
	if arg.AnswersIn != nil {
		b.AnswersIn = *arg.AnswersIn
	}
	if arg.TriggerWord != nil {
		b.TriggerWord = arg.TriggerWord
		if *arg.TriggerWord == "" {
			b.TriggerWord = nil
		}
	}
	if err := f.commit(g, b); err != nil {
		return db.Bot{}, err
	}
	*cur = b
	return b, nil
}

func (f *fakeStore) ListChannelBots(_ context.Context, arg db.ListChannelBotsParams) ([]db.ListChannelBotsRow, error) {
	var out []db.ListChannelBotsRow
	for _, b := range f.botsOf(arg.ChannelID) {
		if b.TeamID == arg.TeamID {
			out = append(out, db.ListChannelBotsRow{Bot: *b, AgentName: "agent", MissingScopes: f.missingScopes})
		}
	}
	return out[:min(len(out), int(arg.PageSize))], nil
}

func (f *fakeStore) GetChannelBot(_ context.Context, arg db.GetChannelBotParams) (db.GetChannelBotRow, error) {
	f.bot(arg.ChannelID)
	b, ok := f.bots[arg.ID]
	if !ok || b.ChannelID != arg.ChannelID || b.TeamID != arg.TeamID {
		return db.GetChannelBotRow{}, pgx.ErrNoRows
	}
	return db.GetChannelBotRow{Bot: *b, AgentName: "agent"}, nil
}

// deleting notes a delete's context, then runs onDelete.
func (f *fakeStore) deleting(ctx context.Context) {
	f.deleteCtx = append(f.deleteCtx, ctx.Err())
	if f.onDelete != nil {
		f.onDelete()
	}
}

func (f *fakeStore) DeleteAddedBot(ctx context.Context, arg db.DeleteAddedBotParams) (int64, error) {
	f.deleting(ctx)
	if f.deleteErr != nil {
		return 0, f.deleteErr
	}
	b, ok := f.bots[arg.ID]
	if !ok || b.ID == b.ChannelID || b.ChannelID != arg.ChannelID || b.TeamID != arg.TeamID {
		return 0, nil
	}
	delete(f.bots, arg.ID)
	f.removed = append(f.removed, arg.ID)
	return 1, nil
}

func (f *fakeStore) ListChannelBotIDs(_ context.Context, channel uuid.UUID) ([]uuid.UUID, error) {
	var out []uuid.UUID
	for _, b := range f.botsOf(channel) {
		out = append(out, b.ID)
	}
	return out, nil
}

// --- helpers ---

func botsPath(ch db.Channel) string { return channelPath(ch.TeamID, ch.ID) + "/bots" }

func botPath(ch db.Channel, bot uuid.UUID) string { return botsPath(ch) + "/" + bot.String() }

func allPlatforms() Providers {
	return providers{"custom": custom.New(), "telegram": telegram.New(), "slack": slack.New(), "whatsapp": whatsapp.New()}
}

// botCall calls the API as an admin of the channel's team, with the platform
// answering as api does.
func botCall(
	t *testing.T, platform *telegramAPI, s *fakeStore, sec *fakeSecrets, u *auth.User, method, path, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	return botCallIn(t.Context(), t, platform, s, sec, u, method, path, body)
}

// botCallTimed is botCall with the secret store given only wait.
func botCallTimed(
	t *testing.T, wait time.Duration, platform *telegramAPI, s *fakeStore, sec *fakeSecrets, u *auth.User,
	method, path, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	return serveBots(t.Context(), t, func(h *handler) { h.secretTimeout = wait }, platform, s, sec, u, method, path, body)
}

// botCallIn is botCall with the request's context, which a test cancels to
// hang up part way.
func botCallIn(
	ctx context.Context, t *testing.T, platform *telegramAPI, s *fakeStore, sec *fakeSecrets, u *auth.User,
	method, path, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	return serveBots(ctx, t, nil, platform, s, sec, u, method, path, body)
}

// serveBots serves one request, the handler set as set says when given.
func serveBots(
	ctx context.Context, t *testing.T, set func(*handler), platform *telegramAPI, s *fakeStore, sec *fakeSecrets,
	u *auth.User, method, path, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	a := &fakeAuthz{allowed: true}
	h := newHandler(discardLogger(), s, a, sec, allPlatforms(), "https://hooks.example.com", publicOnly, platform.client(), s, pairingOf(s), nil)
	if set != nil {
		set(h)
	}
	h.routes().Register(mux, api.NewGuard(channelRoutes(t), a, liveTeams{}, discardLogger()))
	req := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
	if u != nil {
		req = req.WithContext(auth.WithUser(req.Context(), u))
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func admin(ch db.Channel) *auth.User { return memberOf(ch.TeamID, "admin") }

func channelOf(provider string) db.Channel {
	return db.Channel{ID: uuid.New(), TeamID: uuid.New(), Provider: provider, Name: provider + "-main", NotifyStrangers: true}
}

func decodeBot(t *testing.T, rec *httptest.ResponseRecorder) addedBot {
	t.Helper()
	var b addedBot
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		t.Fatalf("decode %s: %v", rec.Body, err)
	}
	return b
}

// --- tests ---

// A second Telegram bot is a bot of its own: its own id, hook URL and secret
// path, Telegram asked about its token once and pointed at its hook, and its
// name, left out, its agent's.
func TestASecondTelegramBotHasItsOwnHookAndSecret(t *testing.T) {
	t.Parallel()

	ch := channelOf("telegram")
	tg, s, sec := knownBot(), &fakeStore{channels: []db.Channel{ch}}, newFakeSecrets()
	agent := uuid.New()
	rec := botCall(t, tg, s, sec, admin(ch), http.MethodPost, botsPath(ch),
		`{"agent_id":"`+agent.String()+`","credentials":{"bot_token":"`+botToken+`"}}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	got := decodeBot(t, rec)
	if got.ID == ch.ID || got.First || got.ChannelID != ch.ID || got.AgentID != agent || got.Name != "agent-"+agent.String()[:4] {
		t.Errorf("bot = %+v, want a bot of its own for the agent, named after it", got)
	}
	if got.BotRef == nil || *got.BotRef != "OpenarityBot" {
		t.Errorf("bot_ref = %v, want the username getMe gave", got.BotRef)
	}
	if got.Provider != "telegram" {
		t.Errorf("provider = %q, want its channel's", got.Provider)
	}
	if want := "https://hooks.example.com/hooks/telegram/" + got.ID.String(); got.HookURL != want {
		t.Errorf("hook URL = %q, want %q", got.HookURL, want)
	}
	if m := tg.methodsAsked(); !slices.Equal(m, []string{"getMe", "setWebhook"}) {
		t.Fatalf("asked Telegram %v, want getMe then setWebhook", m)
	}
	if !strings.Contains(tg.bodies[1], got.HookURL) || !got.Connected || got.SigningSecret == "" {
		t.Errorf("setWebhook %s; bot %+v: want the bot's own hook, connected, its secret shown once", tg.bodies[1], got)
	}
	path := gateway.BotSecretPath(ch.TeamID, got.ID)
	if sec.writes != 1 || sec.put[path][telegram.KeyBotToken] != botToken || sec.put[path][gateway.KeySigning] != got.SigningSecret {
		t.Errorf("%d writes, stored %v at %s: want the bot's own path, in one write", sec.writes, sec.put[path], path)
	}
	if strings.Contains(rec.Body.String(), botToken) {
		t.Error("the response shows the bot token")
	}
}

// A Slack token's workspace goes to the store, which holds the channel's
// account; the store refusing it (another workspace) is a 422 naming both,
// and nothing is written: no row, no secret.
func TestASlackTokenForAnotherWorkspaceAddsNothing(t *testing.T) {
	t.Parallel()

	ch := channelOf("slack")
	s, sec := &fakeStore{channels: []db.Channel{ch}}, newFakeSecrets()
	s.botErr = &store.OtherAccountError{Channel: "T0OTHER99", Bot: "T061EG9R6"}
	rec := botCall(t, knownSlackBot(), s, sec, admin(ch), http.MethodPost, botsPath(ch),
		`{"agent_id":"`+uuid.NewString()+`","signing_secret":"s3cret","credentials":{"bot_token":"xoxb-1-2-abc"}}`)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "T061EG9R6") ||
		!strings.Contains(rec.Body.String(), "T0OTHER99") {
		t.Fatalf("POST = %d %s, want 422 naming both workspaces", rec.Code, rec.Body)
	}
	if len(s.added) != 0 || sec.writes != 0 {
		t.Errorf("%d bots added, %d secret writes: want none", len(s.added), sec.writes)
	}
	if !slices.Equal(s.botAccounts, []string{"T061EG9R6"}) {
		t.Errorf("the store was given accounts %q, want the token's workspace", s.botAccounts)
	}
}

// A Slack bot is added with the workspace auth.test named, for the store to
// hold against its channel's, and nothing points Slack at it: the person
// pastes its Request URL.
func TestASlackBotInTheChannelsWorkspaceIsAdded(t *testing.T) {
	t.Parallel()

	ch := channelOf("slack")
	sl, s, sec := knownSlackBot(), &fakeStore{channels: []db.Channel{ch}}, newFakeSecrets()
	rec := botCall(t, sl, s, sec, admin(ch), http.MethodPost, botsPath(ch),
		`{"agent_id":"`+uuid.NewString()+`","name":"Billing","signing_secret":"s3cret","credentials":{"bot_token":"xoxb-1-2-abc"}}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	got := decodeBot(t, rec)
	if got.Name != "Billing" || got.Connected || got.SigningSecret != "" || *got.BotRef != "U0BOT1234" {
		t.Errorf("bot = %+v, want Billing, not connected, the secret never shown, its user", got)
	}
	if !slices.Equal(s.botAccounts, []string{"T061EG9R6"}) {
		t.Errorf("the store was given accounts %q, want the workspace auth.test named", s.botAccounts)
	}
	if stored := sec.put[gateway.BotSecretPath(ch.TeamID, got.ID)]; stored[slack.KeyTeamID] != "" {
		t.Errorf("stored %v: the workspace is not a secret", stored)
	}
}

// One bot per agent per channel, and one word per bot: either taken is a
// conflict, and nothing is written.
func TestAnAgentOrAWordAlreadyHereIsAConflict(t *testing.T) {
	t.Parallel()

	t.Run("agent", func(t *testing.T) {
		t.Parallel()
		ch := channelOf("telegram")
		agent := uuid.New()
		s := &fakeStore{channels: []db.Channel{ch}}
		s.bot(ch.ID).AgentID = &agent
		sec := newFakeSecrets()
		rec := botCall(t, knownBot(), s, sec, admin(ch), http.MethodPost, botsPath(ch),
			`{"agent_id":"`+agent.String()+`","credentials":{"bot_token":"`+botToken+`"}}`)
		if rec.Code != http.StatusConflict || len(s.added) != 0 || sec.writes != 0 {
			t.Errorf("POST = %d %s, %d added, %d writes; want 409 and nothing", rec.Code, rec.Body, len(s.added), sec.writes)
		}
	})
	t.Run("a second wordless WhatsApp bot", func(t *testing.T) {
		t.Parallel()
		ch := channelOf("whatsapp")
		s := &fakeStore{channels: []db.Channel{ch}}
		rec := botCall(t, knownBot(), s, newFakeSecrets(), admin(ch), http.MethodPost, botsPath(ch),
			`{"agent_id":"`+uuid.NewString()+`"}`)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "without a word") || len(s.added) != 0 {
			t.Errorf("POST = %d %s; want 409, the wordless one named", rec.Code, rec.Body)
		}
	})
	t.Run("a word one message could share", func(t *testing.T) {
		t.Parallel()
		ch := channelOf("whatsapp")
		s := &fakeStore{channels: []db.Channel{ch}}
		s.bot(ch.ID).TriggerWord = new("@bill")
		rec := botCall(t, knownBot(), s, newFakeSecrets(), admin(ch), http.MethodPost, botsPath(ch),
			`{"agent_id":"`+uuid.NewString()+`","trigger_word":"@Bill"}`)
		if rec.Code != http.StatusConflict || len(s.added) != 0 {
			t.Errorf("POST = %d %s; want 409", rec.Code, rec.Body)
		}
	})
	t.Run("a word of its own", func(t *testing.T) {
		t.Parallel()
		ch := channelOf("whatsapp")
		s := &fakeStore{channels: []db.Channel{ch}}
		rec := botCall(t, knownBot(), s, newFakeSecrets(), admin(ch), http.MethodPost, botsPath(ch),
			`{"agent_id":"`+uuid.NewString()+`","trigger_word":"@bill"}`)
		if rec.Code != http.StatusCreated || len(s.added) != 1 {
			t.Errorf("POST = %d %s; want 201", rec.Code, rec.Body)
		}
	})
}

// The first bot carries the channel's id: it goes only with the channel.
// Another is removed after Telegram is told to stop posting to it.
func TestOnlyABotOfItsOwnIsRemoved(t *testing.T) {
	t.Parallel()

	ch := channelOf("telegram")
	tg := &telegramAPI{status: http.StatusOK, body: `{"ok":true,"result":true}`}
	s, sec := &fakeStore{channels: []db.Channel{ch}}, newFakeSecrets()
	own := &db.Bot{ID: uuid.New(), TeamID: ch.TeamID, ChannelID: ch.ID, Name: "billing", AnswersIn: "everywhere", CreatedAt: time.Now()}
	s.keep(own)
	sec.put[gateway.BotSecretPath(ch.TeamID, own.ID)] = map[string]string{
		gateway.KeySigning: "oawh_x", telegram.KeyBotToken: "7000000001:AAown_token", telegram.KeyBotID: "1", telegram.KeyBotUsername: "B",
	}

	rec := botCall(t, tg, s, sec, admin(ch), http.MethodDelete, botPath(ch, ch.ID), "")
	if rec.Code != http.StatusConflict || len(tg.methodsAsked()) != 0 {
		t.Fatalf("DELETE first = %d %s, asked %v; want 409 and Telegram untold", rec.Code, rec.Body, tg.methodsAsked())
	}
	rec = botCall(t, tg, s, sec, admin(ch), http.MethodDelete, botPath(ch, own.ID), "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE = %d %s", rec.Code, rec.Body)
	}
	if m := tg.methodsAsked(); len(m) != 1 || m[0] != "deleteWebhook" || !strings.Contains(tg.asked[0].URL.Path, "7000000001:AAown_token") {
		t.Errorf("asked Telegram %v, want deleteWebhook with the bot's own token", m)
	}
	if !slices.Equal(s.removed, []uuid.UUID{own.ID}) {
		t.Errorf("removed %v, want the bot", s.removed)
	}
}

// Deleting a channel lets every one of its bots go, not only the first.
func TestDeletingAChannelLetsEveryBotGo(t *testing.T) {
	t.Parallel()

	ch := tgChannel(uuid.New())
	tg := &telegramAPI{status: http.StatusOK, body: `{"ok":true,"result":true}`}
	s, sec := &fakeStore{channels: []db.Channel{ch}}, newFakeSecrets()
	storedBot(sec, ch)
	own := &db.Bot{ID: uuid.New(), TeamID: ch.TeamID, ChannelID: ch.ID, Name: "billing", CreatedAt: time.Now()}
	s.keep(own)
	sec.put[gateway.BotSecretPath(ch.TeamID, own.ID)] = map[string]string{
		gateway.KeySigning: "oawh_y", telegram.KeyBotToken: "7000000001:AAown_token", telegram.KeyBotID: "1", telegram.KeyBotUsername: "B",
	}

	if rec := deleteChannel(t, tg, s, sec, ch); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE = %d %s", rec.Code, rec.Body)
	}
	if m := tg.methodsAsked(); len(m) != 2 || !strings.Contains(tg.asked[1].URL.Path, "7000000001:AAown_token") {
		t.Errorf("asked Telegram %v, want deleteWebhook for both bots", m)
	}
}

// New credentials are checked as a new bot's are and replace the old in one
// write, the signing secret kept; a token Telegram refuses leaves the old.
func TestNewCredentialsReplaceTheOldOnlyOnceChecked(t *testing.T) {
	t.Parallel()

	ch := channelOf("telegram")
	s, sec := &fakeStore{channels: []db.Channel{ch}}, newFakeSecrets()
	path := gateway.BotSecretPath(ch.TeamID, ch.ID)
	sec.put[path] = telegramSecret("old-token")
	body := `{"credentials":{"bot_token":"` + botToken + `"}}`

	refused := &telegramAPI{status: http.StatusUnauthorized, body: `{"ok":false}`}
	if rec := botCall(t, refused, s, sec, admin(ch), http.MethodPatch, botPath(ch, ch.ID), body); rec.Code != http.StatusBadRequest {
		t.Fatalf("PATCH with a refused token = %d %s, want 400", rec.Code, rec.Body)
	}
	if sec.put[path][telegram.KeyBotToken] != "old-token" || sec.writes != 0 {
		t.Fatalf("stored %v after a refused token, want the old", sec.put[path])
	}

	tg := knownBot()
	rec := botCall(t, tg, s, sec, admin(ch), http.MethodPatch, botPath(ch, ch.ID), body)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
	}
	if sec.writes != 1 || sec.put[path][telegram.KeyBotToken] != botToken || sec.put[path][gateway.KeySigning] != "oawh_keep" {
		t.Errorf("%d writes, stored %v: want the new token beside the kept secret, in one write", sec.writes, sec.put[path])
	}
	if m := tg.methodsAsked(); !slices.Equal(m, []string{"getMe", "setWebhook"}) || !strings.Contains(tg.bodies[1], "oawh_keep") {
		t.Errorf("asked Telegram %v, want getMe then setWebhook with the kept secret", m)
	}
}

// A bot of another channel, or of a channel of another team, is not found
// by any of GET, PATCH and DELETE.
func TestABotOfAnotherChannelIsNotFound(t *testing.T) {
	t.Parallel()

	ch, other, theirs := channelOf("telegram"), channelOf("telegram"), channelOf("telegram")
	other.TeamID = ch.TeamID
	s := &fakeStore{channels: []db.Channel{ch, other, theirs}}
	s.bot(other.ID)
	s.bot(theirs.ID)
	for _, m := range []string{http.MethodGet, http.MethodPatch, http.MethodDelete} {
		rec := botCall(t, knownBot(), s, newFakeSecrets(), admin(ch), m, botPath(ch, other.ID), `{"name":"x"}`)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s another channel's bot = %d %s, want 404", m, rec.Code, rec.Body)
		}
	}
	// Another team's channel, named under this team.
	inMine := channelPath(ch.TeamID, theirs.ID) + "/bots"
	one := inMine + "/" + theirs.ID.String()
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, inMine},
		{http.MethodPost, inMine},
		{http.MethodGet, one},
		{http.MethodPatch, one},
		{http.MethodDelete, one},
	} {
		rec := botCall(t, knownBot(), s, newFakeSecrets(), admin(ch), c.method, c.path, tgBody(uuid.New(), ""))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s of another team's channel = %d %s, want 404", c.method, c.path, rec.Code, rec.Body)
		}
	}
	if len(s.added) != 0 || len(s.removed) != 0 || s.bots[theirs.ID].Name != theirs.Name {
		t.Errorf("added %v, removed %v, their bot %+v: want nothing changed", s.added, s.removed, *s.bots[theirs.ID])
	}
}

// Custom and dashboard channels have no bots: asked for one, 400.
func TestAChannelWithNoBotsTakesNone(t *testing.T) {
	t.Parallel()

	for _, p := range []string{"custom", "dashboard"} {
		ch := channelOf(p)
		s := &fakeStore{channels: []db.Channel{ch}}
		for _, m := range []string{http.MethodGet, http.MethodPost} {
			rec := botCall(t, knownBot(), s, newFakeSecrets(), admin(ch), m, botsPath(ch), `{"agent_id":"`+uuid.NewString()+`"}`)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "the agent comes with each message") ||
				len(s.added) != 0 {
				t.Errorf("%s: %s = %d %s, want 400 saying where the agent comes from", p, m, rec.Code, rec.Body)
			}
		}
	}
}

// A bot speaks for an agent of the channel's own team, and must name one.
func TestABotNamesAnAgentOfItsTeam(t *testing.T) {
	t.Parallel()

	ch := channelOf("telegram")
	foreign := uuid.New()
	s := &fakeStore{channels: []db.Channel{ch}, foreign: map[uuid.UUID]bool{foreign: true}}
	for _, body := range []string{
		`{"credentials":{"bot_token":"` + botToken + `"}}`,
		`{"agent_id":"` + foreign.String() + `","credentials":{"bot_token":"` + botToken + `"}}`,
	} {
		tg := knownBot()
		rec := botCall(t, tg, s, newFakeSecrets(), admin(ch), http.MethodPost, botsPath(ch), body)
		if rec.Code != http.StatusBadRequest || len(s.added) != 0 || len(tg.methodsAsked()) != 0 {
			t.Errorf("POST %s = %d %s, asked %v; want 400 before Telegram is asked", body, rec.Code, rec.Body, tg.methodsAsked())
		}
	}
}

// What a bot's app lacks is told to those who can change the channel, and to
// nobody else.
func TestWhatABotsAppLacksIsToldToWhoCanFixIt(t *testing.T) {
	t.Parallel()

	ch := channelOf("slack")
	s := &fakeStore{channels: []db.Channel{ch}, missingScopes: []string{"groups:read", "users:read"}}
	s.bot(ch.ID)
	for _, may := range []bool{true, false} {
		mux, a := http.NewServeMux(), &fakeAuthz{allowed: may}
		New(discardLogger(), s, a, newFakeSecrets(), allPlatforms(), "https://hooks.example.com", publicOnly, offline(t), s, pairingOf(s), nil).
			Register(mux, api.NewGuard(channelRoutes(t), a, liveTeams{}, discardLogger()))
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, botsPath(ch), http.NoBody)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req.WithContext(auth.WithUser(req.Context(), memberOf(ch.TeamID, "member"))))
		if told := strings.Contains(rec.Body.String(), `"missing_scopes":["groups:read","users:read"]`); rec.Code != http.StatusOK || told != may || strings.Contains(rec.Body.String(), "missing_scopes") != may {
			t.Errorf("may change it %t: GET = %d %s", may, rec.Code, rec.Body)
		}
	}
}

// Any member reads a channel's bots; only channel:write adds one.
func TestAddingABotNeedsChannelWrite(t *testing.T) {
	t.Parallel()

	ch := channelOf("telegram")
	s := &fakeStore{channels: []db.Channel{ch}}
	mux := http.NewServeMux()
	a := &fakeAuthz{allowed: false}
	New(discardLogger(), s, a, newFakeSecrets(), allPlatforms(), "https://hooks.example.com", publicOnly, offline(t), s, pairingOf(s), nil).
		Register(mux, api.NewGuard(channelRoutes(t), a, liveTeams{}, discardLogger()))
	do := func(method, body string) int {
		req := httptest.NewRequestWithContext(t.Context(), method, botsPath(ch), strings.NewReader(body))
		req = req.WithContext(auth.WithUser(req.Context(), memberOf(ch.TeamID, "member")))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec.Code
	}
	if got := do(http.MethodGet, ""); got != http.StatusOK {
		t.Errorf("GET as a member = %d, want 200", got)
	}
	if got := do(http.MethodPost, `{"agent_id":"`+uuid.NewString()+`"}`); got != http.StatusForbidden || len(s.added) != 0 {
		t.Errorf("POST as a member = %d, want 403", got)
	}
}

// Connecting a Slack channel keeps the workspace its first bot is in, and
// that bot's own user, as adding a bot does.
func TestConnectingAChannelKeepsWhoItsFirstBotIs(t *testing.T) {
	t.Parallel()

	s, sec := &fakeStore{}, newFakeSecrets()
	rec := connect(t, knownSlackBot(), withSlack(), s, sec,
		`{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"slack","name":"acme","signing_secret":"s3cret","credentials":{"bot_token":"xoxb-1-2-abc"}}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	if len(s.created) != 1 || s.created[0].AccountRef == nil || *s.created[0].AccountRef != "T061EG9R6" {
		t.Errorf("channel made with account %v, want the workspace auth.test named", s.created)
	}
	if b := s.createdBots[0]; b == nil || b.BotRef == nil || *b.BotRef != "U0BOT1234" {
		t.Errorf("first bot made as %+v, want its own user", b)
	}
}

// telegramSecret is a Telegram bot's secret as connecting it keeps it: every
// key, completed from getMe, with token.
func telegramSecret(token string) map[string]string {
	return map[string]string{
		gateway.KeySigning: "oawh_keep", telegram.KeyBotToken: token,
		telegram.KeyBotID: "7000000001", telegram.KeyBotUsername: "old_bot",
	}
}
