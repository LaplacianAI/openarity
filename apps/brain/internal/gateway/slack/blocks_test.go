package slack_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/brain/internal/approval"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

// slackBlock is a block as Slack reads it, any shape.
type slackBlock map[string]any

func sentBlocks(t *testing.T, body []byte) (string, []slackBlock, bool) {
	t.Helper()
	var b struct {
		Text            string       `json:"text"`
		ReplaceOriginal bool         `json:"replace_original"`
		Blocks          []slackBlock `json:"blocks"`
	}
	if err := json.Unmarshal(body, &b); err != nil {
		t.Fatal(err)
	}
	return b.Text, b.Blocks, b.ReplaceOriginal
}

func types(bs []slackBlock) string {
	ts := make([]string, len(bs))
	for i, b := range bs {
		ts[i], _ = b["type"].(string)
	}
	return strings.Join(ts, ",")
}

// plainOf is a plain text object's words, or "" for anything else.
func plainOf(v any) string {
	m, _ := v.(map[string]any)
	if m["type"] != "plain_text" {
		return ""
	}
	s, _ := m["text"].(string)
	return s
}

var approvalBlocks = []surface.Block{
	{Kind: surface.BlockHeader, Text: "Approve Bash?"},
	{Kind: surface.BlockText, Text: "I'd like to check the video."},
	{Kind: surface.BlockContext, Text: "Bash · reply yes XF9J or no XF9J · 45 min left"},
	{Kind: surface.BlockFields, Fields: []surface.Field{{Label: "command", Value: "253 characters"}, {Value: "<!channel> no label"}}},
}

// An approval is one message of blocks: a header, the agent's words, the
// request's line, its arguments as fields, then the buttons. Every line but
// the words is plain text, so a call's argument is never a mention.
func TestAnApprovalIsDrawnAsBlocks(t *testing.T) {
	out := gateway.Outbound{
		ID: "ap-out", Session: gateway.Session{Ref: thread}, Kind: "approval", Text: "I'd like to check the video.\n\nfooter",
		Prompt: &approval.Prompt{Requests: []approval.PromptRequest{pr("ap-1", true)}}, Blocks: approvalBlocks,
	}
	reqs, err := replier(t).Reply(gateway.Channel{}, out, creds(), receivedAt)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("Reply = %d, %v", len(reqs), err)
	}
	text, bs, _ := sentBlocks(t, reqs[0].Body)
	if got := types(bs); got != "header,markdown,context,section,actions" {
		t.Fatalf("blocks %s", got)
	}
	if plainOf(bs[0]["text"]) != "Approve Bash?" || bs[1]["text"] != "I'd like to check the video." {
		t.Errorf("header %v, words %v", bs[0]["text"], bs[1]["text"])
	}
	elems, _ := bs[2]["elements"].([]any)
	if len(elems) != 1 || plainOf(elems[0]) != "Bash · reply yes XF9J or no XF9J · 45 min left" {
		t.Errorf("context %v", bs[2]["elements"])
	}
	fields, _ := bs[3]["fields"].([]any)
	if len(fields) != 2 || plainOf(fields[0]) != "command: 253 characters" || plainOf(fields[1]) != "<!channel> no label" {
		t.Errorf("fields %v, want plain text label: value, and a value alone", bs[3]["fields"])
	}
	if text == "" {
		t.Error("no notification text")
	}
}

// A delegate's words are its name on a context line, then them.
func TestADelegatesWordsAreUnderItsName(t *testing.T) {
	out := gateway.Outbound{
		ID: "run:3", Session: gateway.Session{Ref: thread}, Kind: "event", Text: "researcher: found it",
		Blocks: []surface.Block{{Kind: surface.BlockContext, Text: "researcher"}, {Kind: surface.BlockText, Text: "found it"}},
	}
	reqs, err := replier(t).Reply(gateway.Channel{}, out, creds(), receivedAt)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("Reply = %d, %v", len(reqs), err)
	}
	_, bs, _ := sentBlocks(t, reqs[0].Body)
	if types(bs) != "context,markdown" || bs[1]["text"] != "found it" {
		t.Errorf("blocks %s %v", types(bs), bs)
	}
}

