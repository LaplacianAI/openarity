package screen

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// Fit is how surely something goes by a name.
type Fit uint8

const (
	None   Fit = iota
	Within     // the name is in what it is called, as Dana is in "Forward to Dana"
	Start      // what it is called starts with the name, as "Reply all" does with Reply
	Whole      // it is called that
)

// name is a name to look for, read once for all that may go by it.
type name struct {
	plain, raw, signs string
	words             []string
}

func newName(s string) name {
	return name{plain: plain(s), raw: words.Fold(s), signs: signs(s), words: words.Of(s)}
}

// fits is how surely something of this label goes by the name. Only whole
// words count, so that OK is not in "Book flight". Where a script leaves no
// space between words, that is the whole name: 削除 is not in 削除しない, "do
// not delete". Signs that change what is meant count too: Zoom - is not Zoom +.
func (n name) fits(label string) Fit {
	if n.plain == "" { // "…" and the like are names too
		if n.raw != "" && words.Fold(label) == n.raw {
			return Whole
		}
		return None
	}
	if n.signs == "" {
		if label = icon.ReplaceAllString(label, ""); strings.ContainsAny(label, "🚫⛔") {
			return None
		}
	}
	if plain(label) == n.plain {
		return Whole
	}
	all, has := words.Of(label), signs(label)
	at := within(all, n.words)
	switch {
	case at < 0, !strings.Contains(has, n.signs), denied(all, at, at+len(n.words)):
		return None
	case len(all) == len(n.words) && has == n.signs:
		return Whole
	case at == 0:
		return Start
	}
	return Within
}

// icon is a picture before a name, as in "🗑 Delete", but for one that denies it.
var icon = regexp.MustCompile(`^(?:[^\P{So}🚫⛔]|[\p{Sk}\x{FE0F}\x{200D}])+ ?`)

// denied is whether some words of a label, from one place to another, mean the
// opposite with what stands around them: "Never ask me to delete" is not Delete.
// What denies farther off, or after them, is about something else, as in "Sign
// in without a password".
func denied(all []string, from, to int) bool {
	return slices.ContainsFunc(all[max(0, from-4):from], func(w string) bool { return slices.Contains(denies, w) }) ||
		to < len(all) && slices.Contains(deniesAfter, all[to])
}

// denies are the words that deny what comes after them, and deniesAfter those
// that deny what comes before, in the languages they are known for.
var (
	denies = strings.Fields(`
	not no never don't dont can't cannot won't without cancel stop undo
	nicht kein keine ohne nie ne pas non sans jamais nunca sin não nao sem senza niet geen zonder ikke inte ej uden utan nej
	nie bez не нет без hayır नहीं मत न لا بدون`)
	deniesAfter = strings.Fields(`nicht niet ikke inte ej pas değil yok नहीं मत न வேண்டாம் வேண்டா இல்லை`)
)

// within is where some words stand in others, one after the other, or -1.
func within(all, some []string) int {
	if len(some) == 0 {
		return -1
	}
	for i := range len(all) - len(some) + 1 {
		if slices.Equal(all[i:i+len(some)], some) {
			return i
		}
	}
	return -1
}

// signs is what of a name is signs that change its meaning: C# and C++, £10
// and $10, Sort ↑ and Sort ↓, a thumb up and one down. A hyphen in a word and a
// dash between two are none.
func signs(s string) string {
	r := []rune(decorated(s))
	var out strings.Builder
	for i, c := range r {
		before, after := i > 0 && r[i-1] != ' ', i+1 < len(r) && r[i+1] != ' '
		last, digit := i+1 == len(r), after && unicode.IsDigit(r[i+1])
		if c == '-' && (last || digit && !before) || strings.ContainsRune("#%", c) || unicode.IsSymbol(c) {
			out.WriteRune(c)
		}
	}
	return out.String()
}

// decorated is a name as names are compared: folded, its brackets round as a
// list shows them, and with no plus before it, which many a button for
// something new has.
func decorated(s string) string {
	return strings.TrimPrefix(words.Fold(round.Replace(s)), "+ ")
}

// plain is a name with no signs around it that mean nothing.
func plain(s string) string { return words.Plain(decorated(s)) }

// menuName is plain for a menu's command, which may end in dots or be written
// so.
func menuName(name string) string { return strings.TrimSpace(strings.TrimRight(plain(name), ".…")) }
