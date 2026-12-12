package gateway

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/approval"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

var blocksNow = time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)

func bashRequest(ask bool) approval.PromptRequest {
	return approval.PromptRequest{
		ID: "a1", Code: "XF9J", Tool: "Bash", Summary: "command: 253 characters\ntimeout_seconds: 60",
		ExpiresAt: blocksNow.Add(45 * time.Minute), Ask: ask,
	}
}

// An approval is a header naming the call, the agent's words, then each
// request's footer line and its arguments as fields.
func TestAnApprovalIsLaidOutAsBlocks(t *testing.T) {
	t.Parallel()

	got := promptBlocks(&approval.Prompt{Said: "I'd like to check the video.", Requests: []approval.PromptRequest{bashRequest(true)}}, blocksNow)
	want := []surface.Block{
		{Kind: surface.BlockHeader, Text: "Approve Bash?"},
		{Kind: surface.BlockText, Text: "I'd like to check the video."},
		{Kind: surface.BlockContext, Text: "Bash · reply yes XF9J or no XF9J · 45 min left"},
		{Kind: surface.BlockFields, Fields: []surface.Field{{Label: "command", Value: "253 characters"}, {Label: "timeout_seconds", Value: "60"}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("blocks =\n%+v\nwant\n%+v", got, want)
	}
}

// The header says what is asked: one call its person answers here, one
// gone to an approver, or how many wait. A prompt stored before its words
// were kept apart, or one with no request, is its text alone.
func TestAnApprovalsHeaderSaysWhatIsAsked(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		p    approval.Prompt
		want string
	}{
		"its person answers":  {approval.Prompt{Said: "x", Requests: []approval.PromptRequest{bashRequest(true)}}, "Approve Bash?"},
		"an approver answers": {approval.Prompt{Said: "x", Requests: []approval.PromptRequest{bashRequest(false)}}, "Bash waits for an approver"},
		"two calls": {
			approval.Prompt{Said: "x", Requests: []approval.PromptRequest{bashRequest(true), bashRequest(false)}}, "2 calls wait for approval",
		},
		"a server's tool": {
			approval.Prompt{Said: "x", Requests: []approval.PromptRequest{{Tool: "github__create_issue", Ask: true, Code: "AB12"}}},
			"Approve create_issue on github?",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := promptBlocks(&tc.p, blocksNow); len(got) == 0 || got[0].Text != tc.want {
				t.Errorf("header = %+v, want %q", got, tc.want)
			}
		})
	}
	for name, p := range map[string]*approval.Prompt{
		"stored before Said": {Requests: []approval.PromptRequest{bashRequest(true)}},
		"no request":         {Said: "x"},
		"none":               nil,
	} {
		if got := promptBlocks(p, blocksNow); got != nil {
			t.Errorf("%s: blocks %+v, want its text alone", name, got)
		}
	}
}

