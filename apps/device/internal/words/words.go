// Package words compares what a person said with what is on the screen. What
// was said was heard by a machine, a little wrong at times, so words are the
// same when their stems are, or when only few of their letters differ.
package words

import (
	"regexp"
	"slices"
	"strings"
)

var word = regexp.MustCompile(`[\p{L}\p{N}']+`)

// small are words that say nothing of what is meant. smallStems are the stems
// of the longer ones, so that "opened" is as small as "open"; a short one
// counts only as it is, for "news" is no "new" and a "note" no "not".
var (
	small = strings.Fields(`
	a an the this that these those it its i me my you your we our he she they
	to of in on for from at with and or not about up out by as
	is are was were be been do does did have has had can could will would please
	what which who where when how much many long
	show open find go get give see look tell say
	mail message page one new`)
	smallStems = stemsOf(slices.DeleteFunc(slices.Clone(small), func(w string) bool { return len(w) <= 3 }))
)

// Of is the words of a text, in small letters.
func Of(s string) []string { return word.FindAllString(strings.ToLower(s), -1) }

// Plain is a text without the signs and spaces around it.
func Plain(s string) string { return strings.Trim(strings.TrimSpace(s), " .!?,…") }

// Same says whether two texts hold the same words in the same order. An app
// may break the lines of a text anew, so spaces do not count.
func Same(a, b string) bool {
	return strings.Join(strings.Fields(a), " ") == strings.Join(strings.Fields(b), " ")
}

// Stem is what a word shares with its other forms: "files", "filed" and
// "file", "passes" and "pass", "categories" and "category". It is for
// comparing, and often no word itself.
func Stem(w string) string {
	w = strings.TrimSuffix(w, "'s")
	drop := func(end string) bool {
		short, ok := strings.CutSuffix(w, end)
		if ok = ok && len(short) >= 3; ok {
			w = short
		}
		return ok
	}
	switch {
	case hissing.MatchString(w):
		drop("es")
	case !singular.MatchString(w):
		drop("s")
	}
	_ = drop("ing") || drop("ed")
	if !drop("e") && drop("y") {
		w += "i"
	}
	return w
}

var (
	hissing  = regexp.MustCompile(`(?:ss|x|zz|ch|sh)es$`)
	singular = regexp.MustCompile(`(?:ss|us|is)$`)
)

// Stems is the stems of a text's words.
func Stems(s string) map[string]bool { return stemsOf(Of(s)) }

func stemsOf(ws []string) map[string]bool {
	out := make(map[string]bool, len(ws))
	for _, w := range ws {
		out[Stem(w)] = true
	}
	return out
}

// Telling is the stems of the words in a text that say what is meant, in the
// order they come.
func Telling(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range Of(s) {
		s := Stem(w)
		if slices.Contains(small, w) || smallStems[s] || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// Apart counts the letters to change, add or leave out to make one word the
// other.
func Apart(a, b string) int {
	x, y := []rune(a), []rune(b)
	row := make([]int, len(y)+1)
	for i := range row {
		row[i] = i
	}
	for i := range x {
		corner := row[0]
		row[0] = i + 1
		for k := range y {
			cost := 1
			if x[i] == y[k] {
				cost = 0
			}
			corner, row[k+1] = row[k+1], min(row[k+1]+1, row[k]+1, corner+cost)
		}
	}
	return row[len(y)]
}

// Cut is a text of at most so many letters, with a sign that there was more.
func Cut(s string, most int) string {
	if r := []rune(s); len(r) > most {
		return string(r[:most]) + "…"
	}
	return s
}
