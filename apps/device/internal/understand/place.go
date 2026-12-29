package understand

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// Place is somewhere on their computer that they were at before, in any app: what it is called
// there, and what they Said as it was opened.
type Place struct {
	Is   string
	Said []string
}

var (
	// later is what is for another time, or for each time.
	later = regexp.MustCompile(`(?i)\b(?:every|remind|reminders?|remember|each (?:day|morning|evening|week|hour))\b`)
	// hands is how people begin who have somebody else do it, up to who that is.
	hands = regexp.MustCompile(`(?i)^` + lead + `(?:ask|tell|have|let|get|give) (?:the |my |our )?`)
)

const (
	// goesTo is how likely it has to be that something begins at a place, for that to be opened
	// (TestTheModelItself has how often it is right).
	goesTo = .5
	// placeIn is how long the model has. What it said nothing of in time is for an agent alone.
	placeIn = 900 * time.Millisecond
	// placesMost is how many places it is asked about at once: each takes it time.
	placesMost = 5

	elsewhereYet = "elsewhere"
)

// Places tells at which place something begins that they say. It knows no app and no site: there
// are only those that they were at.
type Places struct{ Model Model }

// Of is the one of all places where something begins that they said, by its number, or none, which
// it also is where nobody is sure. Those that they were at last come first. agents are whom they can
// turn to, by name: what is for one of them is no wish to open something here.
func (p Places) Of(ctx context.Context, said string, all []Place, agents []string) (at int, is bool) {
	plain := words.Plain(said)
	if p.Model == nil || len(all) == 0 || plain == "" || Quickly(said) != None || later.MatchString(plain) || others(plain, agents) {
		return 0, false
	}
	if c, is := p.Model.(comes); is && !c.There() {
		return 0, false
	}
	ctx, done := context.WithTimeout(ctx, placeIn)
	defer done()
	some := likeliest(plain, all)
	q := whichPlace(all, some)
	likely, err := p.Model.Ask(ctx, Facts{{"they say", said}}, q)
	if err != nil {
		return 0, false
	}
	for i, at := range some {
		if likely[q.Answers[i].Name] >= goesTo {
			return at, true
		}
	}
	return 0, false
}

// whichPlace is at which of some places it begins, if at one. Each goes by a word of what they said
// there: by a number the model was right about half as often.
func whichPlace(all []Place, some []int) Question {
	q := Question{Text: "What does this person want from the assistant on their computer?"}
	for _, i := range some {
		var said []string
		for _, s := range all[i].Said {
			said = append(said, "“"+s+"”")
		}
		q.Answers = append(q.Answers, Fact{nameOf(all[i], q.Answers), fmt.Sprintf("where they were as they said %s: %s", strings.Join(said, ", "), all[i].Is)})
	}
	q.Answers = append(q.Answers, Fact{elsewhereYet, "nowhere of these: a question, talk, a reminder, a search on the web, or work for somebody else"})
	return q
}

// nameOf is a short name of a place, in their own words, that none of the others has.
func nameOf(p Place, taken Facts) string {
	short := ""
	for _, said := range p.Said {
		if called := Opened(said); called != "" { // "can you open my mail" says it
			short = strings.ToLower(called)
			break
		}
		if telling := strings.Join(words.Telling(said), " "); telling != "" && (short == "" || len(telling) < len(short)) {
			short = telling
		}
	}
	short = cmp.Or(short, p.Is)
	name := short
	for n := 2; name == "" || name == elsewhereYet || slices.ContainsFunc(taken, func(f Fact) bool { return f.Name == name }); n++ {
		name = strings.TrimSpace(short + " " + strconv.Itoa(n))
	}
	return name
}

// likeliest are the places that the model is asked about, by their numbers: those that have words
// of what was said, and then those they were at last.
func likeliest(said string, all []Place) []int {
	have, fit := words.Stems(said), make([]int, len(all))
	order := make([]int, len(all))
	for i, p := range all {
		order[i] = i
		for w := range words.Stems(p.Is + " " + strings.Join(p.Said, " ")) {
			if have[w] && !words.Small(w) {
				fit[i]++
			}
		}
		for _, before := range p.Said {
			if called := words.Of(Opened(before)); len(called) > 0 && !slices.ContainsFunc(called, func(w string) bool { return !have[words.Stem(w)] }) {
				fit[i] += 2 // by what they call it
			}
		}
	}
	slices.SortStableFunc(order, func(a, b int) int { return fit[b] - fit[a] })
	return order[:min(len(order), placesMost)]
}

// others is whether somebody else is to do it: "tell Coder to fix the server".
func others(plain string, agents []string) bool {
	at := hands.FindStringIndex(plain)
	if at == nil {
		return false
	}
	return slices.ContainsFunc(agents, func(name string) bool {
		name = words.Plain(name)
		rest, is := strings.CutPrefix(strings.ToLower(plain[at[1]:]), strings.ToLower(name))
		return name != "" && is && (rest == "" || rest[0] == ' ' || rest[0] == ',')
	})
}
