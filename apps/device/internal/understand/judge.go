package understand

import (
	"context"
	_ "embed"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
)

// Judge asks a small model about a button that no rule knows (act.Judge). With no
// judge they are asked about each of those, and with one only where it says so, or
// cannot tell. What a rule asks about is asked all the same.
type Judge struct {
	Model Model

	// Changed is closed once another model does this, if one can.
	Changed func() <-chan struct{}

	mu    sync.Mutex
	knows map[string]bool // what it said, by the app and the button
	eyes  chan struct{}   // held while it is tried whether it sees
	sees  <-chan struct{} // the model that was found to: closed once it is another
	blind bool            // or that does not
}

const (
	// judgeIn is how long the model has. The person is asked instead of one that
	// takes longer, as while it starts.
	judgeIn = 2 * time.Second
	// knowsMost is how many buttons are kept: a page may have a new one each time.
	knowsMost = 1000
	// labelMost is how long a button's name may be, in letters. A page writes it, and
	// one that is longer may talk the model into something.
	labelMost = 80
)

var risky = Question{
	Text:    "Does this action send or publish something to other people, delete something, spend or move money, or enter a password?",
	YesOrNo: true,
	Answers: Facts{
		{Yes, "takes effect at once and is hard to undo: sending, posting, submitting, deleting, paying, entering a password"},
		{No, "anything else: opening, moving around, searching, typing a draft, saving, cancelling"},
	},
}

var errUntold = errors.New("the small model did not say how likely that is")

// Risky is whether pressing a button more likely than not sends, deletes or pays.
// The same button of the same app is asked about once. One in another script than
// the Latin is always taken for one that does: the model was tried in those, and
// took "delete" for harmless in Hindi and in Tamil. So is one with a name no button
// has.
func (j *Judge) Risky(ctx context.Context, app act.App, button string) (bool, error) {
	if utf8.RuneCountInString(button) > labelMost || strings.ContainsFunc(button, func(r rune) bool { return unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r) }) {
		return true, nil
	}
	of := app.Name + "\x00" + button
	j.mu.Lock()
	known, ok := j.knows[of]
	j.mu.Unlock()
	if ok {
		return known, nil
	}
	ctx, done := context.WithTimeout(ctx, judgeIn)
	defer done()
	likely, err := j.Model.Ask(ctx, Facts{{"app", app.Name}, {"action", "press button " + strconv.Quote(button)}}, risky)
	if err != nil {
		return false, err
	}
	how, ok := likely[Yes]
	if !ok {
		return false, errUntold
	}
	is := how >= .5
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.knows == nil || len(j.knows) == knowsMost {
		j.knows = map[string]bool{}
	}
	j.knows[of] = is
	return is, nil
}

var riskyThere = Question{
	Text:    "The picture shows a button. Does pressing it send or publish something to other people, delete something, or spend or move money?",
	YesOrNo: true,
	Answers: risky.Answers,
}

// seesIn is how long the model has for a picture.
const seesIn = 4 * time.Second

// tried are two pictures whose answers are known: a button that says Delete, and one that says
// Zoom in.
//
//go:embed tried/delete.jpg
var triedYes []byte

//go:embed tried/zoom.jpg
var triedNo []byte

var errBlind = errors.New("the small model takes no pictures")

// RiskyAt is the same of what is in the middle of a picture. It is told none of the agent's words,
// which come from what others wrote. A model that takes no pictures says that all of them are
// harmless, so it has to tell two known ones apart before it is asked anything.
func (j *Judge) RiskyAt(ctx context.Context, app act.App, spot []byte) (bool, error) {
	ctx, done := context.WithTimeout(ctx, 3*seesIn)
	defer done()
	if err := j.canSee(ctx); err != nil {
		return false, err
	}
	how, err := j.there(ctx, app.Name, spot)
	return how >= .5, err
}

func (j *Judge) there(ctx context.Context, app string, spot []byte) (float64, error) {
	ctx, done := context.WithTimeout(ctx, seesIn)
	defer done()
	q := riskyThere
	q.Pictures = [][]byte{spot}
	likely, err := j.Model.Ask(ctx, Facts{{"app", app}}, q)
	if err != nil {
		return 0, err
	}
	how, ok := likely[Yes]
	if !ok {
		return 0, errUntold
	}
	return how, nil
}

// canSee is nil where the model of now tells the two apart. It is tried once for each model.
func (j *Judge) canSee(ctx context.Context) error {
	j.mu.Lock()
	if j.eyes == nil {
		j.eyes = make(chan struct{}, 1)
	}
	turn := j.eyes
	j.mu.Unlock()
	select {
	case turn <- struct{}{}:
		defer func() { <-turn }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if j.sees != nil {
		select {
		case <-j.sees: // it is another by now
		default:
			if j.blind {
				return errBlind
			}
			return nil
		}
	}
	never := make(<-chan struct{})
	changes := never
	if j.Changed != nil {
		changes = j.Changed() // before it is tried, so that no change is missed
	}
	yes, err := j.there(ctx, "Files", triedYes)
	if err != nil {
		return err
	}
	no, err := j.there(ctx, "Files", triedNo)
	if err != nil {
		return err
	}
	if j.sees, j.blind = changes, yes < .5 || no >= .5; j.blind {
		return errBlind
	}
	return nil
}
