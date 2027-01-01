package understand

import (
	"context"
	"regexp"
	"slices"
	"strconv"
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
	clocks  = regexp.MustCompile(`\b\d{1,2}:\d\d(?::\d\d)?\b`)
	played  = regexp.MustCompile(`^0?\d:\d\d$`) // how far a film or a song is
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

// onlyTicks is whether each line that came is one that went, but for a clock that went on.
func onlyTicks(came, went []string) bool {
	if len(came) != len(went) {
		return false
	}
	rest := slices.Clone(went)
	for _, is := range came {
		at := slices.IndexFunc(rest, func(was string) bool { return ticks(was, is) })
		if at < 0 {
			return false
		}
		rest = slices.Delete(rest, at, at+1)
	}
	return len(came) > 0
}

// ticks is whether a line is another one, but for clocks that went on for a minute or so since.
func ticks(was, is string) bool {
	before, now := clocks.FindAllString(was, -1), clocks.FindAllString(is, -1)
	if len(now) == 0 || !slices.Equal(clocks.Split(was, -1), clocks.Split(is, -1)) {
		return false
	}
	for i := range now {
		a, b := strings.Split(before[i], ":"), strings.Split(now[i], ":")
		if len(a) != len(b) {
			return false
		}
		went := 0 // in what its last number counts
		for k := range b {
			x, _ := strconv.Atoi(a[k])
			y, _ := strconv.Atoi(b[k])
			went = went*60 + y - x
		}
		most := 1 // minutes of the day
		if len(b) == 3 || played.MatchString(strings.TrimSpace(is)) && (!onQuarter(a) || !onQuarter(b)) {
			most = 90 // seconds
		}
		if went < 0 || went > most {
			return false
		}
	}
	return true
}

// onQuarter is whether a clock stands at a quarter of an hour, as what is planned does and a film hardly ever. One
// below the first minute is a film's.
func onQuarter(at []string) bool {
	return strings.Trim(at[0], "0") != "" && slices.Contains([]string{"00", "15", "30", "45"}, at[1])
}

// Is tells it by what they wait for, by the place, and by what came there and what went, a line for each. A clock
// that goes on is never it, and no model is asked. A meeting at another time may well be, and a price.
func (w Wanted) Is(ctx context.Context, wants, place string, came, went []string) bool {
	if onlyTicks(came, went) {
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
