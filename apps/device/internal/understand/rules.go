// Package understand is what the app makes by itself of something a person said:
// what is done at once, here, and whether the window in front goes along with the
// rest, which is for their agents. It has to be quick, as they are still talking,
// and it never decides who answers.
package understand

import (
	"regexp"
	"strings"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// Quick is something that is done at once, on this computer, with no agent.
type Quick uint8

const (
	None Quick = iota // it is for an agent
	Stop              // all that goes on here
	Mute              // the app hears nothing until they want it to again
	Down              // the window scrolls
	Up
	Back // the app goes back to where it was
	Wait // a question stands a little longer (To)
)

// quick is how each of them is said. In English first, and nothing more than that
// may be said with it: "stop the recording" and "scroll down to the total" are for
// an agent.
var quick = map[Quick]*regexp.Regexp{
	Stop: saying(`(?:stop|cancel|abort|halt)(?: (?:it|that|this|everything|all of it))?|never ?mind|forget (?:it|that|about it)`),
	Mute: saying(`mute(?: yourself| the mic(?:rophone)?)?|stop listening|go to sleep|hang up|(?:good)?bye(?: bye)?`),
	Down: saying(`(?:scroll|page) down` + howFar),
	Up:   saying(`(?:scroll|page) up` + howFar),
	Back: saying(`(?:go|take me) back(?: one)?`),
}

const howFar = `(?: (?:a )?(?:bit|little|little bit|more|further|again))*`

// saying is one of some ways to say a thing, with what people say around it and
// nothing else.
func saying(ways string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)^(?:(?:please|hey|ok|okay|no|now|just|well|um+|uh+|can you|could you|would you|will you)[ ,.!]+)*(?:` + ways + `)(?:[ ,.!]+(?:please|now|for me|thanks|thank you))*$`)
}

// Quickly is the quick thing that was said, or None.
func Quickly(said string) Quick {
	said = words.Plain(said)
	for q, ways := range quick {
		if ways.MatchString(said) {
			return q
		}
	}
	return None
}

var (
	// noes are what is a no to a question and nothing more.
	noes = saying(`no|nope|nah|no (?:thanks|thank you|way)|not (?:now|yet|that|this)|(?:do not|don.?t)(?: (?:do (?:it|that)|send(?: (?:it|that))?|press (?:it|that)|delete (?:it|that)))?(?: yet)?|cancel(?: (?:it|that))?|never ?mind|forget (?:it|that)|leave it`)
	// waits are what gives them time for one.
	waits = saying(`wait|hold on|hang on|(?:(?:wait|give me|hold on|hang on)[ ,]+)?(?:a|one) (?:moment|minute|min|second|sec)|let me (?:see|look|check|think|read(?: (?:it|that))?)`)
)

// To is what they said to a question that is open: a yes or a no and nothing more,
// or something else, which is for the agent that wants it done. "No, make it
// Saturday" is no no. What is quick is no answer, and the question stands: that is
// to be done as ever (session.Heard), and to Wait is nothing to do. "Cancel" is a
// no here, and "stop" is for all that goes on.
func To(q act.Question, said string) (act.Answer, Quick) {
	plain := words.Plain(said)
	switch {
	case act.Yes(said, q.Yes):
		return act.Answer{Yes: true, Of: q}, None
	case noes.MatchString(plain):
		return act.Answer{Of: q}, None
	case waits.MatchString(plain):
		return act.Answer{}, Wait
	}
	if now := Quickly(said); now != None {
		return act.Answer{}, now
	}
	return act.Answer{Said: strings.TrimSpace(said), Of: q}, None
}
