package slack

import (
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

// A Slack channel hands over in a thread or group with the agent's app, and
// writes a bot or a person as a Slack mention of their user.
func TestSlackHandsOverAndMentions(t *testing.T) {
	t.Parallel()
	p := provider{}
	bot := &gateway.HandoverBot{Ref: "U0LEDGER", InChat: true}
	if ok, _ := p.CanHandTo(gateway.SessionThread, bot); !ok {
		t.Error("a thread with the app refused")
	}
	if ok, _ := p.CanHandTo(gateway.SessionDirect, bot); ok {
		t.Error("a direct chat handed over")
	}
	for m, want := range map[gateway.OutMention]string{
		{Kind: gateway.MentionBot, Ref: "U0LEDGER", Name: "Ledger"}:  "<@U0LEDGER>",
		{Kind: gateway.MentionPerson, Ref: "W0PRIYA", Name: "Priya"}: "<@W0PRIYA>",
		{Kind: gateway.MentionBot, Name: "Ledger"}:                   "@Ledger",
		{Kind: gateway.MentionPerson, Ref: "<!channel>", Name: "x"}:  "@x",
	} {
		if got := p.Mention(m); got != want {
			t.Errorf("Mention(%+v) = %q, want %q", m, got, want)
		}
	}
}

// Whether a bot is in a thread is asked of the thread's channel, as that
// bot, and only a clear answer is one.
func TestSlackSaysWhetherTheAppIsInTheChannel(t *testing.T) {
	t.Parallel()
	p := provider{}
	req, err := p.InChatRequest(gateway.Credentials{KeyBotToken: "xoxb-1"}, "C0FINANCE:1797964172.104279")
	if err != nil || !strings.HasSuffix(req.URL, "/conversations.info") || string(req.Body) != "channel=C0FINANCE" {
		t.Errorf("request = %s %s, %v", req.URL, req.Body, err)
	}
	for _, ref := range []string{"", "D0PRIYA01"} {
		if _, err := p.InChatRequest(gateway.Credentials{KeyBotToken: "xoxb-1"}, ref); err == nil {
			t.Errorf("%q was asked about", ref)
		}
	}
	for body, want := range map[string]bool{
		`{"ok":true,"channel":{"is_member":true}}`:  true,
		`{"ok":true,"channel":{"is_mpim":true}}`:    true,
		`{"ok":true,"channel":{"is_member":false}}`: false,
		`{"ok":false,"error":"channel_not_found"}`:  false,
	} {
		if got, err := p.InChat([]byte(body)); err != nil || got != want {
			t.Errorf("InChat(%s) = %v, %v; want %v", body, got, err, want)
		}
	}
	if _, err := p.InChat([]byte(`{"ok":false,"error":"missing_scope","needed":"mpim:read"}`)); err == nil || !strings.Contains(err.Error(), "mpim:read") {
		t.Errorf("a missing scope read as %v, want it named", err)
	}
	if _, err := p.InChat([]byte(`<html>`)); err == nil {
		t.Error("junk was taken for an answer")
	}
}
