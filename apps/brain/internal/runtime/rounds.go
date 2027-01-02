package runtime

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// A run at somebody's computer may look and look: with no step, with one that does
// nothing each time, or for what does not come. Its person sees nothing happen
// meanwhile. So these looks are counted, and after a few in a row the run is asked to
// say where it stands.

const (
	// unchanged is how their computer ends what it says of a step that it did and
	// that changed nothing (the app's internal/act).
	unchanged = ", and nothing changed that can be seen"
	// nothingCame is in what it says of a look that waited for something new, which did
	// not come.
	nothingCame = "nothing changed since your last look"
	// roundsEnd is after how many looks in a row that came to nothing a run is asked
	// to finish: each costs its person seconds in which nothing happens.
	roundsEnd = 4
	stuckEnds = "Nothing came of your last %d looks. Stop calling tools and answer now, in one or two short sentences: " +
		"what is done, what is not, and what you need from them."
	sameAgain = "You did the same before, and it came to nothing then either. Do something else. To wait for something new, look with no step and with picture false. " +
		"Where nothing is left to do, or nothing helps, say so and end."
)

// rounds are the looks of a run that came to nothing, since one that came to something:
// how many in a row, and the last few things that it did for nothing. Two or three that take
// turns come round again as one does that is done over.
type rounds struct {
	row    int
	failed []tried
}

// tried is the steps of a look that changed nothing, and why they stopped, if they did.
type tried struct {
	steps   []string
	problem string
}

func (t tried) is(other tried) bool {
	return t.problem == other.problem && slices.Equal(t.steps, other.steps)
}

// triedMost is how many of these are known.
const triedMost = 3

// again notes one that came to nothing, and is whether it was among the last few.
func (r *rounds) again(t tried) bool {
	known := slices.ContainsFunc(r.failed, t.is)
	r.failed = append(slices.DeleteFunc(r.failed, t.is), t)
	r.failed = r.failed[max(0, len(r.failed)-triedMost):]
	return known
}

// round is what a run is told that goes round. idle is that it looked and gave no step,
// done what came of its steps and problem why these stopped: they may be steps that
// came to nothing before, and do so again. After roundsEnd of these in a row it is to
// end. To wait, or to look for a picture that it had not seen, is neither.
func (c *computer) round(idle bool, done []string, problem string) string {
	if len(c.steps) == 0 && !idle && problem == "" && (nothingNew(done) || len(done) == 0 && !c.onlyWaits) {
		return ""
	}
	nothing := len(c.steps) > 0 && len(done)+len(problem) > 0 &&
		!slices.ContainsFunc(done, func(d string) bool { return !strings.HasSuffix(d, unchanged) })
	same := nothing && c.rounds.again(tried{c.steps, problem})
	switch {
	case idle, same:
	case nothing: // for the first time: it may yet find another way
		c.rounds.row = 0
		return ""
	default:
		c.rounds = rounds{}
		return ""
	}
	c.rounds.row++
	if c.rounds.row >= roundsEnd && c.end != nil && c.end(fmt.Sprintf(stuckEnds, c.rounds.row)) || idle {
		return "" // told to finish, or to act
	}
	return sameAgain
}

const (
	// emptyMost is how many waits in a row may come to nothing, and waitsMost how many
	// there may be while something changes: a clock on the screen does all the time, and
	// a run may wait by one until its person stops it. In four days of real runs two
	// waited 24 and 25 times in a row, and all others three times at most.
	emptyMost = 3
	waitsMost = 8
	waitEnds  = "You waited long enough: what you wait for takes its time, and the person waits with you. Stop calling tools and answer now, in one or two short sentences: " +
		"what is done, and what is still to come. Then, where you have a tool to watch for something, ask whether you are to tell them once it is there. Say nothing of what it may bring."
)

// waits are the looks of a run that only waited, since its last step or the last word of
// its person: how many, and how many of the newest brought nothing.
type waits struct{ all, empty int }

// add counts one more, and is whether that is enough.
func (w *waits) add(empty bool) bool {
	w.all++
	w.empty++
	if !empty {
		w.empty = 0
	}
	return w.empty >= emptyMost || w.all >= waitsMost
}

// nothingNew is whether all that came of a look is that it waited for nothing.
func nothingNew(done []string) bool {
	return len(done) > 0 && !slices.ContainsFunc(done, func(d string) bool { return !strings.Contains(d, nothingCame) })
}

// waited is what a run is told that waits on and on, by looks with no step and no
// picture: it is to end, and may offer to watch for it. A step begins the count anew,
// and so does a word of the person's. A look for a picture, or back, does neither: a run
// that waits may look at one in between. Where it was asked to end before, it is told here.
func (c *computer) waited(ctx context.Context, done []string, problem string) string {
	empty := nothingNew(done)
	switch {
	case len(c.steps) > 0 || problem != "" || len(done) > 0 && !empty:
		c.waits = waits{}
		return ""
	case !c.onlyWaits:
		return ""
	}
	if enough := c.waits.add(empty); !enough {
		return ""
	}
	// Their words cut a wait short, and the run has them next. Where nobody can tell
	// whether they said some, it is not ended on a guess.
	words, err := c.store.HasWords(ctx, c.transcript)
	if err != nil {
		return ""
	}
	if words {
		c.waits = waits{}
		return ""
	}
	if c.end != nil && c.end(waitEnds) {
		return ""
	}
	return waitEnds
}

// told is the texts of what the run takes before its next request. A word of the
// person's begins the counts of its waits and its rounds anew, and so does what their app
// has work go on with: what came to nothing before may be just what they want now. Its word
// of something new on the screen (passing) does not: a clock may be that.
func (c *computer) told(taken []db.TakeSteersUnlessCancelledRow) []string {
	var texts []string
	for _, one := range taken {
		texts = append(texts, one.Text)
		if c != nil && !one.Passing {
			c.waits, c.rounds = waits{}, rounds{}
		}
	}
	return texts
}
