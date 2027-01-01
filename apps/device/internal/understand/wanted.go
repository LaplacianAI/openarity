package understand

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// Wanted is whether what changed somewhere is what they wait for. It says no only where it is sure: what it lets
// through is looked at once more, and of what it holds back they never hear.
type Wanted struct{ Model Model }

const (
	askedToKnow = "what they asked for"
	goesOn      = "not there yet"
	otherThing  = "something else"
	// likelyIt is how likely it has to be, and surelyIt where numbers alone changed, or things only went: that
	// is mostly something that goes on, or somebody who tidies up.
	likelyIt = .5
	surelyIt = .75
	// wantedIn is how long it may take: nobody waits for it.
	wantedIn = 10 * time.Second
	sideMost = 600 // letters
)

var (
	clocks  = regexp.MustCompile(`\b\d{1,2}[:.]\d\d(?:[:.]\d\d)?(?: ?[ap]\.?m\b)?`)
	numbers = regexp.MustCompile(`\d[\d.,:]*`)
)

// without is what some lines say with nothing in the place of what p finds.
func without(p *regexp.Regexp, lines []string) []string {
	out := make([]string, len(lines))
	for i, s := range lines {
		out[i] = p.ReplaceAllString(s, "#")
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Is tells it by what they wait for, by the place, and by what came there and what went, a line for each. A clock
// that goes on is never it, and no model is asked.
func (w Wanted) Is(ctx context.Context, wants, place string, came, went []string) bool {
	if len(came) == len(went) && slices.Equal(without(clocks, came), without(clocks, went)) {
		return false
	}
	if w.Model == nil {
		return true
	}
	if c, comes := w.Model.(comes); comes && !c.There() {
		return true
	}
	ctx, done := context.WithTimeout(ctx, wantedIn)
	defer done()
	facts := Facts{{"the person said", wants}, {"place", place}}
	for _, side := range []struct {
		name  string
		lines []string
	}{{"before", went}, {"now", came}} {
		if len(side.lines) > 0 {
			facts = append(facts, Fact{side.name, words.Cut(strings.Join(side.lines, " · "), sideMost)})
		}
	}
	likely, err := w.Model.Ask(ctx, facts, Question{
		Text: "What is this news for the person?",
		Answers: Facts{
			{askedToKnow, "it is what they want to know of, or it is of that kind: it came, it is done, or it failed"},
			{goesOn, "it is still going on: a percentage, a count, minutes left"},
			{otherThing, "it is about another thing or another person"},
		},
	})
	bar := likelyIt
	if len(came) == 0 || slices.Equal(without(numbers, came), without(numbers, went)) {
		bar = surelyIt
	}
	return err != nil || likely[askedToKnow] >= bar
}
