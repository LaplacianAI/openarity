package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/slack"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/telegram"
	gwa "github.com/LaplacianAI/openarity/apps/brain/internal/gateway/whatsapp"
)

// botSecrets is each bot's credentials, by its own path.
type botSecrets map[string]map[string]string

func (s botSecrets) Get(_ context.Context, path, key string) (string, error) {
	v, ok := s[path][key]
	if !ok {
		return "", fmt.Errorf("no %s at %s", key, path)
	}
	return v, nil
}

// platform answers what it is asked, keeping each request.
type platform struct {
	mu     sync.Mutex
	status int
	body   string
	err    error
	asked  []gateway.OutboundRequest
	during func()
}

func (p *platform) Post(ctx context.Context, _ uuid.UUID, req gateway.OutboundRequest) error {
	p.mu.Lock()
	p.asked = append(p.asked, req)
	during := p.during
	p.mu.Unlock()
	if during != nil {
		during()
	}
	switch {
	case p.err != nil:
		return p.err
	case p.status > 299 && req.Refused != nil:
		return req.Refused(p.status, []byte(p.body))
	case p.status > 299:
		return fmt.Errorf("answered %d", p.status)
	case req.Accepted != nil:
		return req.Accepted(p.status, []byte(p.body))
	}
	return ctx.Err()
}

// newThreadWorld is a handWorld whose conversation has not begun: a channel
// of provider with Scout's bot and Ledger's, and a person let in, whose
// messages arrive as the platform sends them.
type newThreadWorld struct {
	*handWorld
	provider string
	platform *platform
	hooks    http.Handler
	runs     *started
}

const slackPerson, telegramPerson, whatsAppPerson = "U0PRIYA01", "555", "919876543210@s.whatsapp.net"

func newNewThreadWorld(t *testing.T, provider string) *newThreadWorld {
	t.Helper()
	w := &newThreadWorld{
		handWorld: newHandWorld(t, "group", false), provider: provider,
		platform: &platform{status: http.StatusOK}, runs: &started{},
	}
	w.exec(t, `DELETE FROM session_bots`)
	w.exec(t, `DELETE FROM runs`)
	w.exec(t, `DELETE FROM sessions`)
	w.exec(t, `UPDATE channels SET provider = $2 WHERE id = $1`, w.channel.ID, provider)
	person := map[string]string{"slack": slackPerson, "telegram": telegramPerson, gwa.Name: whatsAppPerson}[provider]
	w.exec(t, `INSERT INTO channel_senders (channel_id, sender_ref, user_id) VALUES ($1, $2, $3)`, w.channel.ID, person, w.user)
	w.exec(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member') ON CONFLICT DO NOTHING`, w.team, w.user)
	secrets := botSecrets{}
	for _, b := range []struct {
		id         uuid.UUID
		name, ref  string
		telegramID string
	}{{w.scoutBot, "scout", "U0SCOUT01", "101"}, {w.bot, "ledger", "U0LEDGER1", "102"}} {
		creds := map[string]string{gateway.KeySigning: "sign-" + b.name, slack.KeyBotToken: "token-" + b.name}
		switch provider {
		case "slack":
			creds[slack.KeyBotUserID], creds[slack.KeyTeamID] = b.ref, "T1"
			w.exec(t, `UPDATE bots SET bot_ref = $2 WHERE id = $1`, b.id, b.ref)
		case "telegram":
			creds[telegram.KeyBotID], creds[telegram.KeyBotUsername] = b.telegramID, "acme_"+b.name+"_bot"
		case gwa.Name:
			w.exec(t, `UPDATE bots SET bot_ref = NULL, trigger_word = $2 WHERE id = $1`, b.id, "@"+b.name)
		}
		secrets[gateway.BotSecretPath(w.team, b.id)] = creds
	}
	w.decider = gateway.NewHandoverDecider(discardLogger(), decideStore{w.store.Store}, w.reg, gateway.NewChats(secrets, w.reg, w.platform))
	sink := gateway.NewInbox(inbox{w.store.Store}, w.runs, discardLogger())
	mux := http.NewServeMux()
	gateway.New(discardLogger(), w.store, secrets, w.reg, sink, gateway.NewIngest(nil, w.store.Store, nil, discardLogger()), nil).
		Register(mux, nil)
	w.hooks = mux
	return w
}

// hook sends body to bot's webhook, signed as its platform signs it.
func (w *newThreadWorld) hook(t *testing.T, bot uuid.UUID, name, body string) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/hooks/"+w.provider+"/"+bot.String(), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if w.provider == "slack" {
		stamp := strconv.FormatInt(time.Now().Unix(), 10)
		mac := hmac.New(sha256.New, []byte("sign-"+name))
		mac.Write([]byte("v0:" + stamp + ":" + body))
		req.Header.Set(slack.TimestampHeader, stamp)
		req.Header.Set(slack.SignatureHeader, "v0="+hex.EncodeToString(mac.Sum(nil)))
	} else {
		req.Header.Set(telegram.VerifyHeader, "sign-"+name)
	}
	rec := httptest.NewRecorder()
	w.hooks.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s's hook answered %d: %s", name, rec.Code, rec.Body)
	}
}

