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
	if word == "" {
		return false
	}
	for k := 0; k+len(word) <= len(text); k++ {
		if !utf8.RuneStart(text[k]) || !strings.EqualFold(text[k:k+len(word)], word) {
			continue
		}
		before, _ := utf8.DecodeLastRuneInString(text[:k])
		after, _ := utf8.DecodeRuneInString(text[k+len(word):])
		if !wordy(before) && !wordy(after) {
			return true
		}
	}
	return false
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

// spokenWords is what was said as words alone: a voice has no signs, and what
// writes it down makes them up. "Coder's" is Coder. Only the signs a name may
// end in are part of it, or C++ and C# would both be C.
func spokenWords(text string) []string {
	words := strings.FieldsFunc(strings.ReplaceAll(text, "’", "'"), func(r rune) bool {
		return !wordy(r) && !unicode.IsMark(r) && !strings.ContainsRune("'+#", r)
	})
	for i, w := range words {
		words[i] = strings.TrimSuffix(strings.TrimRight(strings.TrimLeft(w, "'+#"), "'"), "'s")
	}
	return slices.DeleteFunc(words, func(w string) bool { return w == "" })
}

// nameAt is which of some names, each in its words, the words said begin with:
// the longest, and of two that are the same the first. -1 is none.
func nameAt(said []string, names [][]string) int {
	at := -1
	for i, name := range names {
		if len(name) > 0 && len(name) <= len(said) && (at < 0 || len(name) > len(names[at])) &&
			slices.EqualFunc(said[:len(name)], name, strings.EqualFold) {
			at = i
		}
	}
	return at
}

// calledByName is which bots are called in what was said: each whose name
// begins among the first words (calledIn), or stands in one list with such a
// one: "Hey Coder, Helper and Nila, look". A name that holds another is that
// one alone, so "Code Review, …" does not call Review. Of two that go by one
// name it is the bot whose word it is: that was chosen for it.
func calledByName(bots []db.ListDeviceBotsRow, text string) []bool {
	var who []int
	for _, word := range []bool{true, false} {
		for i, b := range bots {
			if (deref(b.Bot.TriggerWord) != "") == word {
				who = append(who, i)
			}
		}
	}
	names := make([][]string, len(who))
	for k, i := range who {
		names[k] = spokenWords(CalledBy(bots[i]))
	}
	out, said, listing := make([]bool, len(bots)), spokenWords(text), false
	for i := 0; i < len(said) && (i < calledIn || listing); {
		switch at := nameAt(said[i:], names); {
		case at >= 0:
			out[who[at]], listing = true, true
			i += len(names[at])
		case listing && strings.EqualFold(said[i], "and"):
			i++
		default:
			listing = false
			i++
		}
	}
	return out
}

// spokenStop is whether words that go to some names say "stop" and nothing
// else, but for the names and what people say with one: "Hey Coder, stop",
// "Coder and Nila, please stop". A question does not.
func spokenStop(text string, called []string) bool {
	if strings.HasSuffix(strings.TrimSpace(text), "?") {
		return false
	}
	names := make([][]string, len(called))
	for i, c := range called {
		if !strings.EqualFold(c, "stop") { // a bot may be called that, and the word is still the word
			names[i] = spokenWords(c)
		}
	}
	var left []string
	named := false
	for said := spokenWords(text); len(said) > 0; {
		if at := nameAt(said, names); at >= 0 {
			named, said = true, said[len(names[at]):]
			continue
		}
		left, said = append(left, strings.ToLower(said[0])), said[1:]
	}
	if named {
		left = slices.DeleteFunc(left, func(w string) bool { return slices.Contains(besideNames, w) })
	}
	return len(left) == 1 && left[0] == "stop"
}

// besideNames is what people say with a name.
var besideNames = []string{"hey", "hi", "ok", "okay", "and", "please"}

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
