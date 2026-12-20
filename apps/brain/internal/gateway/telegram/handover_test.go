package telegram

import (
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

// A Telegram channel hands over in a group with the agent's bot, and writes
// a bot as its @username and a person as their name.
func TestTelegramHandsOverAndMentions(t *testing.T) {
	t.Parallel()
	p := provider{}
	if ok, _ := p.CanHandTo(gateway.SessionGroup, &gateway.HandOverBot{Ref: "acme_ledger_bot", InChat: true}); !ok {
		t.Error("a group with the bot refused")
	}
	if ok, _ := p.CanHandTo(gateway.SessionGroup, &gateway.HandOverBot{Ref: "acme_ledger_bot"}); ok {
		t.Error("a group without the bot handed over")
	}
	for m, want := range map[gateway.OutMention]string{
		{Kind: gateway.MentionBot, Ref: "acme_ledger_bot", Name: "Ledger"}: "@acme_ledger_bot",
		{Kind: gateway.MentionPerson, Ref: "123456789", Name: "Priya"}:     "@Priya",
		{Kind: gateway.MentionBot, Ref: "a b", Name: "Ledger"}:             "@Ledger",
	} {
		if got := p.Mention(m); got != want {
			t.Errorf("Mention(%+v) = %q, want %q", m, got, want)
		}
	}
}