// A header holds 150 characters and a section ten fields: a longer header
// is cut, and more fields go on in another section.
func TestBlocksStayWithinSlacksLimits(t *testing.T) {
	var many []surface.Field
	for i := range 12 {
		many = append(many, surface.Field{Label: fmt.Sprint("arg", i), Value: "v"})
	}
	out := gateway.Outbound{
		ID: "ap-out", Session: gateway.Session{Ref: thread}, Kind: "event", Text: "x",
		Blocks: []surface.Block{{Kind: surface.BlockHeader, Text: strings.Repeat("é", 200)}, {Kind: surface.BlockFields, Fields: many}},
	}
	reqs, err := replier(t).Reply(gateway.Channel{}, out, creds(), receivedAt)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("Reply = %d, %v", len(reqs), err)
	}
	_, bs, _ := sentBlocks(t, reqs[0].Body)
	if types(bs) != "header,section,section" {
		t.Fatalf("blocks %s", types(bs))
	}
	if n := utf8.RuneCountInString(plainOf(bs[0]["text"])); n > 150 {
		t.Errorf("header is %d characters", n)
	}
	first, _ := bs[1]["fields"].([]any)
	second, _ := bs[2]["fields"].([]any)
	if len(first) != 10 || len(second) != 2 {
		t.Errorf("fields %d and %d, want 10 and 2", len(first), len(second))
	}
}

// A settled tap redraws what was stored, never the words Slack handed back:
// an approval's blocks with its buttons gone, the outcome under them.
func TestASettledApprovalIsRedrawnFromWhatWasStored(t *testing.T) {
	drawn := &gateway.Outbound{
		Kind: "approval", Text: "I'd like to check the video.\n\nfooter", Blocks: approvalBlocks,
		Prompt: &approval.Prompt{Requests: []approval.PromptRequest{pr("ap-1", true)}},
	}
	n := gateway.ReplyNotice{Handle: handleFor(t), Settled: true, Drawn: drawn}
	reqs, err := noticeReply(t, n, "Approved for this run: Bash.")
	if err != nil || len(reqs) != 1 {
		t.Fatalf("%v %d", err, len(reqs))
	}
	text, bs, replace := sentBlocks(t, reqs[0].Body)
	if !replace || types(bs) != "header,markdown,context,section,markdown" {
		t.Fatalf("replace %v, blocks %s", replace, types(bs))
	}
	if bs[4]["text"] != "Approved for this run: Bash." || text != "Approved for this run: Bash." {
		t.Errorf("outcome %v, text %q", bs[4]["text"], text)
	}
}

// A settled choice is redrawn with its question and no controls, under the
// name of the delegate that showed it.
func TestASettledChoiceIsRedrawnWithoutItsControls(t *testing.T) {
	choice := &surface.Choice{Label: "Pause Digest?", Options: []surface.Option{{Label: "Yes", Value: "y"}, {Label: "No", Value: "n"}}}
	drawn := &gateway.Outbound{Kind: "event", Text: "x", Surface: &gateway.Shown{By: "researcher", Blocks: []surface.Block{
		{Kind: surface.BlockTable, Columns: []string{"Agent", "Spent"}, Rows: [][]string{{"Digest", "41k"}}},
		{Kind: surface.BlockChoice, Choice: choice},
	}}}
	n := gateway.ReplyNotice{Handle: handleFor(t), Settled: true, Drawn: drawn}
	reqs, err := noticeReply(t, n, "Asha chose No for “Pause Digest?”.")
	if err != nil || len(reqs) != 1 {
		t.Fatalf("%v %d", err, len(reqs))
	}
	_, bs, replace := sentBlocks(t, reqs[0].Body)
	if !replace || types(bs) != "context,markdown,markdown,markdown" {
		t.Fatalf("replace %v, blocks %s", replace, types(bs))
	}
	if table, _ := bs[1]["text"].(string); !strings.HasPrefix(table, "```") || bs[2]["text"] != "Pause Digest?" {
		t.Errorf("table %v, question %v", bs[1]["text"], bs[2]["text"])
	}
}
