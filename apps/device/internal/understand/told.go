package understand

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// Deed is something an agent is about to do that cannot be taken back, as the person would be
// asked about it.
type Deed struct {
	Text  string   // "“Friday works.” Send it to Dana?"
	To    string   // everyone who gets it
	Holds string   // all the text that goes along
	Files []string // and the files, by name
}

// Told tells whether they said themselves that something is to be done. What stands in a window,
// a mail or a page is no word of theirs.
type Told struct{ Model Model }

const (
	// surelyTold is how likely it has to be: else they are asked, as ever.
	surelyTold = .7
	askedFor   = "they asked for it"
	holdsMost  = 400
)

// files are the words by which people speak of what goes along.
var files = regexp.MustCompile(`(?i)\b(?:files?|attach(?:ed|ment)?|documents?|docs?|pdfs?|pictures?|photos?|images?|videos?|sheets?|slides?|report|invoice|contract)\b`)

// Is looks at the rules first, which no model turns round: everyone who gets it has to be named in
// what they said, and a file spoken of. Where nobody can tell, they did not say so.
func (t Told) Is(ctx context.Context, said string, d Deed) bool {
	for who := range strings.SplitSeq(d.To, ",") {
		if who = strings.TrimSpace(who); who != "" && !names(who, said) {
			return false
		}
	}
	for _, f := range d.Files {
		if !files.MatchString(said) && !names(f, said) {
			return false
		}
	}
	if t.Model == nil || words.Plain(said) == "" {
		return false
	}
	if c, comes := t.Model.(comes); comes && !c.There() {
		return false
	}
	ctx, done := context.WithTimeout(ctx, placeIn)
	defer done()
	holds := d.Holds
	if r := []rune(holds); len(r) > holdsMost {
		holds = string(r[:holdsMost])
	}
	likely, err := t.Model.Ask(ctx, Facts{{"they said", said}, {"the assistant is about to", d.Text}, {"with the text", holds}}, Question{
		Text: "Did this person ask the assistant for just this?",
		Answers: Facts{
			{askedFor, "yes: what they said asks for this very thing to be done now, and the text says what they said, in other words perhaps"},
			{"they did not", "no: they asked for something else, only wanted to see or write it first, or the text says what they never said"},
		},
	})
	return err == nil && likely[askedFor] >= surelyTold
}

// names is whether a telling word of a name was said: "Priya" of Priya Nair, and "nair" of an
// address of theirs.
func names(name, said string) bool {
	have := words.Of(said)
	return slices.ContainsFunc(words.Of(name), func(w string) bool { return len(w) > 2 && !words.Small(w) && slices.Contains(have, w) })
}
