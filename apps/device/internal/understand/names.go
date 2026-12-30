package understand

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// wordsName is how many words a name has, at most: more in a row are a title.
const wordsName = 4

var (
	// titled comes before a name, and its point ends no sentence.
	titled = regexp.MustCompile(`(?i)^(?:mr|mrs|ms|mx|dr|prof|st)\.$`)
	// days are written large in any text, and an ear knows them.
	days = regexp.MustCompile(`(?i)^(?:(?:mon|tues|wednes|thurs|fri|satur|sun)days?|january|february|march|april|may|june|july|august|september|october|november|december)$`)
	// myself is written large, and no name.
	myself = regexp.MustCompile(`^I(?:'\p{L}+)?$`)
)

// NewNames are the names in what they meant that were not heard so: "Meenakshi" in "Ask Meenakshi
// whether …", of which "Ask me, Naxi, whether …" was heard. A name is known by its large letters, so
// one that begins a sentence is none: every word is written large there.
func NewNames(heard, meant string) (names []string) {
	had := map[string]bool{}
	for w := range strings.FieldsSeq(heard) {
		had[words.Fold(bare(w))] = true
	}
	var run []string
	isNew := false
	ends := func() {
		name := strings.Join(run, " ")
		if isNew && len([]rune(name)) > 1 && len(run) <= wordsName && !slices.Contains(names, name) {
			names = append(names, name)
		}
		run, isNew = nil, false
	}
	begins := true
	for w := range strings.FieldsSeq(strings.ReplaceAll(meant, "’", "'")) {
		is := bare(w)
		large := strings.IndexFunc(is, unicode.IsUpper)
		if large < 0 || begins && large == 0 && strings.IndexFunc(is[1:], unicode.IsUpper) < 0 || myself.MatchString(is) || days.MatchString(is) {
			ends()
		} else {
			run, isNew = append(run, is), isNew || !had[words.Fold(is)]
		}
		if titled.MatchString(w) {
			begins = false
			continue
		}
		if begins = strings.HasSuffix(strings.TrimRight(w, `"'”’)`), ".") || strings.ContainsAny(strings.TrimRight(w, `"'”’)`), "!?"); !strings.HasSuffix(w, is) { // a comma, or whose it is
			ends()
		}
	}
	ends()
	return names
}

// Has is whether a name comes up in what they said.
func Has(said, name string) bool {
	return strings.TrimSpace(name) != "" && strings.Contains(plain(said), plain(name))
}

// plain is the words of a text alone, for one to be looked for in another.
func plain(s string) string {
	var all []string
	for w := range strings.FieldsSeq(s) {
		if w = words.Fold(bare(w)); w != "" {
			all = append(all, w)
		}
	}
	return " " + strings.Join(all, " ") + " "
}

// bare is a word without what stands around it, and without the s that says whose something is.
func bare(w string) string {
	w = strings.TrimFunc(strings.ReplaceAll(w, "’", "'"), func(r rune) bool { return !unicode.In(r, unicode.L, unicode.M, unicode.N) })
	return strings.TrimSuffix(w, "'s")
}
