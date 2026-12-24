package mention

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

var (
	dharshini   = Named{Token: "@55293492875486", Name: "Dharshini", Handle: "@55293492875486"}
	byNumber    = Named{Token: "@919876543210", Name: "Dheekshitha", Handle: "@180204043514073"}
	numberAlone = Named{Token: "@919800000000"}
)

// A mention is shown by name and the handle to name them back by; one with
// no handle by name alone; one with no name by its handle; and a number with
// neither as someone, so no phone number is shown.
func TestAMentionIsShownByWhoItNames(t *testing.T) {
	for name, c := range map[string]struct {
		text  string
		named []Named
		want  string
	}{
		"name and handle":           {text: "ask @55293492875486 now", named: []Named{dharshini}, want: "ask Dharshini (@55293492875486) now"},
		"a number shown by its LID": {text: "ask @919876543210", named: []Named{byNumber}, want: "ask Dheekshitha (@180204043514073)"},
		"name alone":                {text: "ask @919876543210", named: []Named{{Token: "@919876543210", Name: "Dheekshitha"}}, want: "ask Dheekshitha"},
		"handle alone":              {text: "ask @919876543210", named: []Named{{Token: "@919876543210", Handle: "@180204043514073"}}, want: "ask @180204043514073"},
		"a number with neither":     {text: "ask @919800000000.", named: []Named{numberAlone}, want: "ask someone."},
		"both in one message": {
			text: "@55293492875486 and @919876543210?", named: []Named{dharshini, byNumber},
			want: "Dharshini (@55293492875486) and Dheekshitha (@180204043514073)?",
		},
		"a LID kept with no name": {
			text: "ask @55293492875486", named: []Named{{Token: "@55293492875486", Handle: "@55293492875486"}},
			want: "ask @55293492875486",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Show(c.text, Mentions(c.named)); got != c.want {
				t.Errorf("Show = %q; want %q", got, c.want)
			}
		})
	}
}

// A token that may be a phone number and that no kept mention names (past
// the cap, kept before mentions were, or kept in a form that does not read)
// is shown as someone. Anything that does not stand whole is left alone.
func TestANumberNoMentionNamesIsShownAsSomeone(t *testing.T) {
	for text, want := range map[string]string{
		"call @919876543210 now":                "call someone now",
		"@1111111@2222222":                      "someonesomeone",
		"sell @45000 and <@12345>":              "sell @45000 and <@12345>",
		"tag@1234567 and @5511999999999hello":   "tagsomeone and someonehello",
		"user@1234567.com":                      "user@1234567.com",
		"user@12345.com":                        "user@12345.com",
		"@1234 is a ticket":                     "@1234 is a ticket",
		"@919876543210x":                        "someonex",
		"ask @55293492875486 and @919876543210": "ask Dharshini (@55293492875486) and someone",
	} {
		if got := Show(text, Mentions{dharshini}); got != want {
			t.Errorf("Show(%q) = %q; want %q", text, got, want)
		}
	}
}

// What a message stores, read back: a corrupt or empty store fails closed,
// every number hidden.
func TestRenderFailsClosed(t *testing.T) {
	text := "ask @55293492875486 and @919876543210"
	for _, stored := range []string{"", "x", "null", "{", "[]", `[{"name":"x"}]`} {
		if got := Render(text, []byte(stored)); got != "ask someone and someone" {
			t.Errorf("Render(%q) = %q; want every number hidden", stored, got)
		}
	}
	if got := Render(text, Encode(Mentions{dharshini, byNumber})); got != "ask Dharshini (@55293492875486) and Dheekshitha (@180204043514073)" {
		t.Errorf("Render of what was kept = %q", got)
	}
}

// A token is replaced only where it stands whole: never inside a longer
// number, a word or an address.
func TestATokenIsReplacedOnlyWhereItStandsWhole(t *testing.T) {
	short := Named{Token: "@123", Name: "Asha"}
	for _, text := range []string{"@1234", "mail a@123", "@123x", "x@123", "é@123"} {
		if got := Show(text, Mentions{short}); got != text {
			t.Errorf("Show(%q) = %q; want it untouched", text, got)
		}
	}
	for text, want := range map[string]string{"@123": "Asha", "(@123)": "(Asha)", "@123, hi": "Asha, hi", "hi @123\n": "hi Asha\n"} {
		if got := Show(text, Mentions{short}); got != want {
			t.Errorf("Show(%q) = %q; want %q", text, got, want)
		}
	}
}

