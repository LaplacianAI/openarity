package gateway

import (
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func TestHasWordFindsTheWordAsAWordOfItsOwn(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]bool{
		"@Fduv what now?":       true,
		"hey @fduv?":            true,
		"(@FDUV) summarise":     true,
		"ok @Fduv":              true,
		"@Fduv":                 true,
		"@Fduvx what now?":      false,
		"mail@Fduv":             false,
		"x@Fduv1":               false,
		"Fduv without the at":   false,
		"":                      false,
		"two @Fduv and @Fduvs":  true,
		"é@Fduv is a word part": false,
	} {
		if got := HasWord(text, "@Fduv"); got != want {
			t.Errorf("HasWord(%q) = %v; want %v", text, got, want)
		}
	}
	if HasWord("anything", "") {
		t.Error("an empty word matched")
	}
}

func TestATriggerWordIsOneWordWithALetterOrDigit(t *testing.T) {
	t.Parallel()

	for w, want := range map[string]bool{
		"@Fduv":                 true,
		"bot7":                  true,
		"@":                     false,
		"@@@":                   false,
		"":                      false,
		"two words":             false,
		"tab\there":             false,
		"zero\u200bwidth":       false,
		strings.Repeat("a", 32): true,
		strings.Repeat("a", 33): false,
		strings.Repeat("é", 32): true,
		"bad\xffutf8":           false,
	} {
		if got := ValidTriggerWord(w); got != want {
			t.Errorf("ValidTriggerWord(%q) = %v; want %v", w, got, want)
		}
	}
}

func TestWordsOverlapWhenOneMessageCouldCallBoth(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"@Dhars", "@dhars", true},
		{"@Dhars", "@Dharshini", false},
		{"@Fduv", "@Dhars", false},
		{"bot", "@bot", true}, // "@bot hi" holds bot as a word: @ is not a letter
		{"", "@Dhars", false},
	}
	for _, c := range cases {
		if got := WordsOverlap(c.a, c.b); got != c.want {
			t.Errorf("WordsOverlap(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestAChannelOnASharedNumberAnswersOnlyWhenEveryWordIsItsOwn(t *testing.T) {
	cases := []struct {
		name   string
		word   string
		others []string
		want   bool
	}{
		{"its word and another", "@Dhars", []string{"@Fduv"}, true},
		{"no word of its own", "", []string{"@Fduv"}, false},
		{"another with no word", "@Dhars", []string{""}, false},
		{"the same word", "@Dhars", []string{"@DHARS"}, false},
		{"alone", "@Dhars", nil, true},
	}
	for _, c := range cases {
		if got := SharedAnswers(c.word, c.others); got != c.want {
			t.Errorf("%s: SharedAnswers = %v, want %v", c.name, got, c.want)
		}
	}
}

func bots(words ...string) []db.Bot {
	out := make([]db.Bot, len(words))
	for i, w := range words {
		out[i].Name = w
		if w != "" {
			out[i].TriggerWord = &w
		}
	}
	return out
}

func who(bs []db.Bot) string {
	out := make([]string, len(bs))
	for i, b := range bs {
		out[i] = b.Name
		if b.TriggerWord == nil {
			out[i] = "the rest"
		}
	}
	return strings.Join(out, ", ")
}

// A name is how a person speaking picks who answers, and it is also a word
// they use of someone. Only where it is said tells the two apart.
func TestANameCallsSomeoneOnlyAmongTheFirstWordsSaid(t *testing.T) {
	t.Parallel()

	team := bots("", "Coder", "Nila")
	for said, want := range map[string]string{
		"Coder, why is the build red?":         "Coder",
		"Hey coder, are you there?":            "Coder",
		"Ask Coder to fix it":                  "Coder",
		"  \n Coder!":                          "Coder",
		"Please ask coder to fix it":           "Coder",
		"What is on today?":                    "the rest",
		"We hired a coder yesterday":           "the rest",
		"Send a mail to the coder":             "the rest",
		"Decoder rings are fun":                "the rest",
		"Coder and Nila, look at this":         "Coder, Nila",
		"Coder, ask Nila what broke":           "Coder, Nila",
		"Coder, could you ask Nila what broke": "Coder",
		"":                                     "the rest",
		"நிலா":                                 "the rest",
	} {
		if got := who(SpokenTo(team, said)); got != want {
			t.Errorf("%q calls %s, want %s", said, got, want)
		}
	}
}

func TestSomeoneAlwaysHearsWhatCallsNobodyUnlessEveryBotHasAName(t *testing.T) {
	t.Parallel()

	if got := who(SpokenTo(bots("Coder"), "What is on today?")); got != "Coder" {
		t.Errorf("a channel's only bot: %q hears it, want Coder", got)
	}
	if got := SpokenTo(bots("Coder", "Nila"), "What is on today?"); len(got) != 0 {
		t.Errorf("two bots with names, neither called: %s hears it, want nobody", who(got))
	}
	if got := SpokenTo(nil, "Coder?"); len(got) != 0 {
		t.Errorf("a channel with no bots: %s hears it", who(got))
	}
}
