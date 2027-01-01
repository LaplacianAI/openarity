package act

import (
	"context"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// Person is who the work is for, reached through what they see and hear.
type Person interface {
	// MayUse is whether they let the agent work in an app: its words then go to
	// their team's agents. They are asked once for each app. One that is not
	// open yet is known by its name alone. Where it is bare, a yes lets agents see it too.
	MayUse(ctx context.Context, app App, bare bool) (bool, error)
	// MaySee is whether they let agents see an app they may use, as a picture of its window.
	// They are asked once, unless a yes to use it said so.
	MaySee(ctx context.Context, app App, bare bool) (bool, error)
	// Sees is that as things stand, as Uses is.
	Sees(app App) bool
	// NoPictures is that the system has to let this app take pictures first.
	NoPictures()
	// Waits is that they have the mouse, and the work goes on once they leave it alone, or
	// that it does.
	Waits(app App, yes bool)
	// Aims is what is about to be done with their mouse.
	Aims(m Mouse)
	// Uses is whether they let agents use an app as things stand. They are never
	// asked, and may have taken a yes back.
	Uses(app App) bool
	// Ask puts a question and waits for what they say to it. changed brings the
	// question anew when what it is about changes while they think, or its Item is
	// somewhere else.
	Ask(ctx context.Context, q Question, changed <-chan Question) (Answer, error)
	// Still is asked after a yes, and right before anything is done to the
	// computer. It waits for as long as it is not known, as while they say
	// something, and an error is why it is not done any more.
	Still(ctx context.Context) error
	// Did tells them what was just done.
	Did(what string)
}

// Question is what the person is asked before something is done.
type Question struct {
	Text string // "“Friday works.” Send it to Dana?"
	Yes  string // what a yes does, as a button says it: "Send"
	// No is what a no does, where that is more than nothing: "Skip it". Later is a third button, for
	// what can wait: "When I pause". Most have neither.
	No, Later string
	// Item is what would be pressed, to show where it is. It may be none, and has no
	// size while its app is behind another.
	Item screen.Item
	// Holds is all the text that would go along, To everyone who gets it, Files
	// the files that the window shows with it, and Set how it is set, where it
	// tells: "Everyone in the company: on". Text has as much of them as fits a
	// sentence, so whoever puts the question shows these beside it.
	Holds, To  string
	Files, Set []string
	// Whom is each of those who get it, by name or address, without a "Cc", and Sends that it goes
	// to someone, whether the window shows whom or not.
	Whom  []string
	Sends bool
	// Spot is a picture of the place that would be clicked, where it is known by that alone.
	Spot []byte

	// Said is what they said for this, and have not had yet: what was done for some words is not
	// done for them again. Grave is that it pays or deletes for good, and Opens that it only opens
	// the address that it Holds.
	Said         string
	Grave, Opens bool
	// Unasked is that they said nothing for any of this work: it began at a time.
	Unasked bool
	// Asked is when Agent asked it first, where nobody answered it then. Both are of such a question alone.
	Asked time.Time
	Agent string

	about string // all that a yes to it is given to
	out   bool   // whether it sends words, or hands them out
}

// Answer is what the person said to a question.
type Answer struct {
	Yes bool
	// Later is the third button (Question.Later).
	Later bool
	// Said is something other than a yes or a no: a change, or another wish. Aloud is that they
	// did not type it.
	Said  string
	Aloud bool
	// Of is the question as it stood when they began to answer. They can only
	// have meant what they saw by then.
	Of Question
}

// Judge is asked about a button no rule knows: whether pressing it sends,
// deletes or pays. With no judge, or one that cannot tell, the person is asked. What
// a rule asks about is asked whatever a judge says.
type Judge interface {
	Risky(ctx context.Context, app App, button string) (bool, error)
	// RiskyAt is the same of what is in the middle of a picture. It is an error where the
	// judge cannot see.
	RiskyAt(ctx context.Context, app App, spot []byte) (bool, error)
}
