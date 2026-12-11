package whatsapp

import (
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/approval"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

// An approval laid out is WhatsApp's marks: the header bold, the agent's
// words, the request's line in italics, each argument a bold label; the
// approval's poll still follows.
func TestAnApprovalIsLaidOutOnWhatsApp(t *testing.T) {
	t.Parallel()

	out := gateway.Outbound{
		ID: "run-1:4", Session: gateway.Session{Ref: "919876543210@s.whatsapp.net", Kind: gateway.SessionDirect},
		Kind: "approval", Text: "May I?\n\nfooter",
		Prompt: &approval.Prompt{Requests: []approval.PromptRequest{{
			ID: "a1", Code: "XF9J", Tool: "Bash", Ask: true, ExpiresAt: time.Now().Add(time.Hour),
		}}},
		Blocks: []surface.Block{
			{Kind: surface.BlockHeader, Text: "Approve Bash?"},
			{Kind: surface.BlockText, Text: "I'd like to check the video."},
			{Kind: surface.BlockContext, Text: "Bash · reply yes XF9J or no XF9J · 45 min left"},
			{Kind: surface.BlockFields, Fields: []surface.Field{{Label: "command", Value: "253 characters"}, {Value: "a line"}}},
		},
	}
	ps := parts(t, out)
	if len(ps) != 2 || ps[1].Poll == nil {
		t.Fatalf("parts %+v, want the words then the approval's poll", ps)
	}
	want := "*Approve Bash?*\n\nI'd like to check the video.\n\n_Bash · reply yes XF9J or no XF9J · 45 min left_\n\n*command:* 253 characters\na line"
	if ps[0].Text != want {
		t.Errorf("words %q\nwant  %q", ps[0].Text, want)
	}
	if strings.Contains(ps[0].Text, "footer") {
		t.Errorf("sent the stored text too: %q", ps[0].Text)
	}
}

// A delegate's words are its name in italics, then them.
func TestADelegatesWordsAreUnderItsNameOnWhatsApp(t *testing.T) {
	t.Parallel()

	out := gateway.Outbound{
		ID: "run-1:5", Session: gateway.Session{Ref: "919876543210@s.whatsapp.net", Kind: gateway.SessionDirect},
		Kind: "event", Text: "researcher: found it",
		Blocks: []surface.Block{{Kind: surface.BlockContext, Text: "researcher"}, {Kind: surface.BlockText, Text: "found it"}},
	}
	if ps := parts(t, out); len(ps) != 1 || ps[0].Text != "_researcher_\n\nfound it" {
		t.Errorf("parts %+v", ps)
	}
}

// Words with marks of their own are drawn as typed, as code, never read as
// formatting nor breaking the mark around them: a tool named create_issue in
// the italic line, an argument that spells bold, a backtick in a value.
func TestWordsWithMarksStayAsTyped(t *testing.T) {
	t.Parallel()

	out := gateway.Outbound{
		ID: "run-1:6", Session: gateway.Session{Ref: "919876543210@s.whatsapp.net", Kind: gateway.SessionDirect},
		Kind: "event", Text: "x",
		Blocks: []surface.Block{
			{Kind: surface.BlockHeader, Text: "Approve create_issue?"},
			{Kind: surface.BlockContext, Text: "create_issue · reply yes XF9J"},
			{Kind: surface.BlockFields, Fields: []surface.Field{
				{Label: "title", Value: "**urgent** ~now~"},
				{Label: "a_b_c", Value: "run `rm`"},
				{Label: "plain", Value: "words"},
			}},
		},
	}
	ps := parts(t, out)
	if len(ps) != 1 {
		t.Fatalf("parts %+v", ps)
	}
	want := "`Approve create_issue?`\n\n`create_issue · reply yes XF9J`\n\n" +
		"*title:* `**urgent** ~now~`\n`a_b_c:` `run ˋrmˋ`\n*plain:* words"
	if ps[0].Text != want {
		t.Errorf("words %q\nwant  %q", ps[0].Text, want)
	}
}

// Nothing to mark is drawn as nothing: never the marks alone, nor a blank
// paragraph where it would have been.
func TestNothingToMarkIsNoMarks(t *testing.T) {
	t.Parallel()

	out := gateway.Outbound{
		ID: "run-1:7", Session: gateway.Session{Ref: "919876543210@s.whatsapp.net", Kind: gateway.SessionDirect},
		Kind: "event", Text: "x",
		Blocks: []surface.Block{
			{Kind: surface.BlockHeader},
			{Kind: surface.BlockText, Text: "words"},
			{Kind: surface.BlockContext},
			{Kind: surface.BlockText, Text: "more"},
		},
	}
	if ps := parts(t, out); len(ps) != 1 || ps[0].Text != "words\n\nmore" {
		t.Errorf("parts %+v, want %q alone", ps, "words\n\nmore")
	}
}
