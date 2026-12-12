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
// an approval's blocks as the gateway settles them, its buttons gone, the
// outcome under them.
func TestASettledApprovalIsRedrawnFromWhatWasStored(t *testing.T) {
	settled := append([]surface.Block{}, approvalBlocks...)
	settled[2] = surface.Block{Kind: surface.BlockContext, Text: "Bash"}
	drawn := &gateway.Outbound{
		Kind: "approval", Text: "I'd like to check the video.\n\nfooter", Blocks: settled,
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

// A prompt whose requests each say where they stand keeps the buttons of
// the one still waiting, and only its; the outcome is on its request's line,
// so none goes under. With none waiting, no buttons are left. Past what a
// message holds, it is the outcome alone, as before.
func TestASettledPromptKeepsTheButtonsOfWhatWaits(t *testing.T) {
	lines := []surface.Block{
		{Kind: surface.BlockHeader, Text: "2 calls wait for approval"},
		{Kind: surface.BlockText, Text: "May I?"},
		{Kind: surface.BlockContext, Text: "Approved: Bash."},
		{Kind: surface.BlockContext, Text: "Read · reply yes M3BB or no M3BB · 45 min left"},
	}
	redraw := func(blocks []surface.Block, waiting ...bool) (string, []slackBlock, bool) {
		t.Helper()
		reqs := []approval.PromptRequest{pr("ap-1", false), pr("ap-2", len(waiting) > 0 && waiting[0])}
		drawn := &gateway.Outbound{Kind: "approval", Text: "May I?", Blocks: blocks, Prompt: &approval.Prompt{Requests: reqs}}
		n := gateway.ReplyNotice{Handle: handleFor(t), Settled: true, Standing: map[string]string{"ap-1": "Approved: Bash."}, Drawn: drawn}
		out, err := noticeReply(t, n, "Approved: Bash.")
		if err != nil || len(out) != 1 {
			t.Fatalf("%v %d", err, len(out))
		}
		return sentBlocks(t, out[0].Body)
	}

	_, bs, replace := redraw(lines, true)
	// The last block before the buttons says which request they are for,
	// as the prompt lists several though one is left.
	if !replace || types(bs) != "header,markdown,context,context,context,actions" {
		t.Fatalf("one waiting: replace %v, blocks %s", replace, types(bs))
	}
	if bs[5]["block_id"] != "approval:ap-2" {
		t.Errorf("buttons for %v, want ap-2", bs[5]["block_id"])
	}

	if _, bs, _ = redraw(lines); types(bs) != "header,markdown,context,context" {
		t.Errorf("none waiting: blocks %s, want no buttons and no outcome under", types(bs))
	}

	many := append([]surface.Block{}, lines...)
	for len(many) < 50 { // a message holds 50 blocks; the buttons make 51
		many = append(many, surface.Block{Kind: surface.BlockDivider})
	}
	if _, bs, _ = redraw(many, true); types(bs) != "markdown" || bs[0]["text"] != "Approved: Bash." {
		t.Errorf("past a message: blocks %s, want the outcome alone", types(bs))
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

// tappedMessage is the message tapPayload's tap was made on, as postedRef
// names it.
const tappedMessage = "C2147483705:1763544800.000700"

// A tap on a laid-out approval is read whatever Slack echoes of the message:
// its header's and section's text are objects, not strings. The words kept
// are its markdown, and the tap names the message it was made on.
func TestATapOnALaidOutApprovalIsRead(t *testing.T) {
	out := gateway.Outbound{
		ID: "ap-out", Session: gateway.Session{Ref: thread}, Kind: "approval", Text: "I'd like to check the video.\n\nfooter",
		Prompt: &approval.Prompt{Requests: []approval.PromptRequest{pr("ap-1", true)}}, Blocks: append(approvalBlocks,
			surface.Block{Kind: surface.BlockDivider}),
	}
	reqs, err := replier(t).Reply(gateway.Channel{}, out, creds(), receivedAt)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("Reply = %d, %v", len(reqs), err)
	}
	var posted struct {
		Blocks json.RawMessage `json:"blocks"`
	}
	if err := json.Unmarshal(reqs[0].Body, &posted); err != nil {
		t.Fatal(err)
	}
	// A section with markdown text, as a surface's other blocks may be.
	echoed := strings.Replace(string(posted.Blocks), "[", `[{"type":"section","text":{"type":"mrkdwn","text":"x"}},`, 1)
	payload := strings.Replace(tapPayload("openarity_approve", "ap-1"),
		`"message":{"type":"message",`, `"message":{"type":"message","blocks":`+echoed+`,`, 1)

	in := tap(t, payload)
	if in.Answer == nil || in.Answer.ApprovalID != "ap-1" || in.Answer.Message != tappedMessage {
		t.Fatalf("answer %+v, want ap-1 on %s", in.Answer, tappedMessage)
	}
	var h map[string]string
	if err := json.Unmarshal(in.Answer.Handle, &h); err != nil {
		t.Fatal(err)
	}
	if h["original"] != "I'd like to check the video." || h["message"] != tappedMessage {
		t.Errorf("handle %s, want the markdown words and the message", in.Answer.Handle)
	}
}

// A tap whose message Slack names oddly names none: its prompt is then not
// looked up, rather than looked up by something else.
func TestATapOnAMessageItCannotNameNamesNone(t *testing.T) {
	for name, swap := range map[string][2]string{
		"no ts":    {`"message_ts":"1763544800.000700",`, ``},
		"a bad ts": {`"message_ts":"1763544800.000700",`, `"message_ts":"17635:44800",`},
	} {
		in := tap(t, strings.Replace(tapPayload("openarity_approve", "ap-1"), swap[0], swap[1], 1))
		if in.Answer == nil || in.Answer.Message != "" {
			t.Errorf("%s: answer %+v, want no message", name, in.Answer)
		}
	}
}

// However many requests a prompt asks, its message never holds more than
// Slack takes, and every request asked here still has its buttons: one too
// many is sent as words with the buttons under them.
func TestAPromptOfManyRequestsStaysWithinAMessage(t *testing.T) {
	for _, n := range []int{1, 9, 12, 13, 20} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			reqs := make([]approval.PromptRequest, n)
			bs := []surface.Block{{Kind: surface.BlockHeader, Text: fmt.Sprintf("%d calls wait for approval", n)}, {Kind: surface.BlockText, Text: "May I?"}}
			for i := range reqs {
				reqs[i] = pr(fmt.Sprintf("ap-%d", i), true)
				bs = append(bs, surface.Block{Kind: surface.BlockContext, Text: "create_issue · reply yes K7Q2"},
					surface.Block{Kind: surface.BlockFields, Fields: []surface.Field{{Label: "title", Value: "Disk full"}}})
			}
			out := gateway.Outbound{
				ID: "ap-out", Session: gateway.Session{Ref: thread}, Kind: "approval", Text: "May I?\n\nfooter",
				Prompt: &approval.Prompt{Said: "May I?", Requests: reqs}, Blocks: bs,
			}
			sent, err := replier(t).Reply(gateway.Channel{}, out, creds(), receivedAt)
			if err != nil {
				t.Fatal(err)
			}
			rows := 0
			for _, r := range sent {
				_, blocks, _ := sentBlocks(t, r.Body)
				if len(blocks) > 50 {
					t.Errorf("a message of %d blocks", len(blocks))
				}
				rows += strings.Count(types(blocks), "actions")
			}
			if rows != n {
				t.Errorf("%d rows of buttons, want %d", rows, n)
			}
		})
	}
}

