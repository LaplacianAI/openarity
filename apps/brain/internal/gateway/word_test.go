package gateway

import (
	"strings"
	"testing"

	"github.com/google/uuid"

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

// bots answer on a channel, one for each word, each a builder's but the one
// with none, which is Helper's.
func bots(words ...string) []db.ListDeviceBotsRow {
	out := make([]db.ListDeviceBotsRow, len(words))
	for i, w := range words {
		id := uuid.New()
		out[i].Bot.AgentID, out[i].AgentName = &id, "helper"
		if w != "" {
			out[i].Bot.TriggerWord, out[i].AgentName = &w, "builder"
		}
	}
	return out
}

func who(bs []db.ListDeviceBotsRow) string {
	out := make([]string, len(bs))
	for i, b := range bs {
		out[i] = "Helper"
		if b.Bot.TriggerWord != nil {
			out[i] = *b.Bot.TriggerWord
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
		"What is on today?":                    "Helper",
		"We hired a coder yesterday":           "Helper",
		"Send a mail to the coder":             "Helper",
		"Decoder rings are fun":                "Helper",
		"Coder and Nila, look at this":         "Coder, Nila",
		"Coder, ask Nila what broke":           "Coder, Nila",
		"Coder, could you ask Nila what broke": "Coder",
		"Helper and Coder, look at this":       "Helper, Coder",
		"Hey Coder and Nila, look at this":     "Coder, Nila", // a list goes on past the first three
		"Coder, Helper and Nila, look at this": "Helper, Coder, Nila",
		"Coder/Nila, look at this":             "Coder, Nila",
		"What's up, Coder?":                    "Coder",
		"Coder's build is red":                 "Coder",
		"Coder could you ask Nila":             "Coder",
		"Coder, tell them and Nila":            "Coder",  // no list: a word stands between
		"Builder, are you there?":              "Helper", // an agent with a word is called by that alone
		"":                                     "Helper",
		"நிலா":                                 "Helper",
	} {
		if got := who(SpokenTo(team, said, nil)); got != want {
			t.Errorf("%q calls %s, want %s", said, got, want)
		}
	}
}

func TestSomeoneAlwaysHearsWhatCallsNobodyUnlessEveryBotHasAName(t *testing.T) {
	t.Parallel()

	if got := who(SpokenTo(bots("Coder"), "What is on today?", nil)); got != "Coder" {
		t.Errorf("a channel's only bot: %q hears it, want Coder", got)
	}
	if got := SpokenTo(bots("Coder", "Nila"), "What is on today?", nil); len(got) != 0 {
		t.Errorf("two bots with names, neither called: %s hears it, want nobody", who(got))
	}
	if got := SpokenTo(nil, "Coder?", nil); len(got) != 0 {
		t.Errorf("a channel with no bots: %s hears it", who(got))
	}
}

// An agent with no word may bear the name another is called by. The word was
// chosen for that one, and they are not both asked.
func TestAWordGoesBeforeTheNameOfAnAgentThatHasNone(t *testing.T) {
	t.Parallel()

	for _, said := range []string{"Helper, are you there?", "Helper! Helper! Look!"} {
		got := SpokenTo(bots("", "Coder", "Helper"), said, nil)
		if len(got) != 1 || deref(got[0].Bot.TriggerWord) != "Helper" {
			t.Errorf("%q: %s hears it, %d of them; want the one whose word it is", said, who(got), len(got))
		}
	}
}

// A sign that a vowel is makes another word, and is no end of one.
func TestANameInAnotherScriptIsTheWholeOfIt(t *testing.T) {
	t.Parallel()

	for said, want := range map[string]string{"நிலா, வணக்கம்": "நிலா", "நில வணக்கம்": "Helper"} {
		if got := who(SpokenTo(bots("", "நிலா"), said, nil)); got != want {
			t.Errorf("%q calls %s, want %s", said, got, want)
		}
	}
}

// What is written of a voice is full of signs it made up, and a name may end in
// one that is its own.
func TestASignANameEndsInIsPartOfIt(t *testing.T) {
	t.Parallel()

	team := bots("", "C++", "C#")
	for said, want := range map[string]string{
		"C#, look at this":        "C#",
		"#C++, look at this":      "C++",
		"c++, look at this":       "C++",
		"C++'s build is red":      "C++",
		"C++ and C#, look":        "C++, C#",
		"Plan C is better":        "Helper",
		"#1 is better":            "Helper",
		"Is it + or # that calls": "Helper",
	} {
		if got := who(SpokenTo(team, said, nil)); got != want {
			t.Errorf("%q calls %s, want %s", said, got, want)
		}
	}
	if !isStop("C++ and C#, stop", "", []string{"C++", "C#"}) {
		t.Error(`"C++ and C#, stop" is no stop`)
	}
}

// One name may hold another. Who says the whole of the longer one calls that
// agent, and who says the shorter one calls the other.
func TestANameInALongerOneThatWasSaidCallsNobody(t *testing.T) {
	t.Parallel()

	team := bots("", "Review", "Coder")
	team[0].AgentName = "Code Review"
	for said, want := range map[string]string{
		"Code review, look at this":           "Helper", // as who calls the one with no word
		"Review, look at this":                "Review",
		"Review and Code Review, look":        "Helper, Review",
		"Please ask Code Review to look":      "Helper", // it begins among the first three
		"Would you please ask Review to look": "Helper",
		"Coder could you review it":           "Coder",
	} {
		if got := who(SpokenTo(team, said, nil)); got != want {
			t.Errorf("%q calls %s, want %s", said, got, want)
		}
	}
	code := "Code" // which the other's name begins with
	team[1].Bot.TriggerWord = &code
	for said, want := range map[string]string{"Code Review, look at this": "Helper", "Code, look at this": "Code"} {
		if got := who(SpokenTo(team, said, nil)); got != want {
			t.Errorf("%q calls %s, want %s", said, got, want)
		}
	}
	if got := who(SpokenTo(team, "Would you please ask Code Review to look", team[2].Bot.AgentID)); got != "Coder" {
		t.Errorf("a name too far on calls %s, want whom they talk with", got)
	}
}

// "To staging or to production?" is answered with a place and no name. What
// calls nobody goes on with whoever they talk with; a name calls all the same.
func TestWhatCallsNobodyGoesOnWithWhomTheyTalkWith(t *testing.T) {
	t.Parallel()

	team := bots("", "Coder", "Nila")
	gone := uuid.New()
	for _, c := range []struct {
		bots []db.ListDeviceBotsRow
		with *uuid.UUID
		said string
		want string
	}{
		{team, team[1].Bot.AgentID, "to staging", "Coder"},
		{team, team[1].Bot.AgentID, "Nila, to staging", "Nila"},
		{team, team[1].Bot.AgentID, "Helper, what is on today?", "Helper"}, // back to the one with no word
		{team, team[0].Bot.AgentID, "to staging", "Helper"},
		{team, &gone, "to staging", "Helper"}, // its bot was removed since
		{team, nil, "to staging", "Helper"},
		{team[1:], team[2].Bot.AgentID, "to staging", "Nila"},
		{team[1:], &gone, "to staging", ""},
	} {
		if got := who(SpokenTo(c.bots, c.said, c.with)); got != c.want {
			t.Errorf("%q goes to %q, want %q", c.said, got, c.want)
		}
	}
}
