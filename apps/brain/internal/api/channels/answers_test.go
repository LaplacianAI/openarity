package channels

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/custom"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/telegram"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/whatsapp"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func answersProviders() Providers {
	return providers{"custom": custom.New(), "telegram": telegram.New(), "whatsapp": whatsapp.New()}
}

func decodeChannel(t *testing.T, body []byte) channel {
	t.Helper()
	var c channel
	if err := json.Unmarshal(body, &c); err != nil {
		t.Fatalf("not a channel: %v\n%s", err, body)
	}
	return c
}

// A number that is a person's own is made to answer in groups alone, and to
// tell strangers nothing, at the moment it is connected.
func TestAChannelIsMadeWithWhereItAnswersAndItsNotices(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	s := &pairStore{fakeStore: &fakeStore{}}
	rec := callWith(t, answersProviders(), "", s, newFakeSecrets(), &fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
		http.MethodPost, "/teams/"+teamID.String()+"/channels",
		`{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"whatsapp","name":"mine","answers_in":"groups","notify_strangers":false}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	arg, bot := s.created[0], s.createdBots[0]
	if bot == nil || bot.AnswersIn == nil || *bot.AnswersIn != "groups" || !arg.NotifyStrangers.Valid || arg.NotifyStrangers.Bool {
		t.Fatalf("created %+v with bot %+v; want groups, notices off", arg, bot)
	}
	if c := decodeChannel(t, rec.Body.Bytes()); c.AnswersIn != "groups" || c.NotifyStrangers {
		t.Errorf("the channel = %+v; want it to say groups, notices off", c)
	}
}

// Left out, a channel answers everywhere and tells strangers, as before.
func TestAChannelMadeWithoutThemAnswersEverywhere(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	s := &pairStore{fakeStore: &fakeStore{}}
	rec := callWith(t, answersProviders(), "", s, newFakeSecrets(), &fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
		http.MethodPost, "/teams/"+teamID.String()+"/channels", `{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"whatsapp","name":"bot"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	if arg, bot := s.created[0], s.createdBots[0]; bot == nil || bot.AnswersIn != nil || arg.NotifyStrangers.Valid {
		t.Errorf("created %+v with bot %+v; want both left to the defaults", arg, bot)
	}
	if c := decodeChannel(t, rec.Body.Bytes()); c.AnswersIn != "everywhere" || !c.NotifyStrangers {
		t.Errorf("the channel = %+v; want everywhere, notices on", c)
	}
}

// Refused before anything is made, and before the provider is asked: a
// Telegram bot's token is never checked for a request that cannot stand.
func TestAChannelAskedWrongIsRefusedBeforeTheProviderIsAsked(t *testing.T) {
	t.Parallel()

	for name, body := range map[string]string{
		"a place it cannot answer":     `{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"telegram","name":"x","credentials":{"bot_token":"1:a"},"answers_in":"nowhere"}`,
		"notices it cannot send":       `{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"custom","name":"x","notify_strangers":true}`,
		"a place that is not a string": `{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"whatsapp","name":"x","answers_in":3}`,
	} {
		teamID := uuid.New()
		s := &pairStore{fakeStore: &fakeStore{}}
		rec := callWith(t, answersProviders(), "", s, newFakeSecrets(), &fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
			http.MethodPost, "/teams/"+teamID.String()+"/channels", body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: POST = %d %s, want 400", name, rec.Code, rec.Body)
		}
		if len(s.created) != 0 {
			t.Errorf("%s: a channel was made", name)
		}
	}
}

func TestWhereAChannelAnswersCanBeChanged(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	ch := db.Channel{ID: uuid.New(), TeamID: teamID, Provider: "whatsapp", Name: "mine"}
	s := &pairStore{fakeStore: &fakeStore{channels: []db.Channel{ch}}}
	rec := callWith(t, answersProviders(), "", s, newFakeSecrets(), &fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
		http.MethodPatch, channelPath(teamID, ch.ID), `{"answers_in":"direct"}`)
	if rec.Code != http.StatusOK || decodeChannel(t, rec.Body.Bytes()).AnswersIn != "direct" {
		t.Fatalf("PATCH = %d %s, want direct", rec.Code, rec.Body)
	}

	rec = callWith(t, answersProviders(), "", s, newFakeSecrets(), &fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
		http.MethodPatch, channelPath(teamID, ch.ID), `{"answers_in":"Groups"}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "everywhere") {
		t.Errorf("PATCH Groups = %d %q, want 400 naming the places", rec.Code, rec.Body)
	}
	if got := s.bot(ch.ID).AnswersIn; got != "direct" {
		t.Errorf("a refused change left %q, want direct", got)
	}
}

// A number that is someone's own is made with the word that calls it, sent
// trimmed; a channel that cannot be called by one says so.
func TestAWhatsAppChannelIsMadeWithItsTriggerWord(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	s := &pairStore{fakeStore: &fakeStore{}}
	rec := callWith(t, answersProviders(), "", s, newFakeSecrets(), &fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
		http.MethodPost, "/teams/"+teamID.String()+"/channels",
		`{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"whatsapp","name":"mine","trigger_word":"  @Fduv "}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	if bot := s.createdBots[0]; bot == nil || bot.TriggerWord == nil || *bot.TriggerWord != "@Fduv" {
		t.Fatalf("created with %+v; want @Fduv, trimmed", bot)
	}
	c := decodeChannel(t, rec.Body.Bytes())
	if !c.CanTriggerWord || c.TriggerWord == nil || *c.TriggerWord != "@Fduv" {
		t.Errorf("the channel = %+v; want it called by @Fduv", c)
	}

	rec = callWith(t, answersProviders(), "", s, newFakeSecrets(), &fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
		http.MethodPost, "/teams/"+teamID.String()+"/channels", `{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"custom","name":"hook"}`)
	if c := decodeChannel(t, rec.Body.Bytes()); c.CanTriggerWord || c.TriggerWord != nil {
		t.Errorf("a custom channel = %+v; want no word, and none offered", c)
	}
	if got := s.createdBots[1]; got != nil {
		t.Errorf("a custom channel was made with bot %+v; want none", got)
	}
}

// A word for a channel that is not called by one, or a word nobody could
// type as one, is refused before anything is made or the provider is asked.
func TestATriggerWordAskedWrongIsRefused(t *testing.T) {
	t.Parallel()

	for name, body := range map[string]string{
		"for telegram":       `{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"telegram","name":"x","credentials":{"bot_token":"1:a"},"trigger_word":"@bot"}`,
		"for custom":         `{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"custom","name":"x","trigger_word":"@bot"}`,
		"two words":          `{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"whatsapp","name":"x","trigger_word":"hey bot"}`,
		"no letter or digit": `{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"whatsapp","name":"x","trigger_word":"@@"}`,
		"too long":           `{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"whatsapp","name":"x","trigger_word":"` + strings.Repeat("a", 33) + `"}`,
	} {
		teamID := uuid.New()
		s := &pairStore{fakeStore: &fakeStore{}}
		rec := callWith(t, answersProviders(), "", s, newFakeSecrets(), &fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
			http.MethodPost, "/teams/"+teamID.String()+"/channels", body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "trigger_word") {
			t.Errorf("%s: POST = %d %q, want 400 naming trigger_word", name, rec.Code, rec.Body)
		}
		if len(s.created) != 0 {
			t.Errorf("%s: a channel was made", name)
		}
	}
}

func TestATriggerWordCanBeChangedAndTakenAway(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	ch := db.Channel{ID: uuid.New(), TeamID: teamID, Provider: "whatsapp", Name: "mine"}
	s := &pairStore{fakeStore: &fakeStore{channels: []db.Channel{ch}}}
	patch := func(body string) channel {
		t.Helper()
		rec := callWith(t, answersProviders(), "", s, newFakeSecrets(), &fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
			http.MethodPatch, channelPath(teamID, ch.ID), body)
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH %s = %d %s", body, rec.Code, rec.Body)
		}
		return decodeChannel(t, rec.Body.Bytes())
	}
	if c := patch(`{"trigger_word":"@Fduv"}`); c.TriggerWord == nil || *c.TriggerWord != "@Fduv" {
		t.Fatalf("after setting it, %v; want @Fduv", c.TriggerWord)
	}
	if c := patch(`{"answers_in":"groups"}`); c.TriggerWord == nil || *c.TriggerWord != "@Fduv" {
		t.Fatalf("a change of something else left %v; want the word kept", c.TriggerWord)
	}
	if c := patch(`{"trigger_word":""}`); c.TriggerWord != nil {
		t.Fatalf("after taking it away, %v; want none", c.TriggerWord)
	}

	rec := callWith(t, answersProviders(), "", s, newFakeSecrets(), &fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
		http.MethodPatch, channelPath(teamID, ch.ID), `{"trigger_word":"two words"}`)
	if rec.Code != http.StatusBadRequest || s.bot(ch.ID).TriggerWord != nil {
		t.Errorf("a refused word = %d, left %v; want 400 and nothing changed", rec.Code, s.bot(ch.ID).TriggerWord)
	}
}

// A custom channel has no bot and answers everything it is sent: answers_in
// is refused on it, made or changed, and nothing is written.
func TestACustomChannelTakesNoAnswersIn(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	s := &pairStore{fakeStore: &fakeStore{}}
	rec := callWith(t, answersProviders(), "", s, newFakeSecrets(), &fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
		http.MethodPost, "/teams/"+teamID.String()+"/channels",
		`{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"custom","name":"orders","answers_in":"direct"}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "answers everything") {
		t.Errorf("POST custom with answers_in = %d %q, want 400 saying it answers everything", rec.Code, rec.Body)
	}
	if len(s.created) != 0 {
		t.Errorf("a refused channel was made: %+v", s.created)
	}

	ch := db.Channel{ID: uuid.New(), TeamID: teamID, Provider: "custom", Name: "orders"}
	s = &pairStore{fakeStore: &fakeStore{channels: []db.Channel{ch}}}
	rec = callWith(t, answersProviders(), "", s, newFakeSecrets(), &fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
		http.MethodPatch, channelPath(teamID, ch.ID), `{"answers_in":"groups"}`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("PATCH custom with answers_in = %d %q, want 400", rec.Code, rec.Body)
	}
	if len(s.updates) != 0 {
		t.Errorf("a refused change was written: %+v", s.updates)
	}
}

// A listed channel of a provider with bots and no bot is a fault the list
// says; a custom channel, which has none, and one with its bot are not.
func TestAChannelListedWithoutItsBotIsSaid(t *testing.T) {
	t.Parallel()

	bot, broken, custom := uuid.New(), uuid.New(), uuid.New()
	everywhere := "everywhere"
	rows := []db.ListChannelsByTeamRow{
		{Channel: db.Channel{ID: bot, Provider: "telegram"}, BotID: &bot, BotAnswersIn: &everywhere},
		{Channel: db.Channel{ID: broken, Provider: "telegram"}},
		{Channel: db.Channel{ID: custom, Provider: "custom"}},
	}
	if got := botless(rows, 3); len(got) != 1 || got[0] != broken {
		t.Errorf("botless = %v, want only %s", got, broken)
	}
	// Read past a page of one, the broken row is the next page's to say.
	if got := botless(rows, 1); len(got) != 0 {
		t.Errorf("botless of a page of one = %v, want none: the broken row is on the next page", got)
	}
}

// Every channel names the agent that answers it: a channel's bot is made
// speaking for it, a custom channel takes it as its default; none, or one
// of another team, is refused and nothing is made.
func TestAChannelIsMadeNamingTheAgentThatAnswersIt(t *testing.T) {
	t.Parallel()

	agent := uuid.MustParse("6f1c2c2e-1111-4a5b-9c3d-0123456789ab")
	teamID := uuid.New()
	post := func(s *pairStore, body string) *httptest.ResponseRecorder {
		return callWith(t, answersProviders(), "", s, newFakeSecrets(), &fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
			http.MethodPost, "/teams/"+teamID.String()+"/channels", body)
	}

	t.Run("a bot speaks for it", func(t *testing.T) {
		t.Parallel()
		s := &pairStore{fakeStore: &fakeStore{}}
		rec := post(s, `{"agent_id":"`+agent.String()+`","provider":"whatsapp","name":"bot"}`)
		if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"agent_id":"`+agent.String()+`"`) {
			t.Fatalf("POST = %d %s; want it made, saying its agent", rec.Code, rec.Body)
		}
		if b := s.createdBots[0]; b == nil || b.AgentID == nil || *b.AgentID != agent || s.created[0].DefaultAgentID != nil {
			t.Errorf("made bot %+v, channel %+v; want the bot speaking for %s", b, s.created[0], agent)
		}
	})

	t.Run("a custom channel's default", func(t *testing.T) {
		t.Parallel()
		s := &pairStore{fakeStore: &fakeStore{}}
		rec := post(s, `{"agent_id":"`+agent.String()+`","provider":"custom","name":"hook"}`)
		if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"agent_id":"`+agent.String()+`"`) {
			t.Fatalf("POST = %d %s; want it made, saying its agent", rec.Code, rec.Body)
		}
		if got := s.created[0].DefaultAgentID; got == nil || *got != agent {
			t.Errorf("default agent %v, want %s", got, agent)
		}
	})

	t.Run("none", func(t *testing.T) {
		t.Parallel()
		s := &pairStore{fakeStore: &fakeStore{}}
		rec := post(s, `{"provider":"custom","name":"hook"}`)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "agent_id is required") || len(s.created) != 0 {
			t.Errorf("POST = %d %q, made %d; want 400 and nothing made", rec.Code, rec.Body, len(s.created))
		}
	})

	t.Run("of another team", func(t *testing.T) {
		t.Parallel()
		s := &pairStore{fakeStore: &fakeStore{}}
		s.fakeStore.err = &pgconn.PgError{Code: "23503", ConstraintName: "bots_agent_fkey"}
		rec := post(s, `{"agent_id":"`+agent.String()+`","provider":"whatsapp","name":"bot"}`)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "not an agent of this team") {
			t.Errorf("POST = %d %q; want 400 naming it", rec.Code, rec.Body)
		}
	})
}
