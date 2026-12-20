package slack

import (
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

// A Slack channel hands over in a thread or group with the agent's app, and
// writes a bot or a person as a Slack mention of their user.
func TestSlackHandsOverAndMentions(t *testing.T) {
	t.Parallel()
	p := provider{}
	bot := &gateway.HandOverBot{Ref: "U0LEDGER", InChat: true}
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
