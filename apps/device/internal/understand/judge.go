package understand

import (
	"context"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
)

// Judge asks a small model about a button that no rule knows (act.Judge).
type Judge struct {
	Model Model

	mu    sync.Mutex
	knows map[string]bool // what it said, by the app and the button
}

const (
	yes = "true"
	// judgeIn is how long the model has. The person is asked instead of one that
	// takes longer, as while it starts.
	judgeIn = 2 * time.Second
	// knowsMost is how many buttons are kept: a page may have a new one each time.
	knowsMost = 1000
)

var risky = Question{
	Text: "Does this action send or publish something to other people, delete something, spend or move money, or enter a password?",
	Answers: Facts{
		{yes, "takes effect at once and is hard to undo: sending, posting, submitting, deleting, paying, entering a password"},
		{"false", "anything else: opening, moving around, searching, typing a draft, saving, cancelling"},
	},
}

// Risky is whether pressing a button more likely than not sends, deletes or pays.
// The same button of the same app is asked about once. One in another script than
// the Latin is always taken for one that does: the model was tried in those, and
// took "delete" for harmless in Hindi and in Tamil.
func (j *Judge) Risky(ctx context.Context, app act.App, button string) (bool, error) {
	if strings.ContainsFunc(button, func(r rune) bool { return unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r) }) {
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
	likely, err := j.Model.Ask(ctx, Facts{{"app", app.Name}, {"action", "press button \"" + button + "\""}}, risky)
	if err != nil {
		return false, err
	}
	is := likely[yes] >= .5
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.knows == nil || len(j.knows) == knowsMost {
		j.knows = map[string]bool{}
	}
	j.knows[of] = is
	return is, nil
}
