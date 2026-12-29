package understand

import (
	"strings"
	"testing"
)

// They still talk, and may turn it into anything. So an agent begins only on what names a
// thing to open or somebody to answer, and never in the middle of a name.
func TestWhatAnAgentMayBeginOn(t *testing.T) {
	t.Parallel()
	for said, want := range map[string]bool{
		"Reply to Priya":                        true,
		"reply to Priya Nair.":                  true,
		"okay, so please answer Dana":           true,
		"Write back to the landlord":            true,
		"open the mail from Priya":              true,
		"Can you open Slack?":                   true,
		"go to the pricing tab":                 true,
		"find the invoice from the electrician": true,
		"read me the comments":                  true,

		"go to sleep":                  false, // which is for here, and no place
		"please go to sleep now":       false,
		"":                             false,
		"reply":                        false,
		"reply to":                     false,
		"open the":                     false,
		"open the mail from":           false,
		"open the mail from my":        false,
		"open a ticket":                false, // that makes one
		"reply to Priya that":          false,
		"reply to Priya that Friday":   false, // and what then?
		"open the mail and":            false,
		"tell Priya":                   false,
		"tell Priya that Friday works": false,
		"send it":                      false,
		"delete the mail from Priya":   false,
		"pay the invoice":              false,
		"show me how":                  false,
		"find out who wrote it":        false,
		"Priya":                        false,
		"the mail from Priya":          false,
		"do not open the mail":         false,
		"don't reply to Priya":         false,
		"open one two three four five six seven eight nine": false,
	} {
		if got := Begins(said); got != want {
			t.Errorf("%q: %v, want %v", said, got, want)
		}
	}
}

func TestWhatComesAfterTheFirstWords(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		first, whole, rest string
		same               bool
	}{
		{"Reply to Priya.", "Reply to Priya that Friday works.", "that Friday works.", true},
		{"reply to Priya", "Reply to Priya, please", "please", true},
		{"Reply to Priya.", "Reply to Priya", "", true},
		{"Reply to prior", "Reply to Priya that Friday works.", "", false},
		{"Reply to Priya Nair", "Reply to Priya", "", false},
		{"Open the mail", "", "", false},
	} {
		if rest, same := Rest(c.first, c.whole); rest != c.rest || same != c.same {
			t.Errorf("%q after %q: %q, %v, want %q, %v", c.whole, c.first, rest, same, c.rest, c.same)
		}
	}
}

// Of the sentences that were written without this rule in sight, it begins on few, and on
// none that it should not have: what they go on with is about the same thing.
func TestItBeginsOnTheRightOnes(t *testing.T) {
	t.Parallel()
	got := map[string]string{}
	for _, s := range sentences(t) {
		all := strings.Fields(s.Said)
		for i := range all {
			if first := strings.Join(all[:i+1], " "); Begins(first) {
				got[s.Said] = first
			}
		}
	}
	for said, first := range got {
		if len(first) < len(said) && !strings.Contains(said, first+" ") {
			t.Errorf("%q begins as %q", said, first)
		}
	}
	if len(got) != 14 {
		t.Errorf("it begins early on %d of 240, and it was 14: look at them, and say so here: %q", len(got), got)
	}
}

// "Open Slack" takes no agent. What names a page, a mail or another thing does, and so does
// whatever has more in it.
func TestWhichAppIsToOpen(t *testing.T) {
	t.Parallel()
	for said, want := range map[string]string{
		"Open Chrome":                    "Chrome",
		"open Chrome please.":            "Chrome",
		"okay, can you open up Blender?": "Blender",
		"launch Visual Studio Code now":  "Visual Studio Code",
		"open the Slack app":             "Slack",
		"open the mail app":              "mail",
		"switch to Figma":                "Figma",
		"start Blender for me":           "Blender",

		"open the pricing page":   "",
		"open my mail":            "",
		"open mail":               "",
		"open calendar":           "",
		"open a ticket":           "",
		"open":                    "",
		"do not open Chrome":      "",
		"reopen Chrome":           "",
		"tell Max to open Chrome": "",
		"Chrome":                  "",
	} {
		if got := App(said); got != want {
			t.Errorf("%q opens %q, want %q", said, got, want)
		}
	}
}
