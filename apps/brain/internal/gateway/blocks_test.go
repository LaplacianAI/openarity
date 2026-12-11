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
// Text alone.
func TestADelegatesWordsCarryItsName(t *testing.T) {
	t.Parallel()

	got := saidBlocks("researcher", "researcher: researcher: found it")
	want := []surface.Block{{Kind: surface.BlockContext, Text: "researcher"}, {Kind: surface.BlockText, Text: "researcher: found it"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("blocks = %+v, want %+v", got, want)
	}
	if got := saidBlocks("", "found it"); got != nil {
		t.Errorf("the run answering's words = %+v, want none", got)
	}
}

// What is stored on a reply becomes its blocks as it is sent: a prompt with
// its words apart, a delegate's step by its name. A step that shows a
// surface is the surface, and a step with no detail is words.
func TestARepliesBlocksAreReadFromItsDetail(t *testing.T) {
	t.Parallel()

	prompt, _ := json.Marshal(approval.Prompt{Said: "May I?", Requests: []approval.PromptRequest{bashRequest(true)}})
	out := Outbound{Kind: "approval", Text: "May I?\n\nfooter"}
	if err := withDetail(&out, prompt); err != nil || out.Prompt == nil || len(out.Blocks) == 0 || out.Blocks[1].Text != "May I?" {
		t.Fatalf("approval: %v, %+v", err, out)
	}

	out = Outbound{Kind: "event", Text: "researcher: found it"}
	if err := withDetail(&out, []byte(`{"by":"researcher"}`)); err != nil || out.Surface != nil || len(out.Blocks) != 2 {
		t.Fatalf("a delegate's words: %v, %+v", err, out)
	}

	out = Outbound{Kind: "event", Text: "found it"}
	if err := withDetail(&out, nil); err != nil || out.Blocks != nil {
		t.Errorf("words alone: %v, %+v", err, out)
	}
}

// A settling notice's original is read as the reply was: an approval's
// blocks, or a surface. One that no longer reads is not drawn, so the
// platform falls back to the words it was handed.
func TestASettledNoticeReadsItsOriginal(t *testing.T) {
	t.Parallel()

	prompt, _ := json.Marshal(approval.Prompt{Said: "May I?", Requests: []approval.PromptRequest{bashRequest(true)}})
	n, _ := json.Marshal(ReplyNotice{Settled: true, Original: &Settled{Kind: "approval", Text: "May I?", Detail: prompt}})
	out := Outbound{Kind: "notice", Text: "Approved: Bash."}
	if err := withDetail(&out, n); err != nil || out.Notice.Drawn == nil || out.Notice.Drawn.Blocks == nil {
		t.Fatalf("notice: %v, %+v", err, out.Notice)
	}

	for name, o := range map[string]*Settled{
		"a prompt that does not read": {Kind: "approval", Text: "x", Detail: []byte(`{"requests":7}`)},
		"another kind":                {Kind: "answer", Text: "x"},
	} {
		n, _ := json.Marshal(ReplyNotice{Settled: true, Original: o})
		out := Outbound{Kind: "notice"}
		if err := withDetail(&out, n); err != nil || out.Notice.Drawn != nil {
			t.Errorf("%s: %v, drawn %+v; want none", name, err, out.Notice.Drawn)
		}
	}
}

// A tap that settles a request redraws the prompt that asked it, found by
// the request; an answer typed redraws nothing, and a prompt gone is none.
func TestATapFindsThePromptItSettles(t *testing.T) {
	t.Parallel()

	a := db.Approval{ID: uuid.New(), RootRunID: uuid.New()}
	f := &inboxStore{prompts: map[string]db.GetApprovalPromptRow{
		a.RootRunID.String() + "/" + a.ID.String(): {Text: "May I?", Detail: []byte(`{"said":"May I?"}`)},
	}}
	c := chat{q: f}
	tapped := ReplyNotice{Handle: json.RawMessage(`{"h":1}`), Settled: true}

	got, err := c.promptOf(t.Context(), tapped, a)
	if err != nil || got == nil || got.Kind != "approval" || got.Text != "May I?" || string(got.Detail) != `{"said":"May I?"}` {
		t.Fatalf("promptOf = %+v, %v; want the stored prompt", got, err)
	}
	if got, err := c.promptOf(t.Context(), ReplyNotice{Settled: true}, a); err != nil || got != nil {
		t.Errorf("a typed answer: %+v, %v; want nothing to redraw", got, err)
	}
	gone := db.Approval{ID: uuid.New(), RootRunID: a.RootRunID}
	if got, err := c.promptOf(t.Context(), tapped, gone); err != nil || got != nil {
		t.Errorf("a prompt gone: %+v, %v; want none", got, err)
	}
}
