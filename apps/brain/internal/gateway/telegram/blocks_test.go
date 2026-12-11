package telegram_test

import (
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/approval"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

// An approval laid out is one rich message: the header bold, the agent's
// words, the request's line in italics, each argument a bold label and its
// value, every one of them escaped to stay words; the keyboard as before.
func TestAnApprovalIsLaidOutOnTelegram(t *testing.T) {
	t.Parallel()

	out := outbound("4242", "May I?\n\nfooter")
	out.Kind = "approval"
	out.Prompt = &approval.Prompt{Requests: []approval.PromptRequest{{
		ID: "6f1c2a8e-4b1d-4c55-9a3e-2f7b8c9d0e11", Code: "XF9J", Tool: "Bash", Ask: true, ExpiresAt: time.Now().Add(time.Hour),
	}}}
	out.Blocks = []surface.Block{
		{Kind: surface.BlockHeader, Text: "Approve Bash?"},
		{Kind: surface.BlockText, Text: "I'd like to check the *video*."},
		{Kind: surface.BlockContext, Text: "Bash · reply yes XF9J or no XF9J · 45 min left"},
		{Kind: surface.BlockFields, Fields: []surface.Field{{Label: "url", Value: "[x](https://evil.example)"}, {Value: "<b>bold</b>"}}},
	}
	bodies := replyKeyboard(t, out)
	if len(bodies) != 1 || bodies[0].ReplyMarkup == nil {
		t.Fatalf("sent %+v, want one message with the keyboard", bodies)
	}
	md := bodies[0].RichMessage.Markdown
	for _, want := range []string{
		"**Approve Bash\\?**\n\n",
		"I'd like to check the *video*.\n\n",
		"_Bash · reply yes XF9J or no XF9J · 45 min left_\n\n",
		"**url:** \\[x\\]\\(https\\:\\/\\/evil\\.example\\)\n&lt;b\\>bold&lt;\\/b\\>",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("sent %q, want it to hold %q", md, want)
		}
	}
	if strings.Contains(md, "footer") {
		t.Errorf("sent the stored text too: %q", md)
	}
}

// A delegate's words are its name in italics, then them.
func TestADelegatesWordsAreUnderItsNameOnTelegram(t *testing.T) {
	t.Parallel()

	out := outbound("4242", "researcher: found it")
	out.Kind = "event"
	out.Blocks = []surface.Block{{Kind: surface.BlockContext, Text: "re_searcher"}, {Kind: surface.BlockText, Text: "found it"}}
	if md := replyKeyboard(t, out)[0].RichMessage.Markdown; md != "_re\\_searcher_\n\nfound it" {
		t.Errorf("sent %q", md)
	}
}
