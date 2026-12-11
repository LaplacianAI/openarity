package whatsapp

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

const surfaceRef = "6f1c2a8e-4b1d-4c55-9a3e-2f7b8c9d0e11:7"

func shownOut(t *testing.T, components, by string) gateway.Outbound {
	t.Helper()
	s, err := surface.Parse([]byte(components), nil)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := s.Message("call-1")
	if err != nil {
		t.Fatal(err)
	}
	return gateway.Outbound{
		ID: surfaceRef, Session: gateway.Session{Ref: "919876543210@s.whatsapp.net", Kind: gateway.SessionDirect},
		Kind: "event", Text: s.Plain(), InReplyTo: "M1",
		Surface: &gateway.Shown{Blocks: s.Blocks(), Message: msg, By: by},
	}
}

func choiceOf(label string, multi bool, options ...string) string {
	opts := make([]string, len(options))
	for i, o := range options {
		opts[i] = fmt.Sprintf(`{"label":%q,"value":"v%d"}`, o, i)
	}
	variant := "mutuallyExclusive"
	if multi {
		variant = "multipleSelection"
	}
	return fmt.Sprintf(`{"id":"pick","component":"ChoicePicker","label":%q,"variant":%q,"options":[%s]}`,
		label, variant, strings.Join(opts, ","))
}

// A surface is its words as WhatsApp text, then its choice of one as a
// single-choice poll named after the reply, its options the labels.
func TestASurfaceAsksItsChoiceByPoll(t *testing.T) {
	t.Parallel()

	in := `{"components":[{"id":"root","component":"Column","children":["t","pick"]},
	  {"id":"t","component":"Text","text":"Digest spent **41k** this week."},` + choiceOf("Pause Digest?", false, "Yes", "No") + `]}`
	ps := parts(t, shownOut(t, in, "researcher"))
	if len(ps) != 2 {
		t.Fatalf("%d parts, want the words and the poll: %+v", len(ps), ps)
	}
	if ps[0].Text != "researcher:\n\nDigest spent *41k* this week." || ps[0].Quote != "M1" || ps[0].Poll != nil {
		t.Errorf("words = %+v, want who showed it and the text in WhatsApp's marks, quoting", ps[0])
	}
	p := ps[1]
	if p.ID != surfaceRef+PollPart || p.Text != "" || p.Quote != "" || p.Poll == nil {
		t.Fatalf("poll part = %+v", p)
	}
	if p.Poll.Question != "Pause Digest?" || strings.Join(p.Poll.Options, ",") != "Yes,No" {
		t.Errorf("poll = %+v", p.Poll)
	}
}

// A surface that is only a choice is the poll alone, asking "Choose one"
// where it has no question.
func TestAChoiceAloneIsThePollAlone(t *testing.T) {
	t.Parallel()

	ps := parts(t, shownOut(t, `{"components":[`+strings.Replace(choiceOf("", false, "A", "B"), `"pick"`, `"root"`, 1)+`]}`, ""))
	if len(ps) != 1 || ps[0].Poll == nil || ps[0].Poll.Question != "Choose one" {
		t.Fatalf("parts = %+v, want only a poll asking Choose one", ps)
	}
}

// A choice of several is its numbered text, typed back: WhatsApp sends a
// vote on every tick, so a poll would settle on the first.
func TestAChoiceOfSeveralIsNumberedText(t *testing.T) {
	t.Parallel()

	ps := parts(t, shownOut(t, `{"components":[`+strings.Replace(choiceOf("Which?", true, "A", "B"), `"pick"`, `"root"`, 1)+`]}`, ""))
	if len(ps) != 1 || ps[0].Poll != nil || ps[0].Text != "Which?\n1. A\n2. B\nReply with the numbers you want." {
		t.Fatalf("parts = %+v, want the numbered text and no poll", ps)
	}
}

// A table is a code block, so its columns line up.
func TestATableIsACodeBlock(t *testing.T) {
	t.Parallel()

	in := `{"components":[{"id":"root","component":"Table","columns":["Agent","Spent"],"rows":[["Digest","41k"],["Scout","3k"]]}]}`
	ps := parts(t, shownOut(t, in, ""))
	if len(ps) != 1 || !strings.HasPrefix(ps[0].Text, "```\n") || !strings.HasSuffix(ps[0].Text, "\n```") || !strings.Contains(ps[0].Text, "Digest") {
		t.Fatalf("parts = %+v, want one code block", ps)
	}
}

// A poll's options are each their own: a repeated label is numbered, and one
// longer than an option holds is cut, so no two hash the same.
func TestAPollsOptionsAreEachTheirOwn(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("é", 150)
	in := `{"components":[` + strings.Replace(choiceOf("Which?", false, "Yes", "Yes", long, long+"x"), `"pick"`, `"root"`, 1) + `]}`
	p := parts(t, shownOut(t, in, ""))[0].Poll
	seen := map[string]bool{}
	for _, o := range p.Options {
		if seen[o] || utf8.RuneCountInString(o) > 100 {
			t.Errorf("option %q: repeated or over 100 characters", o)
		}
		seen[o] = true
	}
	if p.Options[0] != "Yes" || p.Options[1] != "Yes (2)" || !strings.HasSuffix(p.Options[3], "… (2)") {
		t.Errorf("options = %q", p.Options)
	}
}

// The longest question a choice may ask is the poll's whole, never cut: a
// label is 200 characters at most.
func TestTheLongestQuestionFitsAPoll(t *testing.T) {
	t.Parallel()

	q := strings.Repeat("é", 200)
	p := parts(t, shownOut(t, `{"components":[`+strings.Replace(choiceOf(q, false, "A", "B"), `"pick"`, `"root"`, 1)+`]}`, ""))[0].Poll
	if p.Question != q || utf8.RuneCountInString(p.Question) > pollQuestionMax {
		t.Errorf("question is %d characters, want the label whole and at most %d", utf8.RuneCountInString(p.Question), pollQuestionMax)
	}
}

// A surface that draws nothing is refused, not sent empty.
func TestASurfaceThatDrawsNothingIsRefused(t *testing.T) {
	t.Parallel()

	out := shownOut(t, `{"components":[{"id":"root","component":"Text","text":"x"}]}`, "")
	out.Surface = &gateway.Shown{}
	if reqs, err := replier(t).Reply(gateway.Channel{}, out, nil, time.Time{}); err == nil || len(reqs) != 0 {
		t.Errorf("Reply = %d parts, %v; want an error and nothing", len(reqs), err)
	}
}
