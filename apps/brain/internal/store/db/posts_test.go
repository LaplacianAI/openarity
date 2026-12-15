package db

import "testing"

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
