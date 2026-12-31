package understand

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// Mend is a name in what they said that is written as they write it, and what was heard instead. At
// is where it stands, in letters from the start.
type Mend struct {
	At    int    `json:"at"`
	Name  string `json:"name"`
	Heard string `json:"heard"`
}

const (
	// mendsFrom is how many letters a name has at least: a shorter one sounds like too much else.
	mendsFrom = 5
	// wideMost is how many words a name is looked for in: an ear may part one, "Thiru Nelveli".
	wideMost = 3
)

var word = regexp.MustCompile(`[\p{L}\p{M}]+(?:['’][\p{L}\p{M}]+)*`)

// Spell is what they said with their names as they write them: an ear hears "Minakshi", and it is
// Meenakshi whom they know. A name is mended where it is written large, and sounds like exactly one of
// theirs. At the start of a sentence, where every word is large, it has to sound the same. What is a
// name as it is stays, of theirs or of those known besides, or where it stands in the window in front.
func Spell(said string, theirs, known []string, front string) (string, []Mend) {
	at := word.FindAllStringIndex(said, -1)
	is := make([]spokenWord, len(at))
	for i, w := range at {
		is[i] = heardAt(said, w, i == 0)
	}
	names := make([]ofTheirs, 0, len(theirs))
	for _, name := range theirs {
		if n := (ofTheirs{name, words.Sound(name), len(words.Of(strings.ReplaceAll(name, "-", " ")))}); n.sound != "" { // also a short one: it may be who they mean
			names = append(names, n)
		}
	}
	front = plain(front)
	known = slices.Concat(theirs, known)
	var out strings.Builder
	var mends []Mend
	from := 0
	for i := 0; i < len(is); {
		name, wide := meantBy(said, is[i:], names, known, front)
		if name != "" {
			first, end := is[i].from, is[i+wide-1].bare
			out.WriteString(said[from:first])
			mends = append(mends, Mend{utf8.RuneCountInString(out.String()), name, said[first:end]})
			out.WriteString(name)
			from = end
		}
		i += wide
	}
	return out.String() + said[from:], mends
}

// goOn is whether two words may be of one name: "Thiru Nelveli", "release-bot", "A. G. Larasi".
func goOn(said string, a, b spokenWord) bool {
	switch said[a.to:b.from] {
	case " ", "-":
		return a.bare == a.to
	case ".", ". ":
		return utf8.RuneCountInString(said[a.from:a.to]) == 1
	}
	return false
}

// Heard is a line as it was heard, by what was mended in it.
func Heard(text string, mends []Mend) string {
	letters := []rune(text)
	for _, m := range slices.Backward(mends) {
		letters = slices.Concat(letters[:m.At:m.At], []rune(m.Heard), letters[m.At+utf8.RuneCountInString(m.Name):])
	}
	return string(letters)
}

// Still is what is mended in a line that they wrote on: the names that still stand in it, wherever that
// is by now, each as a word of its own.
func Still(text string, mends []Mend) (still []Mend) {
	taken := map[int]bool{}
	for _, m := range mends {
		for from := 0; ; {
			at := strings.Index(text[from:], m.Name)
			if at < 0 {
				break
			}
			at += from
			from = at + len(m.Name)
			before, _ := utf8.DecodeLastRuneInString(text[:at])
			after, _ := utf8.DecodeRuneInString(text[from:])
			if !taken[at] && !ofWord(before) && !ofWord(after) {
				taken[at] = true
				still = append(still, Mend{utf8.RuneCountInString(text[:at]), m.Name, m.Heard})
				break
			}
		}
	}
	slices.SortFunc(still, func(a, b Mend) int { return cmp.Compare(a.At, b.At) })
	return still
}

// ofWord is whether a sign is a part of a word.
func ofWord(r rune) bool { return unicode.In(r, unicode.L, unicode.M, unicode.N) }

// ofTheirs is a name of theirs, how it sounds, and how many words it has.
type ofTheirs struct {
	name, sound string
	words       int
}

// spokenWord is a word of what they said, and where it stands: bare is where it ends without the s
// that says whose something is.
type spokenWord struct {
	from, bare, to int
	begins         bool // a sentence, so that it is written large whatever it is
	large          bool
	never          bool // it is in no name: "I", a day, all in large letters, or a part of an address
}

func heardAt(said string, at []int, first bool) spokenWord {
	w := spokenWord{from: at[0], bare: at[1], to: at[1], begins: first}
	is := said[at[0]:at[1]]
	if short := strings.TrimSuffix(strings.TrimSuffix(is, "'s"), "’s"); short != "" {
		is, w.bare = short, at[0]+len(short)
	}
	w.begins = first || ends(said[:at[0]])
	letters := []rune(is)
	w.large = unicode.IsUpper(letters[0])
	w.never = ofAddress(token(said, at)) ||
		myself.MatchString(strings.ReplaceAll(said[at[0]:at[1]], "’", "'")) || days.MatchString(is) || len(letters) > 1 && !strings.ContainsFunc(is, unicode.IsLower)
	return w
}