// slackAnswer is chat.postMessage's answer for the message tapPayload taps.
const slackAnswer = `{"ok":true,"channel":"C2147483705","ts":"1763544800.000700"}`

// However an approval is posted, laid out, past what a message holds, or as
// words, the message with its buttons is kept by where it landed, named as a
// tap on those buttons names it: the prompt it showed is found by that.
func TestAnApprovalPostNamesTheMessageATapIsMadeOn(t *testing.T) {
	many := make([]approval.PromptRequest, 20)
	manyBlocks := []surface.Block{{Kind: surface.BlockHeader, Text: "20 calls wait for approval"}, {Kind: surface.BlockText, Text: "May I?"}}
	for i := range many {
		many[i] = pr(fmt.Sprintf("ap-%d", i), true)
		manyBlocks = append(manyBlocks, surface.Block{Kind: surface.BlockContext, Text: "create_issue"},
			surface.Block{Kind: surface.BlockFields, Fields: []surface.Field{{Label: "title", Value: "Disk full"}}})
	}
	for name, out := range map[string]gateway.Outbound{
		"laid out": {
			Kind: "approval", Text: "May I?\n\nfooter", Blocks: approvalBlocks,
			Prompt: &approval.Prompt{Said: "May I?", Requests: []approval.PromptRequest{pr("ap-1", true)}},
		},
		"past what a message holds": {
			Kind: "approval", Text: "May I?\n\nfooter", Blocks: manyBlocks,
			Prompt: &approval.Prompt{Said: "May I?", Requests: many},
		},
		"stored before its blocks": {
			Kind: "approval", Text: "May I?\n\nfooter",
			Prompt: &approval.Prompt{Requests: []approval.PromptRequest{pr("ap-1", true)}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			out.ID, out.Session = "ap-out", gateway.Session{Ref: thread}
			reqs, err := replier(t).Reply(gateway.Channel{}, out, creds(), receivedAt)
			if err != nil || len(reqs) != 1 {
				t.Fatalf("Reply = %d, %v; want one message", len(reqs), err)
			}
			if _, bs, _ := sentBlocks(t, reqs[0].Body); !strings.Contains(types(bs), "actions") {
				t.Fatalf("blocks %s, want the buttons", types(bs))
			}
			if reqs[0].Posted == nil {
				t.Fatal("where the message landed is not read")
			}
			tapped := tap(t, tapPayload("openarity_approve", "ap-1")).Answer.Message
			if got := reqs[0].Posted([]byte(slackAnswer)); got != tappedMessage || got != tapped {
				t.Errorf("kept as %q, a tap names %q; want both %q", got, tapped, tappedMessage)
			}
		})
	}
}

