package channels

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/telegram"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// addedTelegramBot is a Telegram channel with a bot added after its first,
// whose secret is kept with token.
func addedTelegramBot(token string) (db.Channel, *fakeStore, *fakeSecrets, *db.Bot) {
	ch := channelOf("telegram")
	s, sec := &fakeStore{channels: []db.Channel{ch}}, newFakeSecrets()
	ref := "OldBot"
	mine := &db.Bot{
		ID: uuid.New(), TeamID: ch.TeamID, ChannelID: ch.ID, Name: "billing", AnswersIn: "everywhere",
		AgentID: anAgent(), BotRef: &ref, CreatedAt: time.Now(),
	}
	s.keep(mine)
	sec.put[gateway.BotSecretPath(ch.TeamID, mine.ID)] = telegramSecret(token)
	return ch, s, sec, mine
}

// A change whose new secret was written and that then does not commit puts
// the old secret back: the bot answers with the token its row names.
func TestAChangeThatDoesNotCommitPutsTheOldSecretBack(t *testing.T) {
	t.Parallel()

	ch, s, sec, mine := addedTelegramBot("old")
	s.commitErr = errors.New("connection reset")
	path := gateway.BotSecretPath(ch.TeamID, mine.ID)
	rec := botCall(t, knownBot(), s, sec, admin(ch), http.MethodPatch, botPath(ch, mine.ID), `{"credentials":{"bot_token":"`+botToken+`"}}`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("PATCH = %d %s, want 500", rec.Code, rec.Body)
	}
	if got := sec.put[path]; sec.writes != 2 || got[telegram.KeyBotToken] != "old" || got[gateway.KeySigning] != "oawh_keep" {
		t.Errorf("%d writes, secret %v; want the new written and the old put back", sec.writes, got)
	}
}

// A platform that will not be pointed at a changed bot leaves the change
// in, said so: the bot keeps its new credentials, and sending them again
// retries.
func TestAChangeThePlatformWillNotPointAtKeepsItsNewCredentials(t *testing.T) {
	t.Parallel()

	ch, s, sec, mine := addedTelegramBot("old")
	tg := knownBot()
	tg.methods = map[string]answer{
		"deleteWebhook": {status: http.StatusOK, body: `{"ok":true,"result":true}`},
		"setWebhook":    {status: http.StatusBadRequest, body: `{"ok":false,"description":"bad webhook"}`},
	}
	rec := botCall(t, tg, s, sec, admin(ch), http.MethodPatch, botPath(ch, mine.ID), `{"credentials":{"bot_token":"`+botToken+`"}}`)
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "keeps its new credentials") {
		t.Fatalf("PATCH = %d %s, want 502 saying the new credentials are kept", rec.Code, rec.Body)
	}
	got := sec.put[gateway.BotSecretPath(ch.TeamID, mine.ID)]
	if deref(s.bots[mine.ID].BotRef) != "OpenarityBot" || got[telegram.KeyBotToken] != botToken {
		t.Errorf("bot user %q, token %q; want the new bot's", deref(s.bots[mine.ID].BotRef), got[telegram.KeyBotToken])
	}
}

