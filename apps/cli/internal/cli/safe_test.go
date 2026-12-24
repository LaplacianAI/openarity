package cli

import (
	"errors"
	"strings"
	"testing"
)

func TestSafeLeavesAPlainValueAlone(t *testing.T) {
	t.Parallel()

	for _, s := range []string{
		"github", "pdf-processing", "https://mcp.example.com/v1", "npx -y @mcp/server /data",
		"teams/x/mcp/github#token", "é ü 漢字", "", "two words",
	} {
		if got := Safe(s); got != s {
			t.Errorf("Safe(%q) = %q, want it unchanged", s, got)
		}
	}
}

// Anything a terminal would act on is quoted, and a quoted value cannot carry
// a raw escape byte or span two lines.
func TestSafeQuotesWhatATerminalWouldActOn(t *testing.T) {
	t.Parallel()

	for _, s := range []string{
		"\x1b[2Jgithub",           // clear the screen
		"\x1b]8;;http://x\x07a",   // a hyperlink escape
		"two\nlines",              // a second row
		"tab\there",               // a column out of line
		"\u202egnp.exe",           // a right-to-left override
		"\x9b2J",                  // the C1 form of an escape
		string([]byte{0xff, 'a'}), // invalid UTF-8
	} {
		got := Safe(s)
		if got == s || !strings.HasPrefix(got, `"`) {
			t.Errorf("Safe(%q) = %q, want it quoted", s, got)
		}
		if strings.ContainsAny(got, "\x1b\n\t\x07\u202e") {
			t.Errorf("Safe(%q) = %q still carries a control", s, got)
		}
	}
}

// A person's name keeps the joiners it is written with, and nothing else Safe
// would quote: a joiner that joins nothing hides that two names differ.
func TestSafeNameKeepsOnlyJoinersThatJoin(t *testing.T) {
	t.Parallel()

	for _, s := range []string{
		"Priya Nair", "", "نیم\u200cرخ", "Raj 👩\u200d💻", "👨\u200d👩\u200d👧", "❤\ufe0f\u200d🔥",
		"👩🏽\u200d💻", "🙂\u200d↔\ufe0f",
		"نیمَ\u200cرخ",                     // a vowel mark before it
		"क\u094d\u200dष", "क\u094d\u200cष", // a half letter, and one kept whole
		"അവന\u0d4d\u200d", "അവന\u0d4d\u200d കുമാർ", // a word that ends in one
		"की\u200cर",            // a vowel sign that takes room before it
		"𞤀\u200c𞤣", "𐴀\u200c𐴁", // Adlam and Hanifi Rohingya, drawn joined too
	} {
		if got := SafeName(s); got != s {
			t.Errorf("SafeName(%q) = %q, want it unchanged", s, got)
		}
	}
	for _, s := range []string{
		"Pri\u200cya", "Pri\u200dya", "\u200cنیم", "نیم\u200d", "نیم\u200c رخ", "نیم \u200cرخ", "نیم\u00a0\u200cرخ", "نی\u200c\u200cم",
		"a\u200cم", "م\u200ca", "نیم\u200bرخ", "نیم\u202eرخ", "Юр\u200dий", "Юр\u200cий", "é\u200dé", "Γι\u200cώ", "漢\u200d字",
		"👩\u200c💻", "Raj\u200d👩", "👩\u200dRaj", "نیم\u200d👩", "é\u0301\u200dم", "अवन\u094d\u200c", "\u200d", "\u0301\u200dم", "®\u200d®",
		"a\u094d\u200db", "a\u094d\u200d", "ക\u094d\u200d", "क\u200cم", "م\u200cक", "१\u200c२", "क\u200c२", "।\u200cक", "\u094d\u200dक", "نیم\u200cرخ\x1b[2J", "نیم\nرخ", "نیم\u200cرخ\xff",
	} {
		if got := SafeName(s); got == s || !strings.HasPrefix(got, `"`) || strings.ContainsAny(got, "\x1b\n\u200b\u200c\u200d\u202e") {
			t.Errorf("SafeName(%q) = %q, want it quoted", s, got)
		}
	}
}

func TestWriteRawRefusesAnEscapeOnlyOnATerminal(t *testing.T) {
	t.Parallel()

	evil := []byte("ok\n\x1b]0;pwned\x07\x1b[2J")
	for name, tc := range map[string]struct {
		body            []byte
		terminal, force bool
		refused         bool
	}{
		"text to a terminal":           {[]byte("print(1)\n\tx\r\n é"), true, false, false},
		"an escape to a terminal":      {evil, true, false, true},
		"an escape to a terminal, raw": {evil, true, true, false},
		"an escape to a pipe":          {evil, false, false, false},
		"a C1 control to a terminal":   {[]byte("a\u009b2Jb"), true, false, true},
		"an RLO to a terminal":         {[]byte("a\u202eb"), true, false, true},
		"bytes that are not UTF-8":     {[]byte{0x89, 'P', 'N', 'G'}, true, false, true},
		"a NUL to a terminal":          {[]byte("a\x00b"), true, false, true},
		"CRLF line endings":            {[]byte("one\r\ntwo\r\n"), true, false, false},
		"a lone carriage return":       {[]byte("safe\rrm -rf ~ # looks like this"), true, false, true},
		"a carriage return at the end": {[]byte("text\r"), true, false, true},
		"a line separator":             {[]byte("a\u2028b"), true, false, true},
		"a paragraph separator":        {[]byte("a\u2029b"), true, false, true},
		"a directional isolate":        {[]byte("a\u2066b"), true, false, true},
	} {
		var out strings.Builder
		err := writeRaw(&out, tc.terminal, tc.body, tc.force)
		if tc.refused {
			if !errors.Is(err, ErrUnsafeForTerminal) || out.Len() != 0 {
				t.Errorf("%s: err = %v, wrote %q; want refused and nothing written", name, err, out.String())
			}
			continue
		}
		if err != nil || out.String() != string(tc.body) {
			t.Errorf("%s: err = %v, wrote %q", name, err, out.String())
		}
	}
}
