package channels

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/telegram"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func tgBody(agent uuid.UUID, extra string) string {
	return `{"agent_id":"` + agent.String() + `","credentials":{"bot_token":"` + botToken + `"}` + extra + `}`
}

// A request refused for what it says is refused before the platform is
// asked anything, and adds nothing.
func TestARefusedBotAsksThePlatformNothing(t *testing.T) {
	t.Parallel()

	taken := uuid.New()
	for name, c := range map[string]struct {
		provider, body string
		want           int
	}{
		"an empty name":            {"telegram", tgBody(uuid.New(), `,"name":"  "`), http.StatusBadRequest},
		"an unknown answers_in":    {"telegram", tgBody(uuid.New(), `,"answers_in":"nowhere"`), http.StatusBadRequest},
		"a word on telegram":       {"telegram", tgBody(uuid.New(), `,"trigger_word":"@bill"`), http.StatusBadRequest},
		"slack with no secret":     {"slack", `{"agent_id":"` + uuid.NewString() + `","credentials":{"bot_token":"xoxb-1"}}`, http.StatusBadRequest},
		"an unknown credential":    {"telegram", `{"agent_id":"` + uuid.NewString() + `","credentials":{"bot_token":"x","extra":"y"}}`, http.StatusBadRequest},
		"credentials on whatsapp":  {"whatsapp", `{"agent_id":"` + uuid.NewString() + `","trigger_word":"@b","credentials":{"bot_token":"x"}}`, http.StatusBadRequest},
		"an agent with a bot here": {"telegram", tgBody(taken, ""), http.StatusConflict},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ch := channelOf(c.provider)
			s, sec, tg := &fakeStore{channels: []db.Channel{ch}}, newFakeSecrets(), knownBot()
			s.bot(ch.ID).AgentID = &taken
			rec := botCall(t, tg, s, sec, admin(ch), http.MethodPost, botsPath(ch), c.body)
			if rec.Code != c.want || len(tg.methodsAsked()) != 0 || len(s.added) != 0 || sec.writes != 0 {
				t.Errorf("POST = %d %s, asked %v, %d added: want %d with nothing asked or written",
					rec.Code, rec.Body, tg.methodsAsked(), len(s.added), c.want)
			}
		})
	}
}

// A token the platform refuses, or a platform out of reach, adds nothing.
func TestAPlatformThatRefusesTheTokenAddsNothing(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		tg   *telegramAPI
		want int
	}{
		"refused":      {&telegramAPI{status: http.StatusUnauthorized, body: `{"ok":false}`}, http.StatusBadRequest},
		"out of reach": {&telegramAPI{err: errors.New("dial tcp: i/o timeout")}, http.StatusBadGateway},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ch := channelOf("telegram")
			s, sec := &fakeStore{channels: []db.Channel{ch}}, newFakeSecrets()
			rec := botCall(t, c.tg, s, sec, admin(ch), http.MethodPost, botsPath(ch), tgBody(uuid.New(), ""))
			if rec.Code != c.want || len(s.added) != 0 || sec.writes != 0 || strings.Contains(rec.Body.String(), botToken) {
				t.Errorf("POST = %d %s, %d added: want %d, nothing added, no token shown", rec.Code, rec.Body, len(s.added), c.want)
			}
		})
	}
}

// The secret store refusing a new bot's secret adds no bot, and the platform
// is never pointed at it.
func TestASecretStoreThatRefusesAddsNoBot(t *testing.T) {
	t.Parallel()

	ch := channelOf("telegram")
	tg, s, sec := knownBot(), &fakeStore{channels: []db.Channel{ch}}, newFakeSecrets()
	sec.putErr = errors.New("sealed")
	rec := botCall(t, tg, s, sec, admin(ch), http.MethodPost, botsPath(ch), tgBody(uuid.New(), ""))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "not added") {
		t.Fatalf("POST = %d %s, want 503 saying nothing was added", rec.Code, rec.Body)
	}
	if len(s.added) != 0 || len(s.botsOf(ch.ID)) != 1 {
		t.Errorf("%d added, %d bots: want none added", len(s.added), len(s.botsOf(ch.ID)))
	}
	if m := tg.methodsAsked(); len(m) != 1 || m[0] != "getMe" {
		t.Errorf("asked Telegram %v, want getMe alone", m)
	}
}

