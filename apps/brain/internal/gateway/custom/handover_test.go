package custom

import (
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

// A custom channel has no bots: any agent can be handed to, and a mention is
// the plain name.
func TestCustomHandsOverAnywhere(t *testing.T) {
	t.Parallel()
	p := provider{}
	if ok, _ := p.CanHandTo(gateway.SessionDirect, nil); !ok {
		t.Error("a custom conversation refused a hand-over")
	}
	if got := p.Mention(gateway.OutMention{Kind: gateway.MentionBot, Ref: "x", Name: "Ledger"}); got != "@Ledger" {
		t.Errorf("Mention = %q, want the plain name", got)
	}
}
