// Package words compares what a person said with what is on the screen. What
// was said was heard by a machine, a little wrong at times, so words are the
// same when their stems are, or when only few of their letters differ.
package words

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// ofWord is what a word is made of: letters, the marks written on them, and
// digits. Without its marks சென்னை would be four words.
func ofWord(r rune) bool { return r == '\'' || unicode.In(r, unicode.L, unicode.M, unicode.N) }

// small are words that say nothing of what is meant. smallStems are the stems
// of the longer ones, so that "opened" is as small as "open"; a short one
// counts only as it is, for "news" is no "new".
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

// Small is whether a word says nothing of what is meant.
func Small(w string) bool {
	return slices.Contains(small, w) || smallStems[Stem(w)]
}

// Fold is a text as it is compared: in small letters, each written in one way,
// with one space between words. The é of a file's name on a Mac is an e and a
// mark, and the one a person types is a letter.
func Fold(s string) string { return strings.ToLower(oneWay(s)) }

// oneWay is a text with each letter and sign of it written in one way, and one
// space between words. A program may put a curly quote for a straight one as it
// is typed.
func oneWay(s string) string {
	return norm.NFC.String(signs.Replace(strings.Join(strings.Fields(s), " ")))
}

var signs = strings.NewReplacer("‘", "'", "’", "'", "“", `"`, "”", `"`, "…", "...", "—", "-", "–", "-", "−", "-")

// Of is the words of a text, folded.
func Of(s string) []string {
	return strings.FieldsFunc(Fold(s), func(r rune) bool { return !ofWord(r) })
}

// Ends is whether a name is the end of a longer one, in whole words: Code is
// Visual Studio Code, and Mail is not Mailspring.
func Ends(full, end string) bool {
	all, some := Of(full), Of(end)
	return len(some) > 0 && len(some) <= len(all) && slices.Equal(some, all[len(all)-len(some):])
}

// Plain is a text without the signs and spaces around it.
func Plain(s string) string { return strings.Trim(strings.TrimSpace(s), " .!?,…") }

// Same says whether two texts are the same but for how they are written: an
// app may break the lines of a text anew, or put its own quotes in it.
func Same(a, b string) bool { return oneWay(a) == oneWay(b) }

// singular are words that end as a plural does. Each without its s is another
// word, or none.
var singular = strings.Fields("news lens canvas always series species")

func ends(w string, with ...string) bool {
	return slices.ContainsFunc(with, func(end string) bool { return strings.HasSuffix(w, end) })
}

// Stem is what a word shares with its other forms: "files" and "file",
// "passed" and "pass", "categories" and "category". It is for comparing, and
// often no word itself. A short word keeps its ending, or "note" would be
// "not"; so some forms of it are missed, which is better than another word
// taken for it.
func Stem(w string) string {
	w = strings.TrimSuffix(w, "'s")
	drop := func(end string, leaves int) bool {
		short, ok := strings.CutSuffix(w, end)
		if ok = ok && utf8.RuneCountInString(short) >= leaves; ok {
			w = short
		}
		return ok
	}
	switch {
	case slices.Contains(singular, w):
		return w
	case ends(w, "sses", "uses", "xes", "zzes", "ches", "shes"):
		drop("es", 3)
	case !ends(w, "ss", "us", "is"):
		drop("s", 3)
	}
	_ = drop("ing", 4) || drop("ed", 4)
	if !drop("e", 4) && drop("y", 3) {
		w += "i"
	}
	return w
}

// Stems is what a text can be searched by: the stems of its words. Where a
// script leaves no space between words, it is each two letters that follow
// one another.
func Stems(s string) map[string]bool { return stemsOf(terms(s)) }

func stemsOf(ws []string) map[string]bool {
	out := make(map[string]bool, len(ws))
	for _, w := range ws {
		out[Stem(w)] = true
	}
	return out
}

// Telling is what of a text says what is meant, as Stems has it, in the order
// it comes.
func Telling(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range terms(s) {
		if s := Stem(w); !Small(w) && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// unspaced are the scripts that leave no space between words.
var unspaced = []*unicode.RangeTable{
	unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar,
}

func terms(s string) []string {
	var out []string
	for _, w := range Of(s) {
		letters := []rune(w)
		if len(letters) < 3 || !strings.ContainsFunc(w, func(r rune) bool { return unicode.In(r, unspaced...) }) {
			out = append(out, w)
			continue
		}
		for i := range len(letters) - 1 {
			out = append(out, string(letters[i:i+2]))
		}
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
	if utf8.RuneCountInString(s) <= most {
		return s
	}
	return string([]rune(s)[:most]) + "…"
}
