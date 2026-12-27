package telegram

import (
	"errors"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

// A Telegram channel hands over in a group with the agent's bot, and writes
// a bot as its @username and a person as a link to their account.
func TestTelegramHandsOverAndMentions(t *testing.T) {
	t.Parallel()
	p := provider{}
	if ok, _ := p.CanHandTo(gateway.SessionGroup, &gateway.HandoverBot{Ref: "acme_ledger_bot", InChat: true}); !ok {
		t.Error("a group with the bot refused")
	}
	if ok, _ := p.CanHandTo(gateway.SessionGroup, &gateway.HandoverBot{Ref: "acme_ledger_bot"}); ok {
		t.Error("a group without the bot handed over")
	}
	for m, want := range map[gateway.OutMention]string{
		{Kind: gateway.MentionBot, Ref: "acme_ledger_bot", Name: "Ledger"}: "@acme_ledger_bot",
		{Kind: gateway.MentionPerson, Ref: "123456789", Name: "Priya"}:     "[Priya](tg://user?id=123456789)",
		{Kind: gateway.MentionPerson, Ref: "12", Name: "R](x) *`_<b"}:      "[R\\](x) \\*\\`\\_b](tg://user?id=12)",
		{Kind: gateway.MentionPerson, Ref: "12)", Name: "Priya"}:           "@Priya",
		{Kind: gateway.MentionPerson, Name: "Priya"}:                       "@Priya",
		{Kind: gateway.MentionBot, Ref: "a b", Name: "Ledger"}:             "@Ledger",
	} {
		if got := p.Mention(m); got != want {
			t.Errorf("Mention(%+v) = %q, want %q", m, got, want)
		}
	}
}

// Whether a bot is in a topic is asked of the topic's group, about itself. A
// refusal is an answer: Telegram refuses a bot that is not there.
func TestTelegramSaysWhetherTheBotIsInTheGroup(t *testing.T) {
	t.Parallel()
	p := provider{}
	creds := gateway.Credentials{KeyBotToken: "1:tok", KeyBotID: "102"}
	req, err := p.InChatRequest(creds, "-100123:topic:42")
	if err != nil || !strings.HasSuffix(req.URL, "/getChatMember") || string(req.Body) != `{"chat_id":-100123,"user_id":102}` {
		t.Errorf("request = %s %s, %v", req.URL, req.Body, err)
	}
	if req.Refused == nil || req.Refused(403, nil) != nil {
		t.Error("a refusal is not kept to be read")
	}
	for name, bad := range map[string]gateway.Credentials{"no token": {KeyBotID: "102"}, "no id": {KeyBotToken: "1:tok"}} {
		if _, err := p.InChatRequest(bad, "-100123"); err == nil {
			t.Errorf("%s: asked anyway", name)
		}
	}
	for body, want := range map[string]bool{
		`{"ok":true,"result":{"status":"member"}}`:                                                    true,
		`{"ok":true,"result":{"status":"administrator"}}`:                                             true,
		`{"ok":true,"result":{"status":"restricted","is_member":true,"can_send_messages":true}}`:      true,
		`{"ok":true,"result":{"status":"restricted","is_member":true}}`:                               false,
		`{"ok":true,"result":{"status":"restricted","can_send_messages":true}}`:                       false,
		`{"ok":true,"result":{"status":"restricted"}}`:                                                false,
		`{"ok":true,"result":{"status":"left"}}`:                                                      false,
		`{"ok":true,"result":{"status":"kicked"}}`:                                                    false,
		`{"ok":false,"error_code":403,"description":"Forbidden: bot was kicked from the group chat"}`: false,
		`{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`:                   false,
	} {
		if got, err := p.InChat([]byte(body)); err != nil || got != want {
			t.Errorf("InChat(%s) = %v, %v; want %v", body, got, err, want)
		}
	}
	for _, body := range []string{`{"ok":false,"error_code":429,"description":"Too Many Requests"}`, `{"ok":true,"result":{}}`, `<html>`} {
		if _, err := p.InChat([]byte(body)); err == nil {
			t.Errorf("%s was taken for an answer", body)
		}
	}
	// A token it no longer takes gets the same no every time, said for a person.
	for _, body := range []string{`{"ok":false,"error_code":401,"description":"Unauthorized"}`, `{"ok":false,"error_code":404,"description":"Not Found"}`} {
		var refused *gateway.Refusal
		if _, err := p.InChat([]byte(body)); !errors.As(err, &refused) || !strings.Contains(refused.Msg, "no longer takes the bot's token") {
			t.Errorf("%s = %v, want a refusal naming the token", body, err)
		}
	}
	var refused *gateway.Refusal
	if _, err := p.InChat([]byte(`{"ok":false,"error_code":429}`)); errors.As(err, &refused) {
		t.Error("asked too often was taken for a no that stays")
	}
}
