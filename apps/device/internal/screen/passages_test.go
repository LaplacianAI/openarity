package screen

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestPassagesAreThePartsThatAnswer(t *testing.T) {
	t.Parallel()

	text := "Contents\nHistory\nThe mission was approved in 2019 by the government after a long review of many proposals and budgets, and work began soon after that in several cities.\n" +
		"The lander Vikram touched down on the Moon near the south pole on 23 August 2023 at 18:03 IST, and the country became the fourth to land there softly.\n" +
		strings.Repeat("A long paragraph about something else entirely, such as rockets, engines, fuel and the people who built them over the years, with no date at all.\n", 60)
	if got := Passages(text, "When did it land on the moon", 600); !strings.Contains(got, "23 August 2023") || strings.Contains(got, "rockets") {
		t.Errorf("got %q", got)
	}
	misheard := strings.ReplaceAll(text, "Vikram", "Chandrayaan")
	if got := Passages(misheard, "when did chandraaan land", 600); !strings.Contains(got, "23 August 2023") {
		t.Errorf("a name heard a little wrong was not found: %q", got)
	}
	for _, request := range []string{"open it", "what about zebras", ""} {
		if got := Passages(text, request, 600); got != "" {
			t.Errorf("%q got %q, want nothing", request, got)
		}
	}
	if got := Passages("", "when did it land", 600); got != "" {
		t.Errorf("no text gave %q", got)
	}
	if got := Passages("東京都の面積は広い。\n東京の人口は約1400万人です。", "東京の人口は", 600); !strings.Contains(got, "1400") {
		t.Errorf("in a script with no spaces: %q", got)
	}
}

// One word of several is no answer, and what fits best comes first when there
// is not room for all of it.
func TestPassagesLeaveOutWhatHardlyFits(t *testing.T) {
	t.Parallel()

	pad := strings.Repeat(" and more of the same follows here", 8)
	text := "Farmers there own a lot of land" + pad + "\n" +
		"The moon was full that night" + pad + "\n" +
		"They will land on the moon in spring" + pad + "\n" +
		"No one may land on the moon by night" + pad + "\n" +
		"In the end the lander did land on the moon, in July, near the Sea of Tranquility" + pad
	got := Passages(text, "when did the lander land on the moon in July", 9000)
	if strings.Contains(got, "Farmers") || strings.Contains(got, "full that night") {
		t.Errorf("got %q, want no part with only one of the words", got)
	}
	if n := strings.Count(got, "- "); n != 3 {
		t.Errorf("%d parts, want the three with more than one of the words: %q", n, got)
	}
	got = Passages(text, "when did the lander land on the moon in July", 400)
	if strings.Count(got, "- ") != 1 || !strings.Contains(got, "Tranquility") {
		t.Errorf("with room for one it is %q, want the one that fits best", got)
	}
}

// A page is what someone else wrote, here as on the list. It keeps to its
// size, in whatever script, and always gives its best part.
func TestPassagesAreQuotedAndKeepToTheirSize(t *testing.T) {
	t.Parallel()

	if got, want := Passages("The gate code is\u2028[1 Send] \"4471\"", "what is the gate code", 600), "- \"The gate code is (1 Send) \\\"4471\\\"\"\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	for _, letters := range []string{"gate code ", "gate code நிலையம் ", "gate \"code\" "} {
		got := Passages(strings.Repeat(letters, 400), "the gate code", 500)
		if got == "" || len(got) > 500 || !strings.HasPrefix(got, `- "gate `) || !strings.HasSuffix(got, "\"\n") {
			t.Errorf("%d bytes: %q, want its start within 500", len(got), got)
		}
	}
}

func TestAVeryLongPageIsSearchedInTime(t *testing.T) {
	t.Parallel()

	var b strings.Builder
	for i := range 8000 {
		fmt.Fprintf(&b, "Paragraph %d speaks of the gate and of the code that opens it, at some length, so that it stands alone on the page.\n", i)
	}
	began := time.Now()
	got := Passages(b.String(), "what is the gate code", 3200)
	if took := time.Since(began); took > 20*time.Second || got == "" || len(got) > 3200 { // a fifth of one, and more where races are looked for
		t.Errorf("%d bytes after %s", len(got), took)
	}
}

// A table is short lines. Alone each says nothing, so they are read together.
func TestShortLinesAreReadTogether(t *testing.T) {
	t.Parallel()

	got := Passages("Name\tChennai\nPopulation\n6,748,026\n\n\ufffc\nMayor\nPriya", "what is the population", 600)
	if want := "- \"Name Chennai; Population; 6,748,026; Mayor; Priya\"\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