// A platform that will not post to a new bot takes it away again.
func TestABotThePlatformWillNotPointAtIsTakenAway(t *testing.T) {
	t.Parallel()

	ch := channelOf("telegram")
	tg := knownBot()
	tg.methods = map[string]answer{"setWebhook": {status: http.StatusBadRequest, body: `{"ok":false,"description":"bad webhook"}`}}
	s, sec := &fakeStore{channels: []db.Channel{ch}}, newFakeSecrets()
	rec := botCall(t, tg, s, sec, admin(ch), http.MethodPost, botsPath(ch), tgBody(uuid.New(), ""))
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "nothing was made") {
		t.Fatalf("POST = %d %s, want 502 saying nothing was made", rec.Code, rec.Body)
	}
	if len(s.added) != 1 || len(s.removed) != 1 || len(s.botsOf(ch.ID)) != 1 {
		t.Errorf("added %d, removed %d, %d bots left: want the bot made and taken away", len(s.added), len(s.removed), len(s.botsOf(ch.ID)))
	}
}

// A bot whose user another bot on the platform is already is a conflict.
func TestABotConnectedElsewhereIsAConflict(t *testing.T) {
	t.Parallel()

	ch := channelOf("telegram")
	s := &fakeStore{channels: []db.Channel{ch}, botErr: store.ErrBotTaken}
	rec := botCall(t, knownBot(), s, newFakeSecrets(), admin(ch), http.MethodPost, botsPath(ch), tgBody(uuid.New(), ""))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "connected already") {
		t.Errorf("POST = %d %s, want 409", rec.Code, rec.Body)
	}
	if len(s.added) != 0 || len(s.botsOf(ch.ID)) != 1 {
		t.Errorf("added %v, %d bots; want nothing added", s.added, len(s.botsOf(ch.ID)))
	}
}

// On a number other channels share, a word must be a bot's own: none at
// all, or one a sharer's could share, is a conflict.
func TestOnASharedNumberABotNeedsAWordOfItsOwn(t *testing.T) {
	t.Parallel()

	// A word a sharer's bot could share, and no word at all.
	for _, body := range []string{`{"agent_id":"%s","trigger_word":"@bill"}`, `{"agent_id":"%s"}`} {
		ch := channelOf("whatsapp")
		s := &fakeStore{channels: []db.Channel{ch}}
		s.bot(ch.ID).TriggerWord = new("@x1")
		s.botSharers = []db.ListWhatsAppSharersRow{{ChannelID: uuid.New(), Name: "sales", TriggerWord: new("@Bill")}}
		rec := botCall(t, knownBot(), s, newFakeSecrets(), admin(ch), http.MethodPost, botsPath(ch),
			strings.Replace(body, "%s", uuid.NewString(), 1))
		if rec.Code != http.StatusConflict || len(s.added) != 0 {
			t.Errorf("%s: POST = %d %s, want 409", body, rec.Code, rec.Body)
		}
	}
}

