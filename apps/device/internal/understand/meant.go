package understand

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// Meant tells whether something that was heard is for an agent at all. A microphone that stays on
// hears people talk to others, and an ear makes words of what is none: "Yeah. Hi."
type Meant struct {
	Model Model // or none
}

// meantIn is how long the model has. What it said nothing of in time goes out.
const meantIn = 600 * time.Millisecond

var isMeant = Question{
	Text:    "Someone is at their computer, and a microphone heard this. Is it a request or a question to their computer assistant?",
	YesOrNo: true,
	Answers: Facts{
		{Yes, "asks the assistant to do, open, find, change, write or tell something"},
		{No, "a greeting, thanks, a filler, half a sentence, or talk with another person"},
	},
}

// corrects is how people begin who turn round what goes on.
var corrects = regexp.MustCompile(`(?i)^(?:no|not|wait|actually|instead|hold on|hang on)\b`)

// sighs are what people say before that: "Oh no!"
var sighs = regexp.MustCompile(`(?i)^(?:(?:oh|ah|uh|um|hey|sorry|okay|ok)\b[ ,.!]*)+`)

// Corrects is whether they turn round what was just done: "Oh no! Open it in Chrome."
func Corrects(said string) bool {
	return corrects.MatchString(sighs.ReplaceAllString(words.Plain(said), ""))
}

var (
	// notThere is how they say so before they say where.
	notThere = regexp.MustCompile(`(?i)^not (?:there|here|that one|that)\b`)
	// otherPlace is what is left of a correction where all of it is a place: "use it in the browser".
	otherPlace = regexp.MustCompile(`(?i)^(i meant? )?((?:open|show|do|use|try|put) (?:(?:it|that|this|them) )?)?((?:in|on|from|with|using|at) )?((?:the|my) )?(.+?)(?: (?:app|site|website))?(?: (?:instead|please))*$`)
)

// Elsewhere is whether they turn it round and all they name is where it was opened then: "No, in the
// browser", or "No, Notes" where that is one of its names. site is that it is one. "Actually, show me
// the report" is a wish of its own, and "Actually, in two days" is no place.
func Elsewhere(said string, site bool, names ...string) bool {
	if !Corrects(said) {
		return false
	}
	rest := words.Plain(said)
	for {
		less := sighs.ReplaceAllString(rest, "")
		if at := notThere.FindString(less); at != "" {
			less = less[len(at):]
		} else {
			less = corrects.ReplaceAllString(less, "")
		}
		if less = strings.TrimLeft(less, " ,.!"); less == rest {
			break
		}
		rest = less
	}
	is := otherPlace.FindStringSubmatch(strings.TrimRight(rest, " ,.!?"))
	if is == nil {
		return false
	}
	led, the, called := is[1]+is[2]+is[3] != "", is[4] != "", is[5]
	switch strings.ToLower(called) {
	case "other one", "other":
		return the
	case "browser", "site", "website":
		return site && (led || the)
	}
	return (led || !the) && slices.ContainsFunc(names, func(n string) bool { return words.Calls(n, called) >= words.Ending })
}

// Is is whether it is. Rules look first, so that what is clearly asked for waits for nobody. busy
// is that an agent is at work, which they may correct. Where nobody can tell, it is.
func (m Meant) Is(ctx context.Context, said string, busy bool) bool {
	plain := words.Plain(said)
	if Quickly(said) != None || opening.MatchString(plain) || Points(said) || busy && corrects.MatchString(plain) || m.Model == nil {
		return true
	}
	if c, is := m.Model.(comes); is && !c.There() {
		return true
	}
	ctx, done := context.WithTimeout(ctx, meantIn)
	defer done()
	likely, err := m.Model.Ask(ctx, Facts{{"heard", said}}, isMeant)
	how, told := likely[Yes]
	return err != nil || !told || how >= .5
}

// Matters is whether something new on the screen matters for what an agent does for them. With no
// model nobody can tell, and the agent looks by itself when it needs to.
type Matters struct{ Model Model }

const (
	// surelyNew is how likely it has to be: a clock or an advert is on every screen.
	surelyNew = .6
	inTheWay  = "in the way"
	isOver    = "finished"
)

// Is tells it by what they asked for, and by the window as it was and as it is, in words.
func (m Matters) Is(ctx context.Context, asked, was, is string) bool {
	if m.Model == nil {
		return false
	}
	if c, comes := m.Model.(comes); comes && !c.There() {
		return false
	}
	ctx, done := context.WithTimeout(ctx, placeIn)
	defer done()
	likely, err := m.Model.Ask(ctx, Facts{{"the assistant is doing", asked}, {"the screen was", was}, {"the screen is now", is}}, Question{
		Text: "Something changed on the screen by itself. What is it for the assistant?",
		Answers: Facts{
			{inTheWay, "it stops the work or asks something first: an error, a warning, a question with buttons, a sign-in, something that did not work"},
			{isOver, "what was started is done: complete, successful, finished, passed, ready"},
			{"nothing", "it changes nothing for the work: a clock, a counter or a percentage that goes on, an advert, saved, seen, somebody else, news"},
		},
	})
	return err == nil && likely[inTheWay]+likely[isOver] >= surelyNew
}
