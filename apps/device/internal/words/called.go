package words

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Called is how surely a name is meant by what someone calls it.
type Called uint8

const (
	NotCalled Called = iota
	Within           // some words of it: "premiere" is Adobe Premiere Pro
	Initials         // its first words by their first letters: "vs code" is Visual Studio Code
	Begins           // "final cut" is Final Cut Pro, and "zoom" is zoom.us
	Ending           // "photoshop" is Adobe Photoshop 2026, and "code" Visual Studio Code
	Whole            // all of it, but for a version: "voice memos" is VoiceMemos, and "blender" Blender 4.3
)

// Calls is how surely an app is meant by what someone calls it. People leave out who
// made it and which version it is, and write in one word what it writes in two.
func Calls(name, said string) Called {
	some := Of(said)
	if len(some) == 0 {
		return NotCalled
	}
	best := NotCalled
	for _, all := range [][]string{Of(name), Of(parted(name))} {
		best = max(best, calls(all, some), calls(unversioned(all), some))
	}
	if best < Whole && !slices.ContainsFunc(Telling(said), func(w string) bool { return !kinds[w] }) {
		return NotCalled // "my" is no Find My, and "editor" may be any
	}
	return best
}

// kinds are words that say what kind of app is meant, and not which.
var kinds = stemsOf(strings.Fields("app apps application program tool editor player viewer reader browser client manager launcher utility studio desktop"))

func calls(all, some []string) Called {
	n, m := len(all), len(some)
	switch {
	case n == 0:
	case strings.Join(all, "") == strings.Join(some, ""):
		return Whole
	case m > n:
	case slices.Equal(all[n-m:], some):
		return Ending
	case slices.Equal(all[:m], some):
		return Begins
	}
	for k := 2; k < n; k++ { // one letter alone is no name
		short := ""
		for _, w := range all[:k] {
			short += string([]rune(w)[:1])
		}
		if short+strings.Join(all[k:], "") == strings.Join(some, "") {
			return Initials
		}
	}
	for i := 1; i+m < n; i++ {
		if slices.Equal(all[i:i+m], some) {
			return Within
		}
	}
	return NotCalled
}

// parted is a name with a space where it only begins a new word by a large letter, or by
// one after a digit: VoiceMemos.
func parted(name string) string {
	var out strings.Builder
	was := ' '
	for _, r := range name {
		if unicode.IsUpper(r) && unicode.IsLower(was) || unicode.IsDigit(r) != unicode.IsDigit(was) && ofWord(r) && ofWord(was) {
			out.WriteByte(' ')
		}
		out.WriteRune(r)
		was = r
	}
	return out.String()
}

// editions are words at the end of a name that say which of several it is, as a number does.
var editions = []string{"v", "version", "cc", "apple", "silicon", "arm64", "intel", "universal"}

// unversioned is a name without the version at its end.
func unversioned(all []string) []string {
	for len(all) > 1 {
		last := all[len(all)-1]
		if _, err := strconv.Atoi(last); err != nil && !slices.Contains(editions, last) {
			break
		}
		all = all[:len(all)-1]
	}
	return all
}

// SameApp is whether two names are of one app, but for its version.
func SameApp(a, b string) bool {
	return slices.Equal(unversioned(Of(parted(a))), unversioned(Of(parted(b))))
}

// Meant is which of some names someone means by what they call it: the one it fits best,
// the newest of several versions, and the shortest. Where several others fit as well it is
// none, and these are they.
func Meant(names []string, said string) (name string, several []string) {
	best := NotCalled
	for _, n := range names {
		switch fit := Calls(n, said); {
		case fit == NotCalled || fit < best:
			continue
		case fit > best:
			best, several = fit, nil
		}
		several = append(several, n)
	}
	if best == NotCalled {
		return "", nil
	}
	slices.SortStableFunc(several, func(a, b string) int {
		return cmp.Or(cmp.Compare(len(unversioned(Of(parted(a)))), len(unversioned(Of(parted(b))))), -slices.Compare(version(a), version(b)))
	})
	first := unversioned(Of(parted(several[0])))
	if slices.ContainsFunc(several, func(n string) bool {
		all := Of(parted(n)) // "Visual Studio Code - Insiders" is one more of the first
		return len(all) < len(first) || !slices.Equal(all[:len(first)], first)
	}) {
		return "", several
	}
	return several[0], nil
}

// version is the numbers in a name.
func version(name string) (out []int) {
	for _, w := range Of(parted(name)) {
		if n, err := strconv.Atoi(w); err == nil {
			out = append(out, n)
		}
	}
	return out
}

var (
	// opens are words that want an app in front, and leads those that one is spoken of
	// with. between may stand after the first. "To" is one of them only after goes: else it
	// begins what they do, as in "I have to drive home".
	opens   = strings.Fields("open reopen launch start run")
	leads   = strings.Fields("in into inside on onto with from via use using")
	goes    = strings.Fields("switch go change move jump back over it this that them these those")
	between = strings.Fields("up the my our")
)

// CallsAny is whether someone called an app by its name anywhere in what they said. A part
// of a name may be any word, as "time" is of Time Machine. So that counts only where the
// name of an app would stand: "open photoshop", "put it in word".
func CallsAny(name, said string) bool {
	const most = 5 // words of a name
	all := Of(said)
	for i := range all {
		for j := i + 1; j <= min(len(all), i+most); j++ {
			switch fit := Calls(name, strings.Join(all[i:j], " ")); {
			case fit == Whole, fit == Initials, fit != NotCalled && led(all[:i]):
				return true
			}
		}
	}
	return false
}

// led is whether the name of an app would come after some words.
func led(said []string) bool {
	if n := len(said); n > 0 && (slices.Contains(leads, said[n-1]) || n > 1 && said[n-1] == "to" && slices.Contains(goes, said[n-2])) {
		return true
	}
	for len(said) > 0 && slices.Contains(between, said[len(said)-1]) {
		said = said[:len(said)-1]
	}
	return len(said) > 0 && slices.Contains(opens, said[len(said)-1])
}
