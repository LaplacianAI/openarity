package act_test

import (
	"context"
	"testing"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// A word of theirs scrolls the app in front, and reads nothing for it. One that is
// never touched stays as it is.
func TestWhatTheyDoByAWordOfTheirOwn(t *testing.T) {
	t.Parallel()
	over, end := context.WithCancel(t.Context())
	end()
	for name, c := range map[string]struct {
		app  act.App
		ctx  context.Context
		want []string
	}{
		"any app":          {act.App{Name: "Board"}, t.Context(), []string{"Board: scroll up false", "Board: scroll up true", "Board: back"}},
		"one for secrets":  {act.App{Name: "1Password"}, t.Context(), nil},
		"the settings":     {act.App{Name: "Systemeinstellungen", Kind: act.Locked}, t.Context(), nil},
		"none can be seen": {act.App{Name: "Board"}, over, nil},
	} {
		on := pretend.New(&pretend.Program{App: c.app, Draw: func() []screen.Item { return nil }})
		for _, err := range []error{act.Scroll(c.ctx, on, false), act.Scroll(c.ctx, on, true), act.Back(c.ctx, on)} {
			if (err == nil) != (c.want != nil) {
				t.Errorf("%s: %v, want it done: %v", name, err, c.want != nil)
			}
		}
		equal(t, name, on.Did(), c.want)
		if on.Reads(c.app.Name) != 0 {
			t.Errorf("%s: its window was read", name)
		}
	}
}