// What PATCH refuses changes nothing: a signing secret with no credentials,
// an empty body, an agent with a bot here, another workspace, a secret store
// that refuses.
func TestARefusedChangeChangesNothing(t *testing.T) {
	t.Parallel()

	taken := uuid.New()
	for name, c := range map[string]struct {
		body   string
		botErr error
		putErr error
		want   int
	}{
		"a secret with no credentials": {`{"signing_secret":"x"}`, nil, nil, http.StatusBadRequest},
		"nothing to change":            {`{}`, nil, nil, http.StatusBadRequest},
		"an agent with a bot here":     {`{"agent_id":"` + taken.String() + `"}`, nil, nil, http.StatusConflict},
		"another workspace": {
			`{"credentials":{"bot_token":"` + botToken + `"}}`,
			&store.OtherAccountError{Channel: "T1", Bot: "T2"}, nil, http.StatusUnprocessableEntity,
		},
		"a secret store that refuses": {
			`{"credentials":{"bot_token":"` + botToken + `"}}`, nil, errors.New("sealed"),
			http.StatusServiceUnavailable,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ch := channelOf("telegram")
			s, sec := &fakeStore{channels: []db.Channel{ch}, botErr: c.botErr}, newFakeSecrets()
			mine := &db.Bot{
				ID: uuid.New(), TeamID: ch.TeamID, ChannelID: ch.ID, Name: "billing", AnswersIn: "everywhere",
				AgentID: anAgent(), CreatedAt: time.Now(),
			}
			s.keep(mine)
			s.bot(ch.ID).AgentID = &taken
			path := gateway.BotSecretPath(ch.TeamID, mine.ID)
			sec.put[path] = telegramSecret("old")
			sec.putErr = c.putErr
			before := *mine
			rec := botCall(t, knownBot(), s, sec, admin(ch), http.MethodPatch, botPath(ch, mine.ID), c.body)
			if rec.Code != c.want {
				t.Fatalf("PATCH = %d %s, want %d", rec.Code, rec.Body, c.want)
			}
			if *s.bots[mine.ID] != before || sec.put[path][telegram.KeyBotToken] != "old" {
				t.Errorf("after a refusal the bot is %+v and its token %q; want both as they were", *s.bots[mine.ID], sec.put[path][telegram.KeyBotToken])
			}
		})
	}
}

// A word sent as "" takes a bot's word away.
func TestAnEmptyWordTakesItAway(t *testing.T) {
	t.Parallel()

	ch := channelOf("whatsapp")
	s := &fakeStore{channels: []db.Channel{ch}}
	s.bot(ch.ID).TriggerWord = new("@help")
	mine := &db.Bot{
		ID: uuid.New(), TeamID: ch.TeamID, ChannelID: ch.ID, Name: "billing", AnswersIn: "everywhere",
		TriggerWord: new("@bill"), CreatedAt: time.Now(),
	}
	s.keep(mine)
	rec := botCall(t, knownBot(), s, newFakeSecrets(), admin(ch), http.MethodPatch, botPath(ch, mine.ID), `{"trigger_word":""}`)
	if rec.Code != http.StatusOK || s.bots[mine.ID].TriggerWord != nil {
		t.Errorf("PATCH = %d %s, word %v; want it taken away", rec.Code, rec.Body, s.bots[mine.ID].TriggerWord)
	}
}

// A token for another Telegram bot lets the old bot go as soon as the change
// is in, before the new one is pointed here, so a retry after a failed
// setWebhook never leaves the old posting; the same bot's new token does
// not.
func TestAnotherBotsTokenLetsTheOldOneGo(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		ref  string
		want []string
	}{
		"another bot":  {"OldBot", []string{"getMe", "deleteWebhook", "setWebhook"}},
		"the same bot": {"OpenarityBot", []string{"getMe", "setWebhook"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ch := channelOf("telegram")
			s, sec := &fakeStore{channels: []db.Channel{ch}}, newFakeSecrets()
			b := s.bot(ch.ID)
			b.BotRef = &c.ref
			sec.put[gateway.BotSecretPath(ch.TeamID, ch.ID)] = map[string]string{
				gateway.KeySigning: "oawh_keep", telegram.KeyBotToken: "7000000001:AAold_token",
				telegram.KeyBotID: "7000000001", telegram.KeyBotUsername: c.ref,
			}
			tg := knownBot()
			tg.methods = map[string]answer{
				"deleteWebhook": {status: http.StatusOK, body: `{"ok":true,"result":true}`},
				"setWebhook":    {status: http.StatusOK, body: `{"ok":true,"result":true}`},
			}
			rec := botCall(t, tg, s, sec, admin(ch), http.MethodPatch, botPath(ch, ch.ID), `{"credentials":{"bot_token":"`+botToken+`"}}`)
			if rec.Code != http.StatusOK {
				t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
			}
			got := tg.methodsAsked()
			if strings.Join(got, ",") != strings.Join(c.want, ",") {
				t.Fatalf("asked Telegram %v, want %v", got, c.want)
			}
			if len(got) == 3 && !strings.Contains(tg.asked[1].URL.Path, "AAold_token") {
				t.Errorf("deleteWebhook went out with %s, want the old token", tg.asked[1].URL.Path)
			}
		})
	}
}

