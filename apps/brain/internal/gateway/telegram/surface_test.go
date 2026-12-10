package telegram_test

import (
	"fmt"
	"strings"
	"testing"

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
	out := outbound("4242", "the surface as text")
	out.ID, out.Kind, out.InReplyTo = surfaceRef, "event", ""
	out.Surface = &gateway.Shown{Blocks: s.Blocks(), Message: msg, By: by}
	return out
}

// A surface is one rich message: who showed it, its words, a table set in a
// code block so its columns line up, and a choice of one as a button per
// option, each naming the surface and its option's position.
func TestASurfaceIsDrawnWithItsChoiceOnAKeyboard(t *testing.T) {
	t.Parallel()

	bodies := replyKeyboard(t, shownOut(t, `{"components":[
	  {"id":"root","component":"Column","children":["h","t","pick"]},
	  {"id":"h","component":"Text","text":"Spend <b>this</b> week"},
	  {"id":"t","component":"Table","columns":["Agent","Spent"],"rows":[["Triage","12"],["Digest","41k"]]},
	  {"id":"pick","component":"ChoicePicker","label":"Pause Digest?","options":[{"label":"Yes","value":"y"},{"label":"No","value":"n"}]}
	]}`, "researcher"))
	if len(bodies) != 1 {
		t.Fatalf("%d messages, want one", len(bodies))
	}
	b := bodies[0]
	want := "researcher:\n\nSpend &lt;b>this&lt;/b> week\n\n```\nAgent   Spent\n------  -----\nTriage  12\nDigest  41k\n```\n\nPause Digest?"
	if b.RichMessage.Markdown != want {
		t.Errorf("markdown\n%s\nwant\n%s", b.RichMessage.Markdown, want)
	}
	if b.ReplyMarkup == nil || len(b.ReplyMarkup.InlineKeyboard) != 2 {
		t.Fatalf("keyboard %+v, want a row per option", b.ReplyMarkup)
	}
	for i, label := range []string{"Yes", "No"} {
		row := b.ReplyMarkup.InlineKeyboard[i]
		if len(row) != 1 || row[0].Text != label || row[0].CallbackData != fmt.Sprintf("c:%s:%d", surfaceRef, i) {
			t.Errorf("row %d = %+v", i, row)
		}
		if n := len(row[0].CallbackData); n > 64 {
			t.Errorf("callback_data is %d bytes, over Telegram's 64", n)
		}
	}
}

// A choice of several is its numbered text, answered by typing: Telegram has
// no checkboxes. Words alone draw no keyboard, and a choice with no question
// still says what the buttons are for.
func TestOnlyAChoiceOfOneIsTapped(t *testing.T) {
	t.Parallel()

	multi := replyKeyboard(t, shownOut(t, `{"components":[{"id":"root","component":"ChoicePicker","label":"Which?","variant":"multipleSelection",
	  "options":[{"label":"A","value":"a"},{"label":"B","value":"b"}]}]}`, ""))
	if multi[0].ReplyMarkup != nil || multi[0].RichMessage.Markdown != "Which?\n1. A\n2. B\nReply with the numbers you want." {
		t.Errorf("several: %q, keyboard %+v", multi[0].RichMessage.Markdown, multi[0].ReplyMarkup)
	}
	words := replyKeyboard(t, shownOut(t, `{"components":[{"id":"root","component":"Text","text":"Done."}]}`, ""))
	if words[0].ReplyMarkup != nil || words[0].RichMessage.Markdown != "Done." {
		t.Errorf("words: %q, keyboard %+v", words[0].RichMessage.Markdown, words[0].ReplyMarkup)
	}
	bare := replyKeyboard(t, shownOut(t, `{"components":[{"id":"root","component":"ChoicePicker","options":[{"label":"A","value":"a"},{"label":"B","value":"b"}]}]}`, ""))
	if bare[0].ReplyMarkup == nil || bare[0].RichMessage.Markdown != "Choose one:" {
		t.Errorf("no question: %q", bare[0].RichMessage.Markdown)
	}
}

// A step with no surface is sent as its words, as before.
func TestAStepWithNoSurfaceIsItsText(t *testing.T) {
	t.Parallel()

	out := outbound("4242", "Checking the logs now.")
	out.Kind = "event"
	bodies := replyKeyboard(t, out)
	if bodies[0].RichMessage.Markdown != "Checking the logs now." || bodies[0].ReplyMarkup != nil {
		t.Errorf("sent %+v", bodies[0])
	}
}

// A tap on an option is a Choice naming the surface and the position, with
// the handle to settle it where it was made; the gateway writes the words.
func TestATapOnAnOptionIsAChoice(t *testing.T) {
	t.Parallel()

	res, err := telegramParse(tapBody("c:" + surfaceRef + ":1"))
	if err != nil || len(res.Messages) != 1 {
		t.Fatalf("Parse = %+v, %v", res, err)
	}
	in := res.Messages[0]
	if in.Answer != nil || in.Choice == nil || in.Choice.Surface != surfaceRef || len(in.Choice.Options) != 1 || in.Choice.Options[0] != 1 {
		t.Fatalf("tap = %+v %+v", in.Answer, in.Choice)
	}
	if !strings.Contains(string(in.Choice.Handle), `"query":"4417709230112"`) || in.ExternalID != "callback:4417709230112" {
		t.Errorf("handle %s, id %s", in.Choice.Handle, in.ExternalID)
	}
	if err := in.Validate(); err != nil {
		t.Errorf("Validate: %v", err)
	}
}

// Only exactly what the keyboard writes is a choice: anything else a client
// that is not Telegram's could send is nothing.
func TestAnOptionsDataIsReadExactly(t *testing.T) {
	t.Parallel()

	run := strings.Split(surfaceRef, ":")[0]
	for name, data := range map[string]string{
		"no position":       "c:" + surfaceRef,
		"a padded position": "c:" + surfaceRef + ":01",
		"a signed position": "c:" + surfaceRef + ":+1",
		"a negative one":    "c:" + surfaceRef + ":-1",
		"a padded sequence": "c:" + run + ":07:1",
		"an upper-case run": "c:" + strings.ToUpper(run) + ":7:1",
		"no run":            "c:not-a-uuid:7:1",
		"more after":        "c:" + surfaceRef + ":1:2",
		"another letter":    "x:" + surfaceRef + ":1",
	} {
		t.Run(name, func(t *testing.T) {
			res, err := telegramParse(tapBody(data))
			if err != nil || len(res.Messages) != 0 {
				t.Errorf("Parse = %+v, %v; want nothing", res, err)
			}
		})
	}
}
