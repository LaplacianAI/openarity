package telegram_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

const surfaceRef = "6f1c2a8e-4b1d-4c55-9a3e-2f7b8c9d0e11:7"

var escapedTwice = regexp.MustCompile(`(^|[^\\])(\\\\)*\\&lt;`)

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
	return surfaceOut(&gateway.Shown{Blocks: s.Blocks(), Message: msg, By: by})
}

// surfaceOut is a step that shows sh, as the gateway hands it to Reply.
func surfaceOut(sh *gateway.Shown) gateway.Outbound {
	out := outbound("4242", "the surface as text")
	out.ID, out.Kind, out.InReplyTo = surfaceRef, "event", ""
	out.Surface = sh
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
	want := "_researcher_\n\nSpend &lt;b>this&lt;/b> week\n\n```\nAgent   Spent\n------  -----\nTriage  12\nDigest  41k\n```\n\nPause Digest\\?"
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

// A choice of several is numbered text answered by typing, how to answer
// apart from the list: Telegram has no checkboxes. Words alone draw no
// keyboard, and a choice with no question still says what the buttons are
// for.
func TestOnlyAChoiceOfOneIsTapped(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		components string
		markdown   string
		keyboard   bool
	}{
		"several": {
			`{"components":[{"id":"root","component":"ChoicePicker","label":"Which?","variant":"multipleSelection",
		  "options":[{"label":"A","value":"a"},{"label":"B","value":"b"}]}]}`,
			"Which\\?\n\n1. A\n2. B\n\nReply with the numbers you want.", false,
		},
		"several, no question": {
			`{"components":[{"id":"root","component":"ChoicePicker","variant":"multipleSelection",
		  "options":[{"label":"A","value":"a"},{"label":"B","value":"b"}]}]}`,
			"1. A\n2. B\n\nReply with the numbers you want.", false,
		},
		"words":       {`{"components":[{"id":"root","component":"Text","text":"Done."}]}`, "Done.", false},
		"no question": {`{"components":[{"id":"root","component":"ChoicePicker","options":[{"label":"A","value":"a"},{"label":"B","value":"b"}]}]}`, "Choose one:", true},
	} {
		t.Run(name, func(t *testing.T) {
			b := replyKeyboard(t, shownOut(t, tc.components, ""))[0]
			if b.RichMessage.Markdown != tc.markdown || (b.ReplyMarkup != nil) != tc.keyboard {
				t.Errorf("sent %q, keyboard %+v", b.RichMessage.Markdown, b.ReplyMarkup)
			}
		})
	}
}

// A delegate's name, a choice's question and its options are words, never
// Markdown or HTML: each character reads as itself. A < is written as &lt; by
// escapeWords alone, so no raw tag reaches Telegram and none shows as "&lt;".
func TestLabelsAndNamesAreWords(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		components, by, want string
	}{
		"a delegate's name": {
			`{"components":[{"id":"root","component":"Text","text":"x"}]}`, "re_search*er<1>",
			`_re\_search\*er&lt;1\>_` + "\n\nx",
		},
		"a question": {
			`{"components":[{"id":"root","component":"ChoicePicker","label":"*Pause* <b>Digest</b>?",
		  "options":[{"label":"A","value":"a"},{"label":"B","value":"b"}]}]}`, "",
			`\*Pause\* &lt;b\>Digest&lt;\/b\>\?`,
		},
		"options of several": {
			`{"components":[{"id":"root","component":"ChoicePicker","variant":"multipleSelection",
		  "options":[{"label":"_a_","value":"a"},{"label":"[b](http://x)","value":"b"}]}]}`, "",
			"1. \\_a\\_\n2. \\[b\\]\\(http\\:\\/\\/x\\)\n\nReply with the numbers you want.",
		},
		"a backslash before <": {
			`{"components":[{"id":"root","component":"Text","text":"x"}]}`, `a\<b`,
			`_a\\&lt;b_` + "\n\nx",
		},
		"a < between backticks": {
			`{"components":[{"id":"root","component":"Text","text":"x"}]}`, "a`<foo>`b",
			"_a\\`&lt;foo\\>\\`b_\n\nx",
		},
		"a typed entity": {
			`{"components":[{"id":"root","component":"ChoicePicker","label":"Tom &lt; Jerry",
			  "options":[{"label":"A","value":"a"},{"label":"B","value":"b"}]}]}`, "",
			`Tom \&lt\; Jerry`,
		},
		"a < in an option of several": {
			`{"components":[{"id":"root","component":"ChoicePicker","variant":"multipleSelection",
			  "options":[{"label":"x<y","value":"a"},{"label":"` + "`<b>`" + `","value":"b"}]}]}`, "",
			"1. x&lt;y\n2. \\`&lt;b\\>\\`\n\nReply with the numbers you want.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := replyKeyboard(t, shownOut(t, tc.components, tc.by))[0]
			if b.RichMessage.Markdown != tc.want {
				t.Errorf("sent %q, want %q", b.RichMessage.Markdown, tc.want)
			}
			// An odd run of backslashes before &lt; escapes its &, and the
			// reader sees "&lt;"; an even run is backslashes, then a <.
			if escapedTwice.MatchString(b.RichMessage.Markdown) {
				t.Errorf("a < escaped twice shows as &lt;: %q", b.RichMessage.Markdown)
			}
			if strings.Contains(b.RichMessage.Markdown, "<") {
				t.Errorf("a raw < reached Telegram: %q", b.RichMessage.Markdown)
			}
		})
	}
}