// A summary line with a label is a label and its value, cut at the first
// ": "; one without is a value alone; blank lines are none.
func TestASummaryIsFields(t *testing.T) {
	t.Parallel()

	got := summaryFields("url: https://x.example/a: b\n\n  a line with no label  \n")
	want := []surface.Field{{Label: "url", Value: "https://x.example/a: b"}, {Value: "a line with no label"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("fields = %+v, want %+v", got, want)
	}
}

// A delegate's words are its name on a line of its own, then its words with
// the name Text starts them with taken off once; the run answering's are
// Text alone. A name holding a newline is drawn on one line, and the words
// still lose the name as it was written.
func TestADelegatesWordsCarryItsName(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		by, text string
		want     []surface.Block
	}{
		"once": {"researcher", "researcher: researcher: found it", []surface.Block{
			{Kind: surface.BlockContext, Text: "researcher"}, {Kind: surface.BlockText, Text: "researcher: found it"},
		}},
		"no prefix": {"researcher", "found it", []surface.Block{
			{Kind: surface.BlockContext, Text: "researcher"}, {Kind: surface.BlockText, Text: "found it"},
		}},
		"a newline in the name": {"re\nsearcher", surface.SaidBy("re\nsearcher", "found it"), []surface.Block{
			{Kind: surface.BlockContext, Text: "re searcher"}, {Kind: surface.BlockText, Text: "found it"},
		}},
		"the run answering": {"", "found it", nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := saidBlocks(tc.by, tc.text); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("blocks = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// What is stored on a reply becomes its blocks as it is sent: a prompt with
// its words apart, its time left counted from the clock it is given, and a
// delegate's step by its name. A step with no detail is words.
func TestARepliesBlocksAreReadFromItsDetail(t *testing.T) {
	t.Parallel()

	prompt, err := json.Marshal(approval.Prompt{Said: "May I?", Requests: []approval.PromptRequest{bashRequest(true)}})
	if err != nil {
		t.Fatal(err)
	}
	out := Outbound{Kind: "approval", Text: "May I?\n\nfooter"}
	if err := withDetail(&out, prompt, blocksNow.Add(30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if out.Prompt == nil {
		t.Fatal("approval: no prompt read")
	}
	if want := promptBlocks(out.Prompt, blocksNow.Add(30*time.Minute)); !reflect.DeepEqual(out.Blocks, want) {
		t.Errorf("approval blocks = %+v, want %+v", out.Blocks, want)
	}
	if got := out.Blocks[2].Text; got != "Bash · reply yes XF9J or no XF9J · 15 min left" {
		t.Errorf("request line = %q, want the time left from the clock given", got)
	}

	out = Outbound{Kind: "event", Text: "researcher: found it"}
	if err := withDetail(&out, []byte(`{"by":"researcher"}`), blocksNow); err != nil {
		t.Fatal(err)
	}
	if want := saidBlocks("researcher", "researcher: found it"); out.Surface != nil || !reflect.DeepEqual(out.Blocks, want) {
		t.Errorf("a delegate's words: surface %+v, blocks %+v; want %+v", out.Surface, out.Blocks, want)
	}

	out = Outbound{Kind: "event", Text: "found it"}
	if err := withDetail(&out, nil, blocksNow); err != nil || out.Blocks != nil {
		t.Errorf("words alone: %v, %+v", err, out)
	}
}

// A settling notice's original is read as the reply was: an approval's
// blocks, settled, so its code and time left no longer ask anything, or a
// surface. One that no longer reads is not drawn, so the platform falls back
// to the words it was handed.
func TestASettledNoticeReadsItsOriginal(t *testing.T) {
	t.Parallel()

	p := approval.Prompt{Said: "May I?", Requests: []approval.PromptRequest{bashRequest(true)}}
	prompt, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	n, err := json.Marshal(ReplyNotice{Settled: true, Original: &Settled{Kind: "approval", Text: "May I?", Detail: prompt}})
	if err != nil {
		t.Fatal(err)
	}
	out := Outbound{Kind: "notice", Text: "Approved: Bash."}
	if err := withDetail(&out, n, blocksNow); err != nil {
		t.Fatal(err)
	}
	if out.Notice.Drawn == nil {
		t.Fatal("notice: nothing drawn")
	}
	want := []surface.Block{
		{Kind: surface.BlockHeader, Text: "Approve Bash?"},
		{Kind: surface.BlockText, Text: "May I?"},
		{Kind: surface.BlockContext, Text: "Bash"},
		{Kind: surface.BlockFields, Fields: []surface.Field{{Label: "command", Value: "253 characters"}, {Label: "timeout_seconds", Value: "60"}}},
	}
	if !reflect.DeepEqual(out.Notice.Drawn.Blocks, want) {
		t.Errorf("settled blocks =\n%+v\nwant\n%+v", out.Notice.Drawn.Blocks, want)
	}

	for name, o := range map[string]*Settled{
		"a prompt that does not read": {Kind: "approval", Text: "x", Detail: []byte(`{"requests":7}`)},
		"another kind":                {Kind: "answer", Text: "x"},
	} {
		n, err := json.Marshal(ReplyNotice{Settled: true, Original: o})
		if err != nil {
			t.Fatal(err)
		}
		out := Outbound{Kind: "notice"}
		if err := withDetail(&out, n, blocksNow); err != nil || out.Notice.Drawn != nil {
			t.Errorf("%s: %v, drawn %+v; want none", name, err, out.Notice.Drawn)
		}
	}
}

// A notice that says where each request of its prompt stands draws each
// line as that: an outcome for one over, the line it was asked with for one
// still waiting, which alone is still asked, so its buttons are drawn.
func TestASettledPromptKeepsWhatStillWaits(t *testing.T) {
	t.Parallel()

	first, second := bashRequest(true), bashRequest(true)
	second.ID, second.Code, second.Tool, second.Summary = "a2", "M3BB", "Read", ""
	p := approval.Prompt{Said: "May I?", Requests: []approval.PromptRequest{first, second}}
	prompt, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	drawn := func(standing map[string]string) *Outbound {
		t.Helper()
		n, err := json.Marshal(ReplyNotice{Settled: true, Standing: standing, Original: &Settled{Kind: "approval", Text: "May I?", Detail: prompt}})
		if err != nil {
			t.Fatal(err)
		}
		out := Outbound{Kind: "notice", Text: "Approved: Bash."}
		if err := withDetail(&out, n, blocksNow); err != nil || out.Notice.Drawn == nil {
			t.Fatalf("%v, drawn %+v", err, out.Notice)
		}
		return out.Notice.Drawn
	}
	asked := func(d *Outbound) []string {
		var ids []string
		for _, r := range d.Prompt.Requests {
			if r.Ask {
				ids = append(ids, r.ID)
			}
		}
		return ids
	}

	d := drawn(map[string]string{"a1": "Approved: Bash."})
	want := []surface.Block{
		{Kind: surface.BlockHeader, Text: "2 calls wait for approval"},
		{Kind: surface.BlockText, Text: "May I?"},
		{Kind: surface.BlockContext, Text: "Approved: Bash."},
		{Kind: surface.BlockFields, Fields: []surface.Field{{Label: "command", Value: "253 characters"}, {Label: "timeout_seconds", Value: "60"}}},
		{Kind: surface.BlockContext, Text: approval.RequestLine(second, blocksNow)},
	}
	if !reflect.DeepEqual(d.Blocks, want) {
		t.Errorf("one over =\n%+v\nwant\n%+v", d.Blocks, want)
	}
	if got := asked(d); !reflect.DeepEqual(got, []string{"a2"}) {
		t.Errorf("one over asks %v, want a2 alone", got)
	}
	if got := asked(drawn(map[string]string{"a1": "Approved: Bash.", "a2": "Declined: Read."})); got != nil {
		t.Errorf("both over asks %v, want none", got)
	}
	// Written before it was kept: the whole prompt is over, as before.
	d = drawn(nil)
	if got := asked(d); got != nil {
		t.Errorf("no standing asks %v, want none", got)
	}
	if d.Blocks[2].Text != "Bash" || d.Blocks[4].Text != "Read" {
		t.Errorf("no standing draws %+v, want each request by its tool alone", d.Blocks)
	}
	if !p.Requests[0].Ask {
		t.Error("the stored prompt was changed")
	}
}

// A tap that settles a request redraws the prompt the tapped message showed,
// found by where it was posted in this channel. An answer typed, or a tap on
// a platform that names no message, asks nothing of the store; a message that
// showed no such prompt is none.
func TestATapFindsThePromptItSettles(t *testing.T) {
	t.Parallel()

	a := db.Approval{ID: uuid.New(), RootRunID: uuid.New()}
	ch := Channel{ID: uuid.New()}
	key := db.GetApprovalPromptParams{ChannelID: ch.ID, PostedRef: "C1:1.000001", RunID: a.RootRunID, ApprovalID: a.ID.String()}
	f := &inboxStore{prompts: map[db.GetApprovalPromptParams]db.GetApprovalPromptRow{
		key: {Text: "May I?", Detail: []byte(`{"said":"May I?"}`)},
	}}
	tapped := func(message string) chat {
		return chat{q: f, ch: ch, m: Delivery{Inbound: Inbound{Answer: &Answer{Message: message, Handle: json.RawMessage(`{"h":1}`)}}}}
	}

	got, err := tapped("C1:1.000001").promptOf(t.Context(), a)
	if err != nil || got == nil {
		t.Fatalf("promptOf = %+v, %v; want the stored prompt", got, err)
	}
	if got.Kind != "approval" || got.Text != "May I?" || string(got.Detail) != `{"said":"May I?"}` {
		t.Errorf("promptOf = %+v, want the stored prompt", got)
	}

	for name, c := range map[string]chat{
		"an answer typed":         {q: f, ch: ch},
		"a tap naming no message": tapped(""),
	} {
		f.promptAsks = 0
		if got, err := c.promptOf(t.Context(), a); err != nil || got != nil || f.promptAsks != 0 {
			t.Errorf("%s: %+v, %v, %d lookups; want nothing, and no lookup", name, got, err, f.promptAsks)
		}
	}
	for name, c := range map[string]chat{
		"another message":            tapped("C1:2.000002"),
		"the same message elsewhere": {q: f, ch: Channel{ID: uuid.New()}, m: tapped("C1:1.000001").m},
	} {
		if got, err := c.promptOf(t.Context(), a); err != nil || got != nil {
			t.Errorf("%s: %+v, %v; want none", name, got, err)
		}
	}
}