// A bot that is not there is not found; a Slack bot goes with no word to
// its platform, which has no webhook to unset; the first bot's refusal says
// what to do instead.
func TestRemovingABotThatIsNotThereOrIsSlacks(t *testing.T) {
	t.Parallel()

	ch := channelOf("telegram")
	tg := &telegramAPI{status: http.StatusOK, body: `{"ok":true,"result":true}`}
	s := &fakeStore{channels: []db.Channel{ch}}
	if rec := botCall(t, tg, s, newFakeSecrets(), admin(ch), http.MethodDelete, botPath(ch, uuid.New()), ""); rec.Code != http.StatusNotFound {
		t.Errorf("DELETE an unknown bot = %d, want 404", rec.Code)
	}
	rec := botCall(t, tg, s, newFakeSecrets(), admin(ch), http.MethodDelete, botPath(ch, ch.ID), "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "change its agent instead") {
		t.Errorf("DELETE the first bot = %d %s, want 409 saying what to do", rec.Code, rec.Body)
	}
	if s.bots[ch.ID] == nil || len(s.removed) != 0 || len(tg.methodsAsked()) != 0 {
		t.Errorf("first bot %v, removed %v, asked %v; want it kept and Telegram untold", s.bots[ch.ID], s.removed, tg.methodsAsked())
	}

	sl := channelOf("slack")
	ss := &fakeStore{channels: []db.Channel{sl}}
	mine := &db.Bot{ID: uuid.New(), TeamID: sl.TeamID, ChannelID: sl.ID, Name: "billing", CreatedAt: time.Now()}
	ss.keep(mine)
	slackAPI := knownSlackBot()
	if rec := botCall(t, slackAPI, ss, newFakeSecrets(), admin(sl), http.MethodDelete, botPath(sl, mine.ID), ""); rec.Code != http.StatusNoContent ||
		len(slackAPI.methodsAsked()) != 0 {
		t.Errorf("DELETE a Slack bot = %d, asked %v; want 204 and Slack untold", rec.Code, slackAPI.methodsAsked())
	}
}

// A channel's bots are listed a page at a time; a cursor that is not one is
// refused; a bot's view shows no secret.
func TestABotsListPagesAndShowsNoSecret(t *testing.T) {
	t.Parallel()

	ch := channelOf("telegram")
	s, sec := &fakeStore{channels: []db.Channel{ch}}, newFakeSecrets()
	billing := uuid.New()
	s.keep(&db.Bot{ID: billing, TeamID: ch.TeamID, ChannelID: ch.ID, Name: "billing", CreatedAt: time.Now()})
	sec.put[gateway.BotSecretPath(ch.TeamID, ch.ID)] = map[string]string{telegram.KeyBotToken: botToken}
	rec := botCall(t, knownBot(), s, sec, admin(ch), http.MethodGet, botsPath(ch)+"?limit=1", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"next_cursor"`) || strings.Contains(rec.Body.String(), botToken) {
		t.Errorf("GET ?limit=1 = %d %s, want a page with a cursor and no token", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"provider":"telegram"`) {
		t.Errorf("GET %s, want each bot's provider its channel's", rec.Body)
	}
	if rec := botCall(t, knownBot(), s, sec, admin(ch), http.MethodGet, botPath(ch, billing), ""); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"provider":"telegram"`) {
		t.Errorf("GET one bot = %d %s, want its provider its channel's", rec.Code, rec.Body)
	}
	if rec := botCall(t, knownBot(), s, sec, admin(ch), http.MethodGet, botsPath(ch)+"?cursor=nope", ""); rec.Code != http.StatusBadRequest {
		t.Errorf("GET with a bad cursor = %d, want 400", rec.Code)
	}
	if rec := botCall(t, knownBot(), s, sec, admin(ch), http.MethodGet, botsPath(ch)+"/not-a-uuid", ""); rec.Code != http.StatusBadRequest {
		t.Errorf("GET a bad bot id = %d, want 400", rec.Code)
	}
}

// A listed channel with no bots says so with an empty list, never null.
func TestAChannelWithNoBotsListsAnEmptyList(t *testing.T) {
	t.Parallel()

	ch := channelOf("custom")
	s := &fakeStore{channels: []db.Channel{ch}}
	rec := botCall(t, knownBot(), s, newFakeSecrets(), admin(ch), http.MethodGet, "/teams/"+ch.TeamID.String()+"/channels", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"bot_count":0,"bot_agents":[]`) {
		t.Errorf("GET /channels = %d %s, want bot_count 0 and bot_agents []", rec.Code, rec.Body)
	}
}