// slackEvent is a channel's message as Slack sends it to bot's app.
func slackEvent(bot, user, text, extra string) string {
	return `{"type":"event_callback","authorizations":[{"team_id":"T1","user_id":"` + bot + `","is_bot":true}],` +
		`"event":{"type":"message","channel":"C0FINANCE","channel_type":"channel","user":"` + user + `","text":"` + text + `",` + extra + `}}`
}

// theRun is the one run the person's message started.
func (w *newThreadWorld) theRun(t *testing.T) uuid.UUID {
	t.Helper()
	if len(w.runs.ids) != 1 {
		t.Fatalf("%d runs started, want Scout's alone", len(w.runs.ids))
	}
	var agent uuid.UUID
	if err := w.raw.QueryRow(t.Context(), `SELECT agent_id FROM runs WHERE id = $1`, w.runs.ids[0]).Scan(&agent); err != nil {
		t.Fatal(err)
	}
	if agent != w.scout {
		t.Fatalf("the run is agent %s's, want Scout's", agent)
	}
	return w.runs.ids[0]
}

// takenUp fails unless the first post of the conversation hands to Ledger,
// whose run then starts.
func (w *newThreadWorld) takenUp(t *testing.T) {
	t.Helper()
	h := w.post(t, w.theRun(t), 3, "@ledger please send the reminders.", "ledger")
	if len(h.Outcomes) != 1 || h.Outcomes[0].State != gateway.OutcomePending {
		t.Fatalf("handed = %+v, want ledger handed over", h.Outcomes)
	}
	if ids := w.deliver(t); len(ids) != 1 {
		t.Fatalf("%d runs started by the hand-over, want Ledger's", len(ids))
	}
}

const inTheChannel = `{"ok":true,"channel":{"name":"finance","is_member":true}}`

// slackOpens is the first message of a thread, naming Scout alone, as Slack
// sends it to both apps: Ledger's copy first or last; and Scout's own answer
// come back through Ledger's.
func (w *newThreadWorld) slackOpens(t *testing.T, ledgerFirst bool) {
	t.Helper()
	const asked = "<@U0SCOUT01> hand this to Ledger"
	at := `"ts":"1797964172.104279"`
	toScout := func() { w.hook(t, w.scoutBot, "scout", slackEvent("U0SCOUT01", slackPerson, asked, at)) }
	toLedger := func() { w.hook(t, w.bot, "ledger", slackEvent("U0LEDGER1", slackPerson, asked, at)) }
	if ledgerFirst {
		toLedger()
		toScout()
	} else {
		toScout()
		toLedger()
	}
	w.hook(t, w.bot, "ledger", slackEvent("U0LEDGER1", "U0SCOUT01", "On it.",
		`"bot_id":"B1","ts":"1797964174.000100","thread_ts":"1797964172.104279"`))
}