// Tokens right after one another are each replaced: a replacement is not a
// word the next token touches.
func TestAdjacentTokensAreEachReplaced(t *testing.T) {
	named := []Named{{Token: "@111", Name: "Asha"}, {Token: "@222"}}
	if got := Show("hi @111@222 x", Mentions(named)); got != "hi Ashasomeone x" {
		t.Errorf("Show = %q; want both replaced", got)
	}
}

// Where tokens share a start, the longest is tried first, and what a
// replacement says is never read again: a name holding a token stays as it
// is.
func TestTheLongestTokenWinsAndANameIsNotReadAgain(t *testing.T) {
	named := []Named{{Token: "@12", Name: "Short"}, {Token: "@12-3", Name: "Long"}}
	if got := Show("@12-3 @12", Mentions(named)); got != "Long Short" {
		t.Errorf("Show = %q; want the longest token first", got)
	}
	sly := []Named{{Token: "@111", Name: "call @222"}, {Token: "@222", Name: "Ravi"}}
	if got := Show("@111", Mentions(sly)); got != "call @222" {
		t.Errorf("Show = %q; want the name as it is, not read again", got)
	}
}

// What a message keeps: each mention whose token stands whole in the text,
// once per token, within TokenMax, at most KeptMax; a name made plain (no
// brackets or @, and none that is mostly a number); a handle only if it is
// @ and letters or digits. A mention with no name is kept too.
func TestWhatAMessageKeeps(t *testing.T) {
	long := "@" + strings.Repeat("9", TokenMax)
	text := "ask @55293492875486, @919876543210 and @777, not " + long
	got := Keep(text, []Named{
		{Token: "@55293492875486", Handle: "@55293492875486"},
		{Token: "@55293492875486", Name: "twice"},
		{Token: "@919876543210", Name: "Boss (@555)", Handle: "@1 2"},
		{Token: "@777", Name: "+91 98765 43210"},
		{Token: "@888", Name: "not in the text"},
		{Token: "@1234", Name: "inside a longer token"},
		{Token: long, Name: "too long"},
	})
	want := Mentions{
		{Token: "@55293492875486", Handle: "@55293492875486"},
		{Token: "@919876543210", Name: "Boss 555"},
		{Token: "@777"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Kept = %+v; want %+v", got, want)
	}
}

// Past KeptMax a mention is not kept, and if it may be a number it is shown
// as someone.
func TestMentionsPastTheCapAreShownAsSomeone(t *testing.T) {
	var many []Named
	var b strings.Builder
	for i := range KeptMax + 5 {
		n := Named{Token: fmt.Sprintf("@%d", 10000000+i), Name: "Ravi"}
		many = append(many, n)
		b.WriteString(n.Token + " ")
	}
	kept := Keep(b.String(), many)
	if len(kept) != KeptMax {
		t.Fatalf("kept %d; want %d", len(kept), KeptMax)
	}
	if shown := Show(b.String(), kept); strings.Contains(shown, "@100") || strings.Count(shown, "someone") != 5 {
		t.Errorf("shown %q; want those past the cap as someone, no number", shown)
	}
}

// InText finds a token only where it stands whole.
func TestInTextFindsOnlyAWholeToken(t *testing.T) {
	for text, want := range map[string]bool{"ask @123": true, "@123": true, "@1234 @123.": true, "@1234": false, "a@123": false, "": false} {
		if got := InText(text, "@123"); got != want {
			t.Errorf("InText(%q) = %v; want %v", text, got, want)
		}
	}
}

// What a message calls a bot is how a model reads its mention of that bot,
// and of no other: two of a channel's bots read one stored message.
func TestAMessageCallsABotByTheNameItIsReadBy(t *testing.T) {
	t.Parallel()

	dev, eu, off := uuid.New(), uuid.New(), uuid.New()
	text := "<@U0> <@U1> <@U1|dev> <@U2> <@U3> <@U4>"
	stored := Encode(Keep(text, []Named{
		{Token: "<@U0>", Name: "devops", At: true, Bot: uuid.New()},
		{Token: "<@U1>", Name: "dev", At: true, Bot: dev},
		{Token: "<@U1|dev>", Name: "dev", At: true, Bot: dev},
		{Token: "<@U2>", Name: "Reviewer (EU)", At: true, Bot: eu},
		{Token: "<@U3>", Name: "+91 98765 43210", At: true, Bot: off},
		{Token: "<@U4>", Name: "dev", At: true, Person: true},
	}))
	if got := Render(text, stored); got != "@devops @dev @dev @Reviewer EU someone @dev (person)" {
		t.Fatalf("read as %q", got)
	}
	for bot, want := range map[uuid.UUID]string{dev: "@dev", eu: "@Reviewer EU", off: "", uuid.New(): "", uuid.Nil: ""} {
		if got := Called(stored, bot); got != want {
			t.Errorf("bot %s is called %q, want %q", bot, got, want)
		}
	}
	for _, none := range [][]byte{nil, []byte(`[]`), []byte(`{`), []byte(`[{"token":"<@U1>","name":"dev","at":true}]`)} { // the last from before bots were kept
		if got := Called(none, dev); got != "" {
			t.Errorf("Called(%s) = %q, want none", none, got)
		}
	}
}

// Kept mentions read back as they were written; none encodes as nil, which
// the row keeps as [].
func TestWhatAMessageKeepsReadsBack(t *testing.T) {
	named := []Named{dharshini, byNumber, {Token: "<@U1>", Name: "scout", At: true, Bot: uuid.New()}}
	if got := decode(Encode(Mentions(named))); !slices.Equal(got, Mentions(named)) {
		t.Errorf("read back %+v; want %+v", got, named)
	}
	if Encode(nil) != nil {
		t.Error("none encodes as something; want nil")
	}
}

// A name holding a phone number's digits in a row, spaces and + - . between
// them aside, is no name; a name with a few digits is kept. Another person's
// name of "you" is no name: "you" is the account's alone.
func TestANameThatHoldsANumberOrPosesAsYouIsNoName(t *testing.T) {
	text := "@1001 @1002 @1003 @1004 @1005 @1006"
	got := Keep(text, []Named{
		{Token: "@1001", Name: "Alexander Hamilton 9876543210"},
		{Token: "@1002", Name: "Asha +91 98765-43210"},
		{Token: "@1003", Name: "Bob 12345"},
		{Token: "@1004", Name: "Agent 007"},
		{Token: "@1005", Name: "You"},
		{Token: "@1006", Self: true},
	})
	want := Mentions{
		{Token: "@1001"},
		{Token: "@1002"},
		{Token: "@1003", Name: "Bob 12345"},
		{Token: "@1004", Name: "Agent 007"},
		{Token: "@1005"},
		{Token: "@1006", Self: true},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Keep = %+v; want %+v", got, want)
	}
	if shown := Show(text, got); shown != "someone someone Bob 12345 Agent 007 someone you" {
		t.Errorf("Show = %q", shown)
	}
}

// What shows as nothing, and a mark drawn on a digit, neither splits a
// number nor makes "you" another word: a name kept with its joiners still
// cannot carry a number in or pose as the account.
func TestANameKeptAsWrittenStillCannotHoldANumberOrPoseAsYou(t *testing.T) {
	for _, name := range []string{
		"Asha 98765\u200b43210", "Asha 98765\u200d43210", "Asha 9\ufe0f8765 43210",
		"Asha 98765\u0301 43210", "Asha 98765\u2060 43210",
		"Y\u200bou", "y\u200do\u200du", "\uff39\uff4f\uff55", "(you)",
	} {
		if got := Keep("@1001", []Named{{Token: "@1001", Name: name}}); len(got) != 1 || got[0].Name != "" {
			t.Errorf("Keep(%q) = %+v, want no name", name, got)
		}
	}
	for _, name := range []string{"نیم\u200cرخ", "Dev 👩\u200d💻", "Agent 007", "Yousef"} {
		if got := Keep("@1001", []Named{{Token: "@1001", Name: name}}); len(got) != 1 || got[0].Name != name {
			t.Errorf("Keep(%q) = %+v, want the name as written", name, got)
		}
	}
}

// A mention is shown by its name as names.Name has it, whenever it was kept:
// nothing in it that hides text, and by its handle when nothing of it shows.
func TestAMentionsNameIsShownWithNothingHidden(t *testing.T) {
	kept := Mentions{
		{Token: "@1001", Name: "Raj\U000E0069\u202ex", Handle: "@1"},
		{Token: "@1002", Name: "\U000E0041\u2800", Handle: "@2"},
	}
	if got := Show("@1001 @1002", kept); got != "Rajx (@1) @2" {
		t.Errorf("Show = %q", got)
	}
}

// Keep reads no more than readMax mentions of one message.
func TestKeepReadsABoundedNumberOfMentions(t *testing.T) {
	var named []Named
	for range readMax + 50 {
		named = append(named, Named{Token: "@absent"})
	}
	named = append(named, Named{Token: "@here", Name: "Asha"})
	if got := Keep("hi @here", named); len(got) != 0 {
		t.Errorf("Keep = %+v; want nothing read past readMax", got)
	}
}

// A handle is shown as the provider gave it: only the provider can tell a
// number from an id, so a handle of digits is its word that it is no phone
// number (the WhatsApp holder gives a LID, never a number).
func TestAHandleOfDigitsIsTheProvidersWord(t *testing.T) {
	kept := Keep("ask @55293492875486", []Named{{Token: "@55293492875486", Handle: "@55293492875486"}})
	if got := Show("ask @55293492875486", kept); got != "ask @55293492875486" {
		t.Errorf("Show = %q; want the handle as given", got)
	}
}

// Show takes time in proportion to the text, not to the square of the
// tokens in it: 20,000 distinct numbers render quickly.
func TestShowIsLinearInTheText(t *testing.T) {
	var b strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&b, "@%d ", 90000000+i)
	}
	text := b.String()
	start := time.Now()
	shown := Show(text, Mentions{dharshini})
	if took := time.Since(start); took > 500*time.Millisecond {
		t.Errorf("Show took %v for %d bytes; want well under a second", took, len(text))
	}
	if strings.Count(shown, "someone") != 20000 {
		t.Errorf("hid %d; want every number hidden", strings.Count(shown, "someone"))
	}
}

