package gateway

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// TriggerWordMax is the longest word a channel may be called by, in characters.
const TriggerWordMax = 32

// ValidTriggerWord is whether w can call a channel: one word, no spaces or
// control characters, with a letter or digit in it, and short enough for a
// person to type.
func ValidTriggerWord(w string) bool {
	n, named := 0, false
	for _, r := range w {
		switch {
		case r == utf8.RuneError, unicode.IsSpace(r), unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return false
		case unicode.IsLetter(r), unicode.IsDigit(r):
			named = true
		}
		n++
	}
	return n >= 1 && n <= TriggerWordMax && named
}

// HasWord is whether text holds word, in any case, as a word of its own:
// "@fduv, what now?" holds "@Fduv", "@Fduvx" and "mail@Fduv" do not.
func HasWord(text, word string) bool {
	_, _, ok := cutWord(text, word)
	return ok
}

// cutWord is what comes before word in text and after it, where text holds it
// as HasWord asks.
func cutWord(text, word string) (before, after string, ok bool) {
	if word == "" {
		return "", "", false
	}
	for k := 0; k+len(word) <= len(text); k++ {
		if !utf8.RuneStart(text[k]) || !strings.EqualFold(text[k:k+len(word)], word) {
			continue
		}
		left, _ := utf8.DecodeLastRuneInString(text[:k])
		right, _ := utf8.DecodeRuneInString(text[k+len(word):])
		if !wordy(left) && !wordy(right) {
			return text[:k], text[k+len(word):], true
		}
	}
	return "", "", false
}

func wordy(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// WordsOverlap is whether a message could call both words: one holds the
// other as a word of its own, as "@Bot" and "@bot" do, or "@team" and
// "@team" inside "hi @team". "@Dhars" and "@Dharshini" do not: a letter
// follows. Empty overlaps nothing.
func WordsOverlap(a, b string) bool {
	return a != "" && b != "" && (HasWord(a, b) || HasWord(b, a))
}

// SharedAnswers is whether a channel on a number other channels also link
// may answer: it has a word, every other has one, and no two could be called
// by one message. A message reaches each channel on the number, so one with
// no word would answer what was meant for another.
func SharedAnswers(word string, others []string) bool {
	if word == "" {
		return false
	}
	for _, o := range others {
		if o == "" || WordsOverlap(word, o) {
			return false
		}
	}
	return true
}

// calledIn is among how many words of a sentence a name calls someone, from its
// start: "Coder, …", "Hey Coder, …", "Please ask Coder to …". Further on a name
// is a word like any other ("send this to the coder").
const calledIn = 3

// CalledBy is the name a person speaking calls a bot by: its word, or its
// agent's name where it has none.
func CalledBy(b db.ListDeviceBotsRow) string {
	return cmp.Or(deref(b.Bot.TriggerWord), b.AgentName)
}

// calledByName is which bots are called in what was said, each by a name that
// begins among the first words (calledIn). A name that was said is read once,
// the longest first: "Code Review, …" does not call Review. Of two that go by
// one name it is the bot whose word it is: that was chosen for it.
func calledByName(bots []db.ListDeviceBotsRow, text string) []bool {
	order := make([]int, len(bots))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, k int) int {
		return cmp.Or(len(CalledBy(bots[k]))-len(CalledBy(bots[i])), len(deref(bots[k].Bot.TriggerWord))-len(deref(bots[i].Bot.TriggerWord)))
	})
	out, said := make([]bool, len(bots)), strings.Fields(text)
	for _, i := range order {
		name := strings.Fields(CalledBy(bots[i]))
		before, _, ok := cutWord(strings.Join(said[:min(calledIn-1+len(name), len(said))], " "), strings.Join(name, " "))
		if !ok {
			continue
		}
		out[i] = true
		for at := strings.Count(before, " "); len(name) > 0; at, name = at+1, name[1:] {
			said[at] = "," // its place stays, so that what follows is as far on as it was
		}
	}
	return out
}

// SpokenTo is who a person speaking calls, of those who answer on a channel:
// whom they name (calledByName). What calls nobody goes on with the agent they are
// talking with, where there is one: an answer to "To staging or to
// production?" names nobody. Else the one with no word hears it. A channel's
// only bot hears everything. None is a channel with no bots, or whose bots all
// have words, none of them said.
func SpokenTo(bots []db.ListDeviceBotsRow, text string, with *uuid.UUID) []db.ListDeviceBotsRow {
	if len(bots) == 1 {
		return bots
	}
	var called, talking, rest []db.ListDeviceBotsRow
	names := calledByName(bots, text)
	for i, b := range bots {
		if names[i] {
			called = append(called, b)
		}
		if deref(b.Bot.TriggerWord) == "" {
			rest = append(rest, b)
		}
		if with != nil && b.Bot.AgentID != nil && *b.Bot.AgentID == *with {
			talking = append(talking, b)
		}
	}
	switch {
	case len(called) > 0:
		return called
	case len(talking) > 0:
		return talking[:1]
	}
	return rest
}