// The first message of a Slack thread can hand over: Slack is asked, as
// Ledger's own bot, whether it is in the channel, with nothing held. What
// the other bot's copies say is still not stored, and starts nothing.
func TestASlackThreadsFirstMessageHandsOver(t *testing.T) {
	for name, ledgerFirst := range map[string]bool{"ledger's copy first": true, "scout's copy first": false} {
		t.Run(name, func(t *testing.T) {
			w := newNewThreadWorld(t, "slack")
			w.platform.body = inTheChannel
			w.slackOpens(t, ledgerFirst)
			var messages int
			if err := w.raw.QueryRow(t.Context(), `SELECT count(*) FROM messages`).Scan(&messages); err != nil {
				t.Fatal(err)
			}
			if messages != 1 {
				t.Errorf("%d messages stored, want the person's alone", messages)
			}
			var open int
			w.platform.during = func() {
				if err := w.raw.QueryRow(t.Context(), `SELECT count(*) FROM pg_stat_activity
					WHERE datname = current_database() AND pid <> pg_backend_pid() AND state LIKE 'idle in transaction%'`).Scan(&open); err != nil {
					t.Errorf("count the open transactions: %v", err)
				}
			}
			w.takenUp(t)
			if open != 0 {
				t.Errorf("%d transactions open while Slack was asked, want none", open)
			}
			if len(w.platform.asked) != 1 {
				t.Fatalf("asked %d times, want once", len(w.platform.asked))
			}
			req := w.platform.asked[0]
			if !strings.HasSuffix(req.URL, "/conversations.info") || req.Header.Get("Authorization") != "Bearer token-ledger" ||
				string(req.Body) != "channel=C0FINANCE" {
				t.Errorf("asked %s as %s: %s; want its channel, as Ledger's bot", req.URL, req.Header.Get("Authorization"), req.Body)
			}
		})
	}
}

// Only the platform saying a bot is in the chat hands over. Whatever else it
// does, the name is a mention that says which, and deciding does not fail.
func TestAPlatformsAnswerDecidesOrIsSaidNotKnown(t *testing.T) {
	const notIn, unknown = "ledger: its bot is not in this chat", "ledger: could not check that its bot is in this chat"
	w := newNewThreadWorld(t, "slack")
	w.slackOpens(t, true)
	run := w.theRun(t)
	for i, c := range []struct {
		name   string
		status int
		body   string
		err    error
		want   string
	}{
		{"a public channel it is not in", 200, `{"ok":true,"channel":{"name":"finance"}}`, nil, notIn},
		{"a private one it is not in", 200, `{"ok":false,"error":"channel_not_found"}`, nil, notIn},
		{"no scope", 200, `{"ok":false,"error":"missing_scope","needed":"channels:read"}`, nil, unknown},
		{"junk", 200, `<html>`, nil, unknown},
		{"an error status", 503, ``, nil, unknown},
		{"no answer", 0, ``, errors.New("timed out"), unknown},
	} {
		w.platform.status, w.platform.body, w.platform.err = c.status, c.body, c.err
		h := w.post(t, run, int32(10+i), "@ledger please", "ledger")
		if len(h.Outcomes) != 1 || h.Outcomes[0].State != gateway.OutcomeMentioned || h.Outcomes[0].Reason != c.want {
			t.Errorf("%s: handed = %+v, want a mention: %s", c.name, h.Outcomes, c.want)
		}
	}
}

// Nothing is asked where the answer would change nothing.
func TestAPlatformIsNotAskedForNothing(t *testing.T) {
	w := newNewThreadWorld(t, "slack")
	w.platform.body = inTheChannel
	w.slackOpens(t, true)
	run := w.theRun(t)
	w.post(t, run, 10, "no one named")
	w.post(t, run, 11, "@scout", "scout")
	w.post(t, run, 12, "@nobody", "nobody")
	w.exec(t, `INSERT INTO team_settings (team_id, handovers) VALUES ($1, false)`, w.team)
	w.post(t, run, 13, "hand-overs off", "ledger")
	w.exec(t, `DELETE FROM team_settings`)
	w.exec(t, `UPDATE sessions SET kind = 'direct'`)
	w.post(t, run, 14, "a direct chat", "ledger")
	w.exec(t, `UPDATE sessions SET kind = 'thread'`)
	w.exec(t, `INSERT INTO session_bots (session_id, bot_id) SELECT id, $1 FROM sessions`, w.bot)
	w.post(t, run, 15, "a bot on record", "ledger")
	if n := len(w.platform.asked); n != 0 {
		t.Errorf("the platform was asked %d times, want never", n)
	}
}

