package words

import (
	"slices"
	"testing"
)

func TestWordsAreTheSameWhateverTheirEnding(t *testing.T) {
	t.Parallel()

	for _, forms := range []string{
		"ticket tickets", "pass passes passed passing", "file files filed filing", "note notes", "house houses", "box boxes",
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
	for _, others := range []string{"red bed", "sing song", "setting set", "history histogram", "news now", "Lee Leo"} {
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
