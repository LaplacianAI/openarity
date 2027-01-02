package act

import (
	"strings"
	"unicode"

	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
)

// since is what was done since the agent last saw the window. A step may say to type where the
// cursor is, as the field of a window that is yet to open has no name for it. That window may be
// slow, or never come, and then the cursor is in the old one still, whose words would be lost.
type since struct {
	acted bool        // something was done
	hangs bool        // and the last of it may have opened a list (hangsAfter)
	meant screen.Item // the field that the last step named or clicked, where the cursor is to be
	app   App         // and the window as it was first read since then
	was   screen.View
}

// hangsAfter is whether a step may open a list or a menu that is gone once its window scrolls: words are typed, and a
// place is clicked. What is named next is in that, or nowhere.
// A scroll at a place, which may be in it, or a place that is pointed at leaves it as it is.
func (b since) hangsAfter(s steps.Step) bool {
	return s.Verb == steps.Type || s.Verb == steps.Add || clicking(s.Verb) || b.hangs && (s.Verb == steps.Scroll && s.On.Point || s.Verb == steps.Hover)
}

// mayBeHere is whether the cursor is where it is meant to be. That is so in the field that the last
// step named, and where nothing was done since the agent saw the window. After that nobody can tell
// for sure, so it goes by what cannot be lost: an empty field that was not there before, or not
// empty, or is of another window, and a text in another window, whose words stay.
func (w *Worker) mayBeHere(v screen.View, f screen.Item) bool {
	b := w.since
	empty := strings.TrimSpace(text(f)) == ""
	if b.meant.Kind.TakesText() && SameThing(b.meant, f) && b.meant.Of == f.Of {
		return true
	}
	if !b.acted {
		return empty || f.Kind == screen.Document || w.told(f)
	}
	another := b.app != w.app || !sameTitle(b.was.Title(), v.Title())
	if !empty {
		return another && f.Kind == screen.Document
	}
	at := b.was.Place(f, w.wrote()...)
	return another || at < 0 || strings.TrimSpace(text(b.was[at])) != ""
}

// sameTitle is whether two titles may be of one window: "Carol" is "Carol (1)", and "Notes" may say
// that it is "Notes — Edited".
func sameTitle(a, b string) bool {
	bare := func(s string) string {
		s = strings.TrimSuffix(strings.ToLower(s), "edited")
		return strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) {
				return r
			}
			return -1
		}, s)
	}
	return bare(a) == bare(b)
}