// A member reads bots and changes none.
func TestAMemberChangesNoBot(t *testing.T) {
	t.Parallel()

	ch := channelOf("telegram")
	s := &fakeStore{channels: []db.Channel{ch}}
	mux := http.NewServeMux()
	a := &fakeAuthz{allowed: false}
	register(t, mux, s, a)
	for _, m := range []string{http.MethodPatch, http.MethodDelete} {
		if got := do(t, mux, memberOf(ch.TeamID, "member"), m, botPath(ch, ch.ID), `{"name":"x"}`); got != http.StatusForbidden {
			t.Errorf("%s as a member = %d, want 403", m, got)
		}
	}
	if got := do(t, mux, memberOf(ch.TeamID, "member"), http.MethodGet, botPath(ch, ch.ID), ""); got != http.StatusOK {
		t.Errorf("GET as a member = %d, want 200", got)
	}
}

// The channel's own word, changed through PATCH /channels, keeps clear of
// its other bots' words, as a bot's does.
func TestAChannelsWordKeepsClearOfItsOtherBots(t *testing.T) {
	t.Parallel()

	teamID, ch, s := waTeam(t)
	s.keep(&db.Bot{ID: uuid.New(), TeamID: teamID, ChannelID: ch.ID, Name: "billing", TriggerWord: new("@bill"), CreatedAt: time.Now()})
	code, body := patchWord(t, s, teamID, ch.ID, `{"trigger_word":"@Bill"}`)
	if code != http.StatusConflict || !strings.Contains(body, "billing") {
		t.Errorf("PATCH = %d %s, want 409 naming the other bot", code, body)
	}
}

// register mounts the channels API on mux, guarded by a.
func register(t *testing.T, mux *http.ServeMux, s *fakeStore, a *fakeAuthz) {
	t.Helper()
	New(discardLogger(), s, a, newFakeSecrets(), allPlatforms(), "https://hooks.example.com", publicOnly, offline(t), s, pairingOf(s), nil).
		Register(mux, api.NewGuard(channelRoutes(t), a, liveTeams{}, discardLogger()))
}

// do sends one request as u and is its status.
func do(t *testing.T, mux *http.ServeMux, u *auth.User, method, path, body string) int {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	req = req.WithContext(auth.WithUser(req.Context(), u))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec.Code
}

func anAgent() *uuid.UUID {
	id := uuid.New()
	return &id
}

// A bot whose delete fails is still the platform's: it is told nothing, so
// its hook keeps working for the bot that is still there.
func TestABotWhoseDeleteFailsIsNotLetGo(t *testing.T) {
	t.Parallel()

	ch := channelOf("telegram")
	tg := &telegramAPI{status: http.StatusOK, body: `{"ok":true,"result":true}`}
	s, sec := &fakeStore{channels: []db.Channel{ch}, deleteErr: errors.New("connection reset")}, newFakeSecrets()
	mine := &db.Bot{ID: uuid.New(), TeamID: ch.TeamID, ChannelID: ch.ID, Name: "billing", CreatedAt: time.Now()}
	s.keep(mine)
	sec.put[gateway.BotSecretPath(ch.TeamID, mine.ID)] = map[string]string{
		gateway.KeySigning: "oawh_x", telegram.KeyBotToken: "7000000001:AAown_token", telegram.KeyBotID: "1", telegram.KeyBotUsername: "B",
	}
	rec := botCall(t, tg, s, sec, admin(ch), http.MethodDelete, botPath(ch, mine.ID), "")
	if rec.Code != http.StatusInternalServerError || len(tg.methodsAsked()) != 0 {
		t.Errorf("DELETE = %d, asked %v; want 500 and Telegram untold", rec.Code, tg.methodsAsked())
	}
}
