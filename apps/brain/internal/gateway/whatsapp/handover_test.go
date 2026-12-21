package whatsapp

import (
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/providertest"
)

// A WhatsApp channel hands over in a group to an agent with a word on the
// number, and writes a bot as its word and a person by their number.
func TestWhatsAppHandsOverAndMentions(t *testing.T) {
	t.Parallel()
	p := provider{}
	word := &gateway.HandoverBot{Trigger: "@bill"}
	if ok, _ := p.CanHandTo(gateway.SessionGroup, word); !ok {
		t.Error("a group with the word refused: the number's one device is in every chat it gets")
	}
	if ok, _ := p.CanHandTo(gateway.SessionDirect, word); ok {
		t.Error("a direct chat handed over")
	}
	if ok, _ := p.CanHandTo(gateway.SessionGroup, nil); ok {
		t.Error("an agent with no word on the number handed over")
	}
	for m, want := range map[gateway.OutMention]string{
		{Kind: gateway.MentionBot, Trigger: "@bill", Name: "Ledger"}:      "@bill",
		{Kind: gateway.MentionPerson, Ref: "919800000001", Name: "Priya"}: "@919800000001",
		{Kind: gateway.MentionPerson, Ref: "12", Name: "Priya"}:           "@Priya",
	} {
		if got := p.Mention(m); got != want {
			t.Errorf("Mention(%+v) = %q, want %q", m, got, want)
		}
	}
}

// WhatsApp has no webhook, so it is not run through providertest.Run; its
// hand-over rule meets the suite's checks all the same.
func TestWhatsAppsHandoverMeetsTheSuite(t *testing.T) {
	t.Parallel()
	providertest.Handover(t, provider{})
}
