package speech

import (
	"regexp"
	"slices"
	"strings"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// Theirs is what is left of some words that were heard without those that this computer said
// itself (Speaking.Said): they come back out of the loudspeaker, and people may talk on
// after them. An ear gets one in five of them wrong at most. After is that its own were heard to
// their end, and what is left came after that.
func Theirs(heard, said string) (theirs string, after bool) {
	own := words.Of(said)
	if len(own) == 0 {
		return heard, true
	}
	parts := strings.Fields(heard)
	all, ends := []string(nil), []int(nil) // its words, and with which part each ends
	for i, part := range parts {
		for _, w := range words.Of(part) {
			all, ends = append(all, w), append(ends, i+1)
		}
	}
	// How many words are wrong if so many of them are some of its own, up to each one there.
	wrong := make([]int, len(own)+1)
	upto := 0 // so many of them are its own, and the last of these surely is
	for i, w := range all {
		before := slices.Clone(wrong)
		wrong[0] = i + 1
		for j, is := range own {
			same := before[j]
			if w != is {
				same++
			}
			wrong[j+1] = min(same, before[j+1]+1, wrong[j]+1)
			if n := i + 1; w == is && n > 1 && wrong[j+1] <= n/5 { // one word alone may be the first of theirs
				upto, after = n, j == len(own)-1
			}
		}
	}
	rest := heard
	if upto > 0 {
		rest = strings.Join(parts[ends[upto-1]:], " ")
	}
	if slices.Min(wrong) <= len(all)/5 && !whole.MatchString(words.Plain(rest)) {
		return "", after
	}
	return rest, after
}

// echoes are what ears hear in what is left of a voice that was taken out of the sound.
var echoes = regexp.MustCompile(`(?i)^(?:thanks|thank you(?: (?:so|very) much)?|yeah|hello|hi|hey|bye(?: bye)?|ok(?:ay)?|oh|uh|um|hmm?|mm|so|the)$`)

// Echo is whether some words that were heard while this computer talked are none that
// anybody said.
func Echo(heard string) bool { return Phantom(heard) || echoes.MatchString(words.Plain(heard)) }
