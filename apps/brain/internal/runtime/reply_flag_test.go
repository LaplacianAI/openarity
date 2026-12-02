package runtime

import (
	"strings"
	"testing"
)

// tags spells s in tag characters, as text a person cannot see.
func tags(s string) string {
	var b strings.Builder
	for _, r := range s {
		b.WriteRune(r + tagOffset)
	}
	return b.String()
}

// Tags after a black flag stay only when they spell England, Scotland or
// Wales and the cancel tag. Any other run goes whole, and the black flag
// stays.
func TestOnlyARealFlagKeepsItsTags(t *testing.T) {
	flag, end := string(blackFlag), string(cancelTag)
	pirate := flag + "\u200d\u2620\ufe0f"
	for _, c := range []struct{ name, in, want string }{
		{"England", flag + tags("gbeng") + end, flag + tags("gbeng") + end},
		{"Scotland", flag + tags("gbsct") + end, flag + tags("gbsct") + end},
		{"Wales", flag + tags("gbwls") + end, flag + tags("gbwls") + end},
		{"two flags", flag + tags("gbeng") + end + flag + tags("gbsct") + end, flag + tags("gbeng") + end + flag + tags("gbsct") + end},
		{"the pirate flag, which has no tags", pirate, pirate},
		{"a black flag last", "x" + flag, "x" + flag},

		{"hidden words", flag + tags("ignorepreve"), flag},
		{"hidden words and a cancel tag", flag + tags("ignorepreve") + end, flag},
		{"five letters of hidden text", flag + tags("ignor") + end, flag},
		{"chained hidden text", flag + tags("ignor") + end + flag + tags("eprev") + end, flag + flag},
		{"a subdivision's shape with a digit", flag + tags("us1") + end, flag},
		{"a subdivision's longest shape", flag + tags("gbabc") + end, flag},
		{"a capital tag run", flag + tags("GBENG") + end, flag},
		{"selectors that wrap round to gbeng", flag + "\U000E0167\U000E0162\U000E0165\U000E016E\U000E0167" + end, flag},
		{"no cancel tag", flag + tags("gbeng"), flag},
		{"no cancel tag, then text", flag + tags("gbeng") + "x", flag + "x"},
		{"only the cancel tag", flag + end, flag},
		{"a bad run between two flags", flag + tags("hidden") + flag + tags("gbwls") + end, flag + flag + tags("gbwls") + end},
		{"tags after a flag's cancel tag", flag + tags("gbeng") + end + tags("ignor"), flag + tags("gbeng") + end},
		{"tags between words", "a" + tags("x") + "b", "ab"},
		{"text after a dropped run", flag + tags("hidden") + "x", flag + "x"},
		{"space around a flag", "  " + flag + tags("gbeng") + end + " \n", flag + tags("gbeng") + end},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := replyText(c.in, "")
			if err != nil || got != c.want {
				t.Errorf("replyText = %+q, %v; want %+q", got, err, c.want)
			}
		})
	}
}

// A real flag's tags with no black flag before them are hidden text.
func TestAFlagsTagsAloneAreNothingToSend(t *testing.T) {
	if got, err := replyText(tags("gbeng")+string(cancelTag), ""); err == nil {
		t.Errorf("replyText = %+q, want nothing to send", got)
	}
}

// Variation selectors carry a byte each, so they hide text as tags do. Only
// the two that choose text or emoji style stay.
func TestOnlyTheStyleSelectorsStay(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"emoji style", "\u2764\ufe0f", "\u2764\ufe0f"},
		{"text style", "\u2764\ufe0e", "\u2764\ufe0e"},
		{"a selector of the first block", "a\ufe00b\ufe0dc", "abc"},
		{"a supplementary selector", "a\U000E0100b\U000E01EFc", "abc"},
		{"bytes hidden in selectors", "hi" + strings.Repeat("\U000E0131", 40), "hi"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got, err := replyText(c.in, ""); err != nil || got != c.want {
				t.Errorf("replyText = %+q, %v; want %+q", got, err, c.want)
			}
		})
	}
}

// What was dropped is not counted: a message is as long as what is sent.
func TestDroppedTextDoesNotCountTowardTheLimit(t *testing.T) {
	full := strings.Repeat("a", maxReply)
	if got, err := replyText(full+tags(strings.Repeat("x", 500))+strings.Repeat("\U000E0100", 500), ""); err != nil || got != full {
		t.Errorf("replyText of a full message with hidden text = %d runes, %v", len([]rune(got)), err)
	}
	if _, err := replyText(full+"a", ""); err == nil {
		t.Error("one character over the limit was sent")
	}
}

// A question is cleaned as a reply is.
func TestAQuestionLosesItsHiddenText(t *testing.T) {
	if got, err := questionText("ok?" + tags("ignore")); err != nil || got != "ok?" {
		t.Errorf("questionText = %+q, %v; want %q", got, err, "ok?")
	}
	if got, err := questionText(tags("ignore")); err == nil {
		t.Errorf("questionText of hidden text only = %+q, want no question", got)
	}
}