// A token in brackets of its own, as Slack writes one, is shown as @ and the
// name whatever touches it, and never as the account in it.
func TestABracketedTokenIsShownByName(t *testing.T) {
	t.Parallel()
	named := []Named{{Token: "<@U1>", Name: "Priya", At: true}, {Token: "<@U12|raj>", At: true}, {Token: "<@U2>", Name: "scout", At: true}, {Token: "<@U3>", Name: "scout", At: true, Person: true}, {Token: "<@U4>", At: true, Person: true}, {Token: "<@U5>", Name: "raj@acme.test", At: true}, {Token: "<@U6>", Name: "Raj (raj@acme.test)", At: true}}
	for in, want := range map[string]string{
		"<@U1> ok?":             "@Priya ok?",
		"ask<@U1>now":           "ask@Priyanow",
		"<@U2> or <@U3>, <@U4>": "@scout or @scout (person), someone",
		"<@U5> <@U6>":           "someone someone",
		"<@U2><@U1>":            "@scout@Priya",
		"<@U12|raj> can":        "someone can",
		"a < b, <@U9> left":     "a < b, someone left",
		"<@W9|" + strings.Repeat("l", 2*TokenMax) + ">, <@U9|x<@U1>": "someone, <@U9|x@Priya",
		"<@u9> <@U> <@U9 <#C1>": "<@u9> <@U> <@U9 <#C1>",
	} {
		if got := Show(in, Keep(in, named)); got != want {
			t.Errorf("Show(%q) = %q, want %q", in, got, want)
		}
		if got := Render(in, Encode(Keep(in, named))); got != want {
			t.Errorf("Render(%q) = %q, want %q", in, got, want)
		}
	}
}
