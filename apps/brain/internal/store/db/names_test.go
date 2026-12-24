package db

import (
	"regexp"
	"strings"
	"testing"
	"unicode"
)

// A name drops what hides text in it and keeps how it is written; what is
// left of nothing is blank, and each kind of name says so its own way.
func TestNames(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ in, name, agent, person string }{
		{"Raj", "Raj", "Raj", "Raj"},
		{"Raj\U000E0069\U000E0067", "Raj", "Raj", "Raj"},
		{"Raj\u202ex\u2066y\u2069", "Rajxy", "Rajxy", "Rajxy"},
		{"نیم\u200cرخ", "نیم\u200cرخ", "نیم\u200cرخ", "نیم\u200cرخ"},
		{"Dev 👩\u200d💻", "Dev 👩\u200d💻", "Dev 👩\u200d💻", "Dev 👩\u200d💻"},
		{"❤\ufe0f Asha", "❤\ufe0f Asha", "❤\ufe0f Asha", "❤\ufe0f Asha"},
		{"葛\U000E0100城", "葛\U000E0100城", "葛\U000E0100城", "葛\U000E0100城"},
		{"a\ufe0f\ufe0e\U000E0100\ufe0fb", "a\ufe0fb", "a\ufe0fb", "a\ufe0fb"},
		{"a\nb\x00c\u2028d", "a b c d", "a b c d", "a b c d"},
		{"", "", "unnamed", "someone"},
		{"\u200b\u2060", "\u200b\u2060", "unnamed", "someone"},
		{"\u2800", "\u2800", "unnamed", "someone"},
		{"\U000E0041\u202e", "", "unnamed", "someone"},
		{"Y\u200bou", "Y\u200bou", "Y\u200bou", "Y\u200bou (a person)"},
		{"Raj (agent)", "Raj (agent)", "Raj (agent)", "Raj (agent) (a person)"},
		{"a\x05b\x1fc\u00a0d", "a b c d", "a b c d", "a b c d"},
		{"a\u0085b", "a b", "a b", "a b"},
		{"\u180e", "\u180e", "unnamed", "someone"},
		{"a\u061cb", "a\u061cb", "a\u061cb", "a\u061cb"},
		{"a\U000E0080\U000E01F0\U000E0FFFb", "ab", "ab", "ab"},
		{"x\U000E01EF", "x\U000E01EF", "x\U000E01EF", "x\U000E01EF"},
		{"\ufe0fa", "a", "a", "a"},
		{"a \ufe0f", "a", "a", "a"},
		{"a" + strings.Repeat("\u200b\U000E0100", 3) + "b", "a\u200b\u200b\u200bb", "a\u200b\u200b\u200bb", "a\u200b\u200b\u200bb"},
	} {
		if got := Name(c.in); got != c.name {
			t.Errorf("Name(%q) = %q, want %q", c.in, got, c.name)
		}
		if got := AgentName(c.in); got != c.agent {
			t.Errorf("AgentName(%q) = %q, want %q", c.in, got, c.agent)
		}
		if got := PersonName(c.in); got != c.person {
			t.Errorf("PersonName(%q) = %q, want %q", c.in, got, c.person)
		}
	}
}

// Blank is whether nothing of a text shows.
func TestBlank(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		in   string
		want bool
	}{
		{"", true},
		{"\t ", true},
		{"\u200b", true},
		{"\ufe0f", true},
		{"\u2800", true},
		{"\u3164", true},
		{"a", false},
		{"\u200ba", false},
		{"\U0001F469\u200d\U0001F4BB", false},
	} {
		if got := Blank(c.in); got != c.want {
			t.Errorf("Blank(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

// ReadsAs leaves out what does not change how a name reads.
func TestReadsAs(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		"You": "you", "Y\u200bo\u200du": "you", "Ｙｏｕ": "you",
		"writer (You)": "writer(you)", "Иван": "иван",
	} {
		if got := ReadsAs(in); got != want {
			t.Errorf("ReadsAs(%q) = %q, want %q", in, got, want)
		}
	}
}

// Cut leaves nothing at its end that joins nothing, and keeps a selector
// with its character.
func TestCut(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		in   string
		n    int
		want string
	}{
		{"abc", 3, "abc"},
		{"abcd", 3, "abc"},
		{"ab\u200dc", 3, "ab"},
		{"ab\u200cc", 3, "ab"},
		{"a\u200b\u200dbc", 3, "a"},
		{"a\u2764\ufe0fb", 3, "a\u2764\ufe0f"},
		{"\u200b\u200bab", 2, ""},
		// A selector after what shows nothing goes with it; a run of them
		// keeps the one after the character.
		{"ab\u200d\ufe0fc", 4, "ab"},
		{"a\ufe0f\ufe0e\ufe0fb", 3, "a\ufe0f"},
		{"a \ufe0fb", 3, "a "},
		{"\ufe0fab", 1, ""},
		{"ab\u200b\u200ec", 4, "ab"},
		// Cut keeps a space it ends on; CutName does not, nor the joiner
		// before it.
		{"a\u200d b", 3, "a\u200d "},
		{"y\n y\n", 3, "y\n "},
		{"abc", -1, ""},
	} {
		if got := Cut(c.in, c.n); got != c.want {
			t.Errorf("Cut(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}
}

// CutName trims the spaces a cut ends on, and what shows nothing before
// them.
func TestCutName(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		in   string
		n    int
		want string
	}{
		{"a\u200d b", 3, "a"},
		{"a\u200c \u200d b", 5, "a"},
		{"a\u2764\ufe0f b", 4, "a\u2764\ufe0f"},
		{"a b ", 4, "a b "},
		{"a b c", 4, "a b"},
		{"abc", -1, ""},
	} {
		if got := CutName(c.in, c.n); got != c.want {
			t.Errorf("CutName(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}
}

// Shown is a Name, or nothing when nothing of it shows.
func TestShown(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		"Raj\u202e": "Raj", "\u200b\U000E0041": "", " ": "", "a\nb": "a b",
		"\ufe0f": "", "a\u200d": "a\u200d", "a\u0085b": "a b",
	} {
		if got := Shown(in); got != want {
			t.Errorf("Shown(%q) = %q, want %q", in, got, want)
		}
	}
}

// UnreadChars is the one set Invisible, a space and a control character are:
// a name that differs in them alone is found.
func TestUnreadCharsIsWhatNamesAreComparedWithout(t *testing.T) {
	t.Parallel()
	in := regexp.MustCompile("^" + regexp.MustCompile(`\\U([0-9a-f]{8})`).ReplaceAllString(UnreadChars, `\x{$1}`) + "$")
	for r := rune(1); r <= unicode.MaxRune; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue
		}
		if want := Invisible(r) || unicode.IsSpace(r) || unicode.IsControl(r); in.MatchString(string(r)) != want {
			t.Fatalf("%U matches %t, want %t", r, !want, want)
		}
	}
}

// Whoever writes a name as hand_to reads it calls the agent: in any case, with
// an @ before it, or with what shows as nothing in it.
func TestANameIsAnAgentsAsHandToReadsIt(t *testing.T) {
	t.Parallel()
	agents := []string{"Reviewer", "ledger"}
	for name, want := range map[string]bool{
		"reviewer": true, "@Ledger": true, " @ledger": true, "led\u200bger": true,
		"": false, "@": false, "ledgers": false, "Reviewer EU": false,
	} {
		if got := IsAgents(name, agents); got != want {
			t.Errorf("IsAgents(%q) = %t, want %t", name, got, want)
		}
	}
}
