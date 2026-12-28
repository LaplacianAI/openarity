package words

import (
	"slices"
	"strings"
	"testing"
)

func TestWordsAreTheSameWhateverTheirEnding(t *testing.T) {
	t.Parallel()

	for _, forms := range []string{
		"ticket tickets", "pass passes passed passing", "file files", "note notes", "house houses", "box boxes", "close closed closing",
		"open opens opened opening", "category categories", "movie movies", "meeting meetings", "cache caches", "Dana Dana's",
		"bus buses", "invoice invoices", "string strings",
	} {
		all := Of(forms)
		for _, w := range all[1:] {
			if Stem(w) != Stem(all[0]) {
				t.Errorf("%q is %q and %q is %q, want one stem", all[0], Stem(all[0]), w, Stem(w))
			}
		}
	}
	for _, others := range []string{"red bed", "sing song", "setting set", "history histogram", "news new", "note not", "noted not", "canvas Canva", "Lee Leo", "string str"} {
		if two := Of(others); Stem(two[0]) == Stem(two[1]) {
			t.Errorf("%q and %q are both %q", two[0], two[1], Stem(two[0]))
		}
	}
}

func TestTellingWordsLeaveOutWhatEveryRequestSays(t *testing.T) {
	t.Parallel()

	if got := Telling("Please open the tickets from Priya, the open tickets"); !slices.Equal(got, []string{"ticket", "priya"}) {
		t.Errorf("Telling = %q, want each telling word once, in order", got)
	}
	if got := Telling("open it, and show me the messages"); len(got) != 0 {
		t.Errorf("Telling = %q, want none", got)
	}
	// Words that only look like a small one.
	if got := Telling("open the news and my notes"); len(got) != 2 {
		t.Errorf("Telling = %q, want the news and the notes", got)
	}
}

// A letter may be written in two ways, and in many scripts a vowel is a mark
// on the letter before it. Neither makes another word of it.
func TestAWordIsWholeInEveryScript(t *testing.T) {
	t.Parallel()

	for _, text := range []string{"சென்னை மழை", "दिल्ली की ख़बर", "Cafe\u0301 Zoe\u0308", "ÉCOLE", "กรุงเทพ"} {
		if got, want := Of(text), strings.Fields(Fold(text)); !slices.Equal(got, want) {
			t.Errorf("Of(%q) = %q, want its words whole: %q", text, got, want)
		}
	}
	if Fold("re\u0301sume\u0301.pdf") != Fold("Résumé.pdf") {
		t.Error("a name is not the same in its two ways of writing")
	}
	// No space between words: searched by each two letters.
	if have := Stems("東京の人口は約1400万人です"); !have["人口"] || have["口人"] {
		t.Errorf("Stems = %v, want 人口 in them", have)
	}
	if got := Telling("人口は"); !slices.Equal(got, []string{"人口", "口は"}) {
		t.Errorf("Telling = %q", got)
	}
}

func TestApartCountsTheLettersThatDiffer(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		a, b string
		want int
	}{
		{"chandrayaan", "chandraaan", 1},
		{"priya", "prya", 1},
		{"priya", "priya", 0},
		{"", "abc", 3},
		{"abc", "", 3},
		{"sunday", "saturday", 3},
		{"சென்னை", "சென்ன", 1},
	} {
		if got := Apart(c.a, c.b); got != c.want {
			t.Errorf("Apart(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
		if got := Apart(c.b, c.a); got != c.want {
			t.Errorf("Apart(%q, %q) = %d, want %d: it is the same the other way", c.b, c.a, got, c.want)
		}
	}
}

func TestATextIsTheSameHoweverItsLinesBreak(t *testing.T) {
	t.Parallel()

	if !Same("Friday works.\nThanks!", " Friday works. Thanks! ") {
		t.Error("a line break made another text of it")
	}
	if Same("Friday works", "Friday works not") {
		t.Error("another word made no difference")
	}
}

func TestCutKeepsWholeLetters(t *testing.T) {
	t.Parallel()

	if got := Cut("சென்னை மழை", 3); got != "செ"+"ன"+"…" {
		t.Errorf("Cut = %q", got)
	}
	if got := Cut("short", 5); got != "short" {
		t.Errorf("Cut = %q, want it whole", got)
	}
}

// An app may write what is typed in its own way. It is the same text, and still
// another one when a word of it is.
func TestATextIsTheSameHoweverItIsWritten(t *testing.T) {
	t.Parallel()

	const typed = `Café at 7 - "don't be late"...`
	for _, held := range []string{"Cafe\u0301 at 7 – “don’t be late”…", "Café at 7 -\n\"don't  be\u00a0late\"..."} {
		if !Same(typed, held) {
			t.Errorf("%q is not %q", held, typed)
		}
	}
	for _, other := range []string{`Café at 8 - "don't be late"...`, `cafe at 7 - "don't be late"...`, `Café at 7 - "do be late"...`} {
		if Same(typed, other) {
			t.Errorf("%q is %q", other, typed)
		}
	}
}

func TestANameByItsEnd(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		full, end string
		want      bool
	}{
		{"Visual Studio Code", "Code", true},
		{"Visual Studio Code", "studio code", true},
		{"Mail", "Mail", true},
		{"Mailspring", "Mail", false},
		{"Mail Drop", "Mail", false},
		{"Code", "Visual Studio Code", false},
		{"Code", "", false},
		{"", "", false},
	} {
		if got := Ends(c.full, c.end); got != c.want {
			t.Errorf("%q ends in %q: %v, want %v", c.full, c.end, got, c.want)
		}
	}
}