// At the most a surface holds, twelve options and the largest sequence, each
// button's data is within Telegram's 64 bytes, and an option's label longer
// than a button holds is cut, its data still its own.
func TestAKeyboardStaysWithinTelegramsLimits(t *testing.T) {
	t.Parallel()

	var opts []string
	for i := range 12 {
		label := fmt.Sprintf("Option %d", i)
		if i < 2 {
			label = strings.Repeat("é", 70) + fmt.Sprint(i)
		}
		opts = append(opts, fmt.Sprintf(`{"label":%q,"value":"v%d"}`, label, i))
	}
	out := shownOut(t, `{"components":[{"id":"root","component":"ChoicePicker","label":"Pick","options":[`+strings.Join(opts, ",")+`]}]}`, "")
	out.ID = strings.Split(surfaceRef, ":")[0] + ":2147483647"
	rows := replyKeyboard(t, out)[0].ReplyMarkup.InlineKeyboard
	if len(rows) != 12 {
		t.Fatalf("%d rows, want 12", len(rows))
	}
	for i, row := range rows {
		if n := len(row[0].CallbackData); n > 64 {
			t.Errorf("row %d: callback_data is %d bytes", i, n)
		}
		if n := len([]rune(row[0].Text)); n > 64 {
			t.Errorf("row %d: button text is %d characters", i, n)
		}
	}
	if a, b := rows[0][0], rows[1][0]; a.Text != b.Text || a.CallbackData == b.CallbackData || !strings.HasSuffix(a.Text, "…") {
		t.Errorf("two long labels sharing a prefix: %+v, %+v; want the same cut text and their own data", a, b)
	}
}

// A surface too long for one message is several, in order, and only the last
// carries the keyboard, under the question.
func TestALongSurfaceCarriesItsKeyboardOnTheLastMessage(t *testing.T) {
	t.Parallel()

	var kids, comps []string
	for i := range 20 {
		kids = append(kids, fmt.Sprintf(`"t%d"`, i))
		comps = append(comps, fmt.Sprintf(`{"id":"t%d","component":"Text","text":%q}`, i, strings.Repeat("word ", 399)))
	}
	in := `{"components":[{"id":"root","component":"Column","children":[` + strings.Join(kids, ",") + `,"pick"]},` +
		strings.Join(comps, ",") + `,{"id":"pick","component":"ChoicePicker","label":"Pause Digest?","options":[{"label":"Yes","value":"y"},{"label":"No","value":"n"}]}]}`
	bodies := replyKeyboard(t, shownOut(t, in, ""))
	if len(bodies) < 2 {
		t.Fatalf("%d messages, want several", len(bodies))
	}
	for i, b := range bodies {
		last := i == len(bodies)-1
		if (b.ReplyMarkup != nil) != last {
			t.Errorf("message %d of %d: keyboard %v", i+1, len(bodies), b.ReplyMarkup != nil)
		}
		if last && !strings.HasSuffix(b.RichMessage.Markdown, `Pause Digest\?`) {
			t.Errorf("the last message ends %q, want the question above its buttons", b.RichMessage.Markdown[max(0, len(b.RichMessage.Markdown)-30):])
		}
	}
}

