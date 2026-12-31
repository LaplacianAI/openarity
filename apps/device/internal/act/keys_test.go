package act_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	keys "github.com/LaplacianAI/openarity/apps/device/internal/steps"
)

// slow is a computer with an app that does not tell all of its menus in time.
type slow struct{ *pretend.Computer }

func (slow) Shortcut(context.Context, act.App, keys.Keys) (command screen.Item, is bool, err error) {
	return screen.Item{}, false, errors.New("it does not answer")
}

// Keys may send a mail, and only the menus say so. Where these cannot be read, what is
// harmless in every app is pressed all the same, and nothing else.
func TestKeysThatNobodyCanTellAreNotPressed(t *testing.T) {
	t.Parallel()
	for step, want := range map[string]string{`key shift+cmd+d`: "", `key cmd+return`: "", `key esc`: "Mail: keys esc", `key page down`: "Mail: keys page down"} {
		on := pretend.New(&pretend.Program{App: act.App{Name: "Mail"}, Draw: func() []screen.Item {
			return []screen.Item{{Kind: screen.Window, Name: "Inbox", Parent: -1, Enabled: true, W: 500, H: 500}}
		}})
		app, _ := on.Front(t.Context())
		r := act.New(slow{on}, &person{}, nil, app, "press it").Run(t.Context(), screen.List{}, steps(step), nil)
		if got := strings.Join(on.Did(), ", "); got != want || (r.Next == act.Failed) != (want == "") {
			t.Errorf("%s: did %q and gives %+v, want %q", step, got, r, want)
		}
	}
}
