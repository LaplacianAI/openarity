package words

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// alike are letters that an ear takes for one another in a name, each with what stands for it.
// The longer ones come first: "sch" is no "ch".
var alike = [][2]string{
	{"sch", "s"},
	{"sh", "s"},
	{"ch", "c"},
	{"ph", "f"},
	{"bh", "b"},
	{"dh", "d"},
	{"th", "t"},
	{"gh", "g"},
	{"kh", "k"},
	{"jh", "j"},
	{"ck", "k"},
	{"ee", "i"},
	{"ea", "i"},
	{"oo", "u"},
	{"ou", "u"},
	{"aa", "a"},
	{"ey", "i"},
	{"y", "i"},
	{"w", "v"},
	{"z", "s"},
	{"q", "k"},
	{"c", "k"},
	{"x", "ks"},
}

// silent is what ends a name in writing alone.
var silent = regexp.MustCompile(`([aeo])h$|(l)le$`)

// Sound is a name as it is said aloud, more or less: "Meenakshi" and "Minakshi" are one, and so are
// "Prabhakaran" and "Prabakaran". It is for comparing alone. There is none for a name with a digit in
// it, or a letter that is not Latin.
func Sound(name string) string {
	var out strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(name)) {
		switch {
		case r >= 'a' && r <= 'z':
			out.WriteRune(r)
		case unicode.IsDigit(r), unicode.IsLetter(r):
			return ""
		}
	}
	s := out.String()
	if short, is := strings.CutSuffix(s, "ea"); is { // two sounds, at the end of a name: "Andrea"
		s = short + "ia"
	}
	s = silent.ReplaceAllString(s, "$1$2") // Sarah is Sara to an ear, and Isabelle is Isabel
	for _, a := range alike {
		s = strings.ReplaceAll(s, a[0], a[1])
	}
	return string(slices.Compact([]byte(s))) // however often a letter is written
}
