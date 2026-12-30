package understand

import (
	"context"
	"regexp"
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

// otherPlace is what is left of that where all they say is another place.
var otherPlace = regexp.MustCompile(`(?i)^(?:(?:(?:open|show|do|use|try|put) (?:it|that|this|them) )?(?:in|on|from|with|using|at)(?: [\pL\pN'’.-]+){1,4}|(?:i meant? )?(?:the|my)(?: [\pL\pN'’.-]+){1,2})$`)

// Elsewhere is whether they turn it round and name another place for it, and nothing more: "No, in
// the browser". "Actually, show me the report" is a wish of its own.
func Elsewhere(said string) bool {
	rest := words.Plain(said)
	for {
		less := strings.TrimLeft(corrects.ReplaceAllString(sighs.ReplaceAllString(rest, ""), ""), " ,.!")
		if less == rest {
			break
		}
		rest = less
	}
	return Corrects(said) && otherPlace.MatchString(rest) && !further.MatchString(rest)
}

// further is that something else is said with it.
var further = regexp.MustCompile(`(?i)\b(?:and|then|but|to)\b`)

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