// token is all that stands around a word with no space in between.
func token(said string, at []int) string {
	from := strings.LastIndexFunc(said[:at[0]], unicode.IsSpace) + 1
	to := strings.IndexFunc(said[at[1]:], unicode.IsSpace)
	if to < 0 {
		return said[from:]
	}
	return said[from : at[1]+to]
}

// addressed is a part of an address, of the name of a file, or of a tag: in one no name is mended.
var addressed = regexp.MustCompile(`[@_/\\#\d]|\pL\pL\.\pL`)

func ofAddress(token string) bool { return addressed.MatchString(token) }

// ends is whether a sentence, or a line, is over with this, and not only a "Dr.".
func ends(before string) bool {
	text := strings.TrimRightFunc(before, unicode.IsSpace)
	if text == before { // what follows stands right after it, as after a quote
		return false
	}
	if strings.Contains(before[len(text):], "\n") {
		return true
	}
	last := text[strings.LastIndexFunc(text, unicode.IsSpace)+1:]
	return strings.ContainsAny(last[max(0, len(strings.TrimRight(last, `"'”’)`))-1):], ".!?") && !titled.MatchString(last)
}

// meantBy is the name of theirs that the next words are, or none, and of how many words.
func meantBy(said string, next []spokenWord, names []ofTheirs, known []string, front string) (name string, wide int) {
	if !next[0].large {
		return "", 1
	}
	type fit struct {
		name        string
		apart, wide int
		odd         int // how many words more or less than the name has
	}
	var best *fit
	stays := 0
	for n := 1; n <= min(wideMost, len(next)); n++ {
		if next[n-1].never || n > 1 && !goOn(said, next[n-2], next[n-1]) {
			break
		}
		is := said[next[0].from:next[n-1].bare]
		if strings.Contains(front, plain(is)) || slices.ContainsFunc(known, func(k string) bool { return Has(k, is) || n == 1 && sameStem(k, is) }) {
			stays = n
			continue
		}
		if name, apart, one := soundsLike(is, n, next[0].begins, names); one {
			f := &fit{name.name, apart, n, max(n-name.words, name.words-n)}
			if best == nil || cmp.Or(cmp.Compare(f.apart, best.apart), cmp.Compare(f.odd, best.odd)) < 0 {
				best = f
			}
		}
	}
	if best == nil || stays >= best.wide || stays > 0 && best.odd > 0 { // that is a name as it is
		return "", max(1, stays)
	}
	return best.name, best.wide
}

// sameStem is whether a word is a name but for its ending: "Planners" are no Planner heard wrong.
func sameStem(name, w string) bool {
	return words.Stem(words.Fold(name)) == words.Stem(words.Fold(w))
}

// soundsLike is the name that so many words sound like, and by how many letters it is off. Where
// several fit it is none. exactly is that a letter more or less is too much.
func soundsLike(is string, wide int, exactly bool, names []ofTheirs) (name ofTheirs, apart int, one bool) {
	sound := words.Sound(is)
	if sound == "" {
		return name, 0, false
	}
	// An ear that parts a name writes each part large: "Thiru Nelveli", but "Chart is" is no Karthik.
	small := slices.ContainsFunc(strings.Fields(is), func(w string) bool { return unicode.IsLower([]rune(w)[0]) })
	best, several := -1, false // the same sound counts before a near one
	for _, n := range names {
		if wide > n.words && small || wide > n.words+1 || n.sound[0] != sound[0] {
			continue
		}
		most := 0
		switch long := len(n.sound); {
		case exactly, long < 5:
		case long < 9:
			most = 1
		default:
			most = 2
		}
		off := words.Apart(sound, n.sound)
		switch {
		case off > most || off > 0 && endsOtherwise(sound, n.sound) || best >= 0 && words.Fold(n.name) == words.Fold(name.name):
		case best < 0 || off == 0 && best > 0:
			name, best, several = n, off, false
		case off == 0 || best > 0:
			several = true
		}
	}
	return name, best, best >= 0 && !several && lettersIn(name.name) >= mendsFrom
}

// endsOtherwise is whether two names end in another sound. Then they are of two people, however near
// they are: Daniel and Daniela, Maria and Mario, Harin and Harini.
func endsOtherwise(a, b string) bool {
	end := func(s string) byte {
		if last := s[len(s)-1]; last != 'e' {
			return last
		}
		return 'i' // which an ear writes for it
	}
	return end(a) != end(b)
}

func lettersIn(s string) (n int) {
	for _, r := range s {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}