// At its chain's limit nothing is asked, and the agent and the chat are told
// of the limit, not that a bot nobody asked about is missing.
func TestAtTheLimitAPlatformIsNotAsked(t *testing.T) {
	w := newNewThreadWorld(t, "slack")
	w.platform.body = inTheChannel
	w.slackOpens(t, true)
	run := w.theRun(t)
	w.exec(t, `INSERT INTO team_settings (team_id, max_handovers) VALUES ($1, 1)`, w.team)
	w.post(t, run, 10, "@ledger one", "ledger")
	h := w.post(t, run, 11, "@ledger two", "ledger")
	if len(h.Outcomes) != 1 || !strings.Contains(h.Outcomes[0].Reason, "has had its 1 hand-over") || h.Stopped == "" {
		t.Errorf("handed = %+v, told %q; want the limit, told to both", h.Outcomes, h.Stopped)
	}
	if n := len(w.platform.asked); n != 1 {
		t.Errorf("asked %d times, want once, for the first", n)
	}
	// With room left, a bot that is not there is still said not to be.
	w.exec(t, `UPDATE chains SET max_handovers = 5`)
	w.platform.body = `{"ok":true,"channel":{"name":"finance"}}`
	if h := w.post(t, run, 12, "@ledger three", "ledger"); h.Outcomes[0].Reason != "ledger: its bot is not in this chat" {
		t.Errorf("handed = %+v, want it not in the chat", h.Outcomes)
	}
}

// A new Telegram topic has its group's bots from its first message.
func TestATelegramTopicsFirstMessageHandsOver(t *testing.T) {
	w := newNewThreadWorld(t, "telegram")
	w.platform.body = `{"ok":true,"result":{"status":"member"}}`
	w.hook(t, w.scoutBot, "scout", `{"update_id":1,"message":{"message_id":7,"message_thread_id":42,"is_topic_message":true,"date":1797964172,`+
		`"chat":{"id":-100123,"type":"supergroup"},"from":{"id":`+telegramPerson+`,"first_name":"Priya"},`+
		`"text":"@acme_scout_bot hand this to Ledger","entities":[{"type":"mention","offset":0,"length":15}]}}`)
	w.takenUp(t)
	if len(w.platform.asked) != 1 {
		t.Fatalf("asked %d times, want once", len(w.platform.asked))
	}
	req := w.platform.asked[0]
	if !strings.HasSuffix(req.URL, "token-ledger/getChatMember") || string(req.Body) != `{"chat_id":-100123,"user_id":102}` {
		t.Errorf("asked %s: %s; want about Ledger's bot in the group, as itself", req.URL, req.Body)
	}
}

// A WhatsApp group hands over from its first message with nothing asked:
// every bot of a number is in every group the number is.
func TestAWhatsAppGroupsFirstMessageHandsOver(t *testing.T) {
	w := newNewThreadWorld(t, gwa.Name)
	from, err := types.ParseJID(whatsAppPerson)
	if err != nil {
		t.Fatal(err)
	}
	in, ok := gwa.Map(&events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: types.NewJID("120363041234567890", types.GroupServer), Sender: from, IsGroup: true},
			ID:            "3EB0C767D82B8A1E", PushName: "Priya", Timestamp: time.Now(),
		},
		Message: &waE2E.Message{Conversation: proto.String("@scout hand this to Ledger")},
	}, gwa.Self{PN: types.NewJID("919000000001", types.DefaultUserServer)}, "@scout", false, false)
	if !ok {
		t.Fatal("the message was dropped")
	}
	bot, err := w.store.GetBot(t.Context(), w.scoutBot)
	if err != nil {
		t.Fatal(err)
	}
	ch := w.channel
	ch.Provider = gwa.Name
	p, _ := w.reg.Get(gwa.Name)
	sink := gateway.NewInbox(inbox{w.store.Store}, w.runs, discardLogger())
	noFiles := func(context.Context, []gateway.Attachment) ([]gateway.Stored, []string) { return nil, nil }
	if err := gateway.NewReceiver(discardLogger(), w.store, w.reg, sink, nil).
		Receive(t.Context(), p, gateway.Target{Channel: ch, Bot: &bot}, []gateway.Inbound{in}, noFiles); err != nil {
		t.Fatal(err)
	}
	w.takenUp(t)
	if n := len(w.platform.asked); n != 0 {
		t.Errorf("WhatsApp was asked %d times, want never", n)
	}
}
