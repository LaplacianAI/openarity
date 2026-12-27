package understand

import (
	"context"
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

	mu    sync.Mutex
	knows map[string]bool // what it said, by the app and the button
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