// The first tap on a choice settles as an approval tap does: the keyboard is
// taken away, the chat is told who chose what, and the press is answered.
func TestAChoiceSettlesOnTelegram(t *testing.T) {
	t.Parallel()

	names, bodies := methods(t, noticeOf(gateway.ReplyNotice{Handle: tapHandle(), Settled: true}, "Asha chose No for “Pause Digest?”."))
	if strings.Join(names, ",") != "editMessageReplyMarkup,sendRichMessage,answerCallbackQuery" {
		t.Fatalf("methods %v", names)
	}
	if !strings.Contains(string(bodies[1]), "Asha chose No for “Pause Digest?”.") {
		t.Errorf("the chat was told %s", bodies[1])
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
		"no position":            "c:" + surfaceRef,
		"a padded position":      "c:" + surfaceRef + ":01",
		"a signed position":      "c:" + surfaceRef + ":+1",
		"a negative one":         "c:" + surfaceRef + ":-1",
		"a padded sequence":      "c:" + run + ":07:1",
		"an upper-case run":      "c:" + strings.ToUpper(run) + ":7:1",
		"no run":                 "c:not-a-uuid:7:1",
		"more after":             "c:" + surfaceRef + ":1:2",
		"another letter":         "x:" + surfaceRef + ":1",
		"a position past an int": "c:" + surfaceRef + ":99999999999999999999",
		"a sequence past an int": "c:" + run + ":99999999999999999999:1",
	} {
		t.Run(name, func(t *testing.T) {
			res, err := telegramParse(tapBody(data))
			if err != nil || len(res.Messages) != 0 {
				t.Errorf("Parse = %+v, %v; want nothing", res, err)
			}
		})
	}
}

// A table too long for one message is cut between its rows, each piece its
// own code block, so no message opens a fence another closes, and every row
// arrives once. 50 rows of 8 cells of 100 is about 42,000 characters, over
// the 32,768 one rich message holds, and under the 48 KiB a surface may be.
func TestASplitTableKeepsEachPieceInACodeBlock(t *testing.T) {
	t.Parallel()

	cell := strings.Repeat("x", 100)
	cols, row := make([]string, 8), make([]string, 8)
	for i := range cols {
		cols[i], row[i] = fmt.Sprintf("%q", fmt.Sprint("c", i)), fmt.Sprintf("%q", cell)
	}
	rows := make([]string, 50)
	for i := range rows {
		rows[i] = "[" + strings.Join(row, ",") + "]"
	}
	in := `{"components":[{"id":"root","component":"Table","columns":[` + strings.Join(cols, ",") + `],"rows":[` + strings.Join(rows, ",") + `]}]}`
	bodies := replyKeyboard(t, shownOut(t, in, ""))
	if len(bodies) < 2 {
		t.Fatalf("%d messages, want the table cut", len(bodies))
	}
	seen := 0
	for i, b := range bodies {
		md := b.RichMessage.Markdown
		if !strings.HasPrefix(md, "```") || !strings.HasSuffix(md, "```") || strings.Count(md, "```")%2 != 0 {
			t.Errorf("message %d of %d is not one whole code block: starts %q, ends %q", i+1, len(bodies), md[:min(20, len(md))], md[max(0, len(md)-20):])
		}
		if n := utf8.RuneCountInString(md); n > 32768 {
			t.Errorf("message %d of %d is %d characters", i+1, len(bodies), n)
		}
		seen += strings.Count(md, cell)
	}
	if seen != 50*8 {
		t.Errorf("%d cells arrived, want %d", seen, 50*8)
	}
}

// A surface that draws to nothing, which show never stores, is refused rather
// than sent as an empty message.
func TestASurfaceThatDrawsNothingIsNotSent(t *testing.T) {
	t.Parallel()

	if reqs, err := replier().Reply(gateway.Channel{}, surfaceOut(&gateway.Shown{}), creds(), receivedAt); err == nil || len(reqs) != 0 {
		t.Errorf("Reply = %d requests, %v; want an error and nothing sent", len(reqs), err)
	}
}