// A change sent no credentials changes what it names and nothing else, and
// asks no platform; a new signing secret sent with credentials replaces the
// kept one.
func TestAChangeChangesOnlyWhatIsSent(t *testing.T) {
	t.Parallel()

	ch, s, sec, mine := addedTelegramBot("old")
	before := *mine
	tg := knownBot()
	rec := botCall(t, tg, s, sec, admin(ch), http.MethodPatch, botPath(ch, mine.ID), `{"name":"ledger","answers_in":"direct"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
	}
	got := *s.bots[mine.ID]
	if got.Name != "ledger" || got.AnswersIn != "direct" || *got.AgentID != *before.AgentID ||
		got.TriggerWord != before.TriggerWord || deref(got.BotRef) != "OldBot" {
		t.Errorf("bot %+v; want only its name and where it answers changed", got)
	}
	if len(tg.methodsAsked()) != 0 || sec.writes != 0 {
		t.Errorf("asked %v, %d secret writes; want neither", tg.methodsAsked(), sec.writes)
	}

	body := `{"credentials":{"bot_token":"` + botToken + `"},"signing_secret":"oawh_new"}`
	tg = knownBot()
	tg.methods = map[string]answer{
		"deleteWebhook": {status: http.StatusOK, body: `{"ok":true,"result":true}`},
		"setWebhook":    {status: http.StatusOK, body: `{"ok":true,"result":true}`},
	}
	if rec := botCall(t, tg, s, sec, admin(ch), http.MethodPatch, botPath(ch, mine.ID), body); rec.Code != http.StatusOK {
		t.Fatalf("PATCH with a signing secret = %d %s", rec.Code, rec.Body)
	}
	if got := sec.put[gateway.BotSecretPath(ch.TeamID, mine.ID)][gateway.KeySigning]; got != "oawh_new" {
		t.Errorf("signing secret %q, want the one sent", got)
	}
}

// A bot changed to a user another bot on the platform is already is a
// conflict, and changes nothing.
func TestAChangeToATakenBotIsAConflict(t *testing.T) {
	t.Parallel()

	ch, s, sec, mine := addedTelegramBot("old")
	s.botErr = store.ErrBotTaken
	before := *mine
	tg := knownBot()
	rec := botCall(t, tg, s, sec, admin(ch), http.MethodPatch, botPath(ch, mine.ID), `{"credentials":{"bot_token":"`+botToken+`"}}`)
	if rec.Code != http.StatusConflict || *s.bots[mine.ID] != before || sec.writes != 0 {
		t.Errorf("PATCH = %d %s, %d writes; want 409 and nothing changed", rec.Code, rec.Body, sec.writes)
	}
	if m := tg.methodsAsked(); len(m) != 1 || m[0] != "getMe" {
		t.Errorf("asked Telegram %v, want getMe alone", m)
	}
}

// A bot id that is not one is refused on every route that names one.
func TestABotIDThatIsNotOneIsRefused(t *testing.T) {
	t.Parallel()

	ch := channelOf("telegram")
	s := &fakeStore{channels: []db.Channel{ch}}
	for _, method := range []string{http.MethodGet, http.MethodPatch, http.MethodDelete} {
		rec := botCall(t, knownBot(), s, newFakeSecrets(), admin(ch), method, botsPath(ch)+"/not-a-uuid", `{"name":"x"}`)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s, want 400", method, rec.Code, rec.Body)
		}
	}
}

// A channel's list row says how many bots it has and the agents of its
// first three.
func TestAChannelsListSaysItsBots(t *testing.T) {
	t.Parallel()

	ch := channelOf("telegram")
	s := &fakeStore{channels: []db.Channel{ch}}
	s.bot(ch.ID).Name = "triage"
	for _, n := range []string{"billing", "ops", "legal"} {
		s.keep(&db.Bot{ID: uuid.New(), TeamID: ch.TeamID, ChannelID: ch.ID, Name: n, CreatedAt: time.Now()})
	}
	rec := botCall(t, knownBot(), s, newFakeSecrets(), admin(ch), http.MethodGet, "/teams/"+ch.TeamID.String()+"/channels", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	var page struct {
		Items []listedChannel `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || len(page.Items) != 1 {
		t.Fatalf("decode %s: %v", rec.Body, err)
	}
	if got := page.Items[0]; got.BotCount != 4 || len(got.BotAgents) != 3 {
		t.Errorf("bot_count %d, bot_agents %v; want 4 and the first three", got.BotCount, got.BotAgents)
	}
}

// A channel whose delete fails keeps every bot connected: nothing is told
// before the row goes.
func TestAChannelWhoseDeleteFailsLetsNoBotGo(t *testing.T) {
	t.Parallel()

	ch, s, sec, _ := addedTelegramBot("7000000001:AAown_token")
	storedBot(sec, ch)
	s.deleteErr = errors.New("connection reset")
	tg := &telegramAPI{status: http.StatusOK, body: `{"ok":true,"result":true}`}
	if rec := deleteChannel(t, tg, s, sec, ch); rec.Code != http.StatusInternalServerError || len(tg.methodsAsked()) != 0 {
		t.Errorf("DELETE = %d, asked %v; want 500 and Telegram untold", rec.Code, tg.methodsAsked())
	}
}

// A caller who hangs up once a bot or a channel is gone still has its
// platform told, every bot of it.
func TestAHangUpAfterADeleteStillLetsTheBotsGo(t *testing.T) {
	t.Parallel()

	ok := &telegramAPI{status: http.StatusOK, body: `{"ok":true,"result":true}`}
	ch, s, sec, mine := addedTelegramBot("7000000001:AAown_token")
	ctx, cancel := context.WithCancel(t.Context())
	s.onDelete = cancel
	if rec := botCallIn(ctx, t, ok, s, sec, admin(ch), http.MethodDelete, botPath(ch, mine.ID), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE bot = %d %s", rec.Code, rec.Body)
	}
	if m := ok.methodsAsked(); len(m) != 1 || m[0] != "deleteWebhook" {
		t.Errorf("after a hang-up, asked Telegram %v; want deleteWebhook", m)
	}

	ch, s, sec, _ = addedTelegramBot("7000000001:AAown_token")
	storedBot(sec, ch)
	ctx, cancel = context.WithCancel(t.Context())
	s.onDelete = cancel
	ok = &telegramAPI{status: http.StatusOK, body: `{"ok":true,"result":true}`}
	if rec := botCallIn(ctx, t, ok, s, sec, admin(ch), http.MethodDelete, channelPath(ch.TeamID, ch.ID), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE channel = %d %s", rec.Code, rec.Body)
	}
	if m := ok.methodsAsked(); len(m) != 2 {
		t.Errorf("after a hang-up, asked Telegram %v; want deleteWebhook for both bots", m)
	}
}

// A caller who hangs up while a new channel's secret is written, which
// fails, still has the channel taken away.
func TestAHangUpWhileAChannelsSecretFailsTakesItAway(t *testing.T) {
	t.Parallel()

	team := uuid.New()
	s, sec := &fakeStore{}, newFakeSecrets()
	ctx, cancel := context.WithCancel(t.Context())
	sec.onPut, sec.putErr = cancel, errors.New("sealed")
	body := `{"provider":"telegram","name":"ops","agent_id":"` + anAgent().String() + `","credentials":{"bot_token":"` + botToken + `"}}`
	rec := botCallIn(ctx, t, knownBot(), s, sec, memberOf(team, "admin"), http.MethodPost, "/teams/"+team.String()+"/channels", body)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("POST = %d %s, want 503", rec.Code, rec.Body)
	}
	if len(s.deleteCtx) != 1 || s.deleteCtx[0] != nil {
		t.Errorf("deletes %v; want one, its context not cancelled", s.deleteCtx)
	}
}

// A secret store that never answers holds a bot's add, and its channel, for
// no longer than secretWriteTimeout: then it is the store unavailable, and
// nothing is added.
func TestASecretStoreThatHangsAddsNoBotInTime(t *testing.T) {
	t.Parallel()

	ch := channelOf("telegram")
	s, sec := &fakeStore{channels: []db.Channel{ch}}, newFakeSecrets()
	sec.hang = true
	started := time.Now()
	rec := botCall(t, knownBot(), s, sec, admin(ch), http.MethodPost, botsPath(ch), tgBody(*anAgent(), ""))
	if took := time.Since(started); rec.Code != http.StatusServiceUnavailable || took > secretWriteTimeout+2*time.Second {
		t.Errorf("POST = %d %s after %s; want 503 within %s", rec.Code, rec.Body, took, secretWriteTimeout)
	}
	if len(s.added) != 0 {
		t.Errorf("added %v, want nothing", s.added)
	}
}