// A form opened for a reason lands nowhere a tap is made on: nothing is kept.
func TestADeclineFormKeepsNoLandingPlace(t *testing.T) {
	form := pr("ap-1", true)
	reqs, err := noticeReply(t, gateway.ReplyNotice{Handle: handleFor(t), Form: &form}, "")
	if err != nil || len(reqs) != 1 {
		t.Fatalf("%v %d", err, len(reqs))
	}
	if reqs[0].Posted != nil {
		t.Error("views.open reads a landing place")
	}
}

// An approval past what one message's words hold is sent in parts, its
// buttons under the last alone. Each part reads where it landed, but the
// sender keeps the first's, so a tap on the buttons finds no prompt and is
// redrawn from the words Slack hands back (DECISIONS: a settled message).
func TestAnApprovalInPartsHasItsButtonsUnderTheLast(t *testing.T) {
	long := strings.Repeat("A paragraph about the disk filling up. ", 200)
	text := long + "\n\n" + long + "\n\n" + long + "\n\nfooter"
	out := gateway.Outbound{
		ID: "ap-out", Session: gateway.Session{Ref: thread}, Kind: "approval", Text: text,
		Prompt: &approval.Prompt{Requests: []approval.PromptRequest{pr("ap-1", true)}},
	}
	reqs, err := replier(t).Reply(gateway.Channel{}, out, creds(), receivedAt)
	if err != nil || len(reqs) < 2 {
		t.Fatalf("Reply = %d, %v; want several parts", len(reqs), err)
	}
	for i, r := range reqs {
		_, bs, _ := sentBlocks(t, r.Body)
		last := i == len(reqs)-1
		if got := strings.Count(types(bs), "actions"); (got == 1) != last || got > 1 {
			t.Errorf("part %d of %d: blocks %s; want the buttons under the last alone", i+1, len(reqs), types(bs))
		}
		if r.Posted == nil {
			t.Errorf("part %d: where it landed is not read", i+1)
		}
	}
}
