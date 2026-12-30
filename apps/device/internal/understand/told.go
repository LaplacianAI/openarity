package understand

import (
	"context"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// Deed is something an agent is about to do that cannot be taken back, as the person would be
// asked about it.
type Deed struct {
	Text  string   // "“Friday works.” Send it to Dana?"
	To    []string // everyone who gets it
	Holds string   // all the text that goes along
	Files []string // and the files, by name
	Set   []string // and how it is set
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

// address is one of a person.
var address = regexp.MustCompile(`[\pL\pM\pN._%+-]+@[\pL\pM\pN-]+(?:\.[\pL\pM\pN-]+)+`)

// Is looks at the rules first, which no model turns round: everyone who gets it has to be named in
// what they said, and so has each file. Where nobody can tell, or the model would not see all of it,
// they did not say so.
func (t Told) Is(ctx context.Context, said string, d Deed) bool {
	for _, who := range d.To {
		if !named(who, said) {
			return false
		}
	}
	for _, f := range d.Files {
		if !named(strings.TrimSuffix(f, filepath.Ext(f)), said) {
			return false
		}
	}
	set := strings.Join(d.Set, "; ")
	if utf8.RuneCountInString(d.Holds) > holdsMost || utf8.RuneCountInString(set) > holdsMost {
		return false
	}
	if t.Model == nil || words.Plain(said) == "" {
		return false
	}
	if c, comes := t.Model.(comes); comes && !c.There() {
		return false
	}
	ctx, done := context.WithTimeout(ctx, placeIn)
	defer done()
	facts := Facts{{"they said", said}, {"the assistant is about to", d.Text}, {"with the text", d.Holds}}
	if set != "" {
		facts = append(facts, Facts{{"set like this", set}}...)
	}
	likely, err := t.Model.Ask(ctx, facts, Question{
		Text: "Did this person ask the assistant for just this?",
		Answers: Facts{
			{askedFor, "yes: what they said asks for this very thing to be done now, and the text says what they said, in other words perhaps"},
			{"they did not", "no: they asked for something else, only wanted to see or write it first, or the text says what they never said"},
		},
	})
	return err == nil && likely[askedFor] >= surelyTold
}

// named is whether they said a name: all of an address, or else each word of it that tells one from
// another. "Priya" is not yet "Priya Nair", nor "Priya’s farewell", which may be a chat of twenty.
func named(name, said string) bool {
	if at := address.FindAllString(name, -1); len(at) > 0 {
		have := address.FindAllString(said, -1)
		return !slices.ContainsFunc(at, func(a string) bool {
			return !slices.ContainsFunc(have, func(h string) bool { return strings.EqualFold(a, h) })
		})
	}
	have := words.Of(address.ReplaceAllString(said, " ")) // one within an address is of that alone
	telling := slices.DeleteFunc(words.Of(name), words.Small)
	return len(telling) > 0 && !slices.ContainsFunc(telling, func(w string) bool { return !slices.Contains(have, w) })
}
