package act_test

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// A new window has a field that nobody can name before it is there. What opens it puts the
// cursor in it, and what comes next is typed there, in the same breath. Where the cursor is
// in none, nothing is typed anywhere.
func TestItIsTypedWhereTheCursorIs(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		cursor string // the field that has it once the window is open
		after  time.Duration
		box    bool
		steps  []string
		typed  string
		fails  string
	}{
		"in the new one":         {"Body", 0, false, []string{`press "New"`, `type here "Buy milk"`}, "Body: Buy milk", ""},
		"that takes a while":     {"Body", 2 * time.Second, false, []string{`press "New"`, `type here "Buy milk"`}, "Body: Buy milk", ""},
		"and then more":          {"Body", 0, false, []string{`press "New"`, `type here "Buy"`, `add here " milk"`}, "Body: Buy milk", ""},
		"in none":                {"", 0, false, []string{`press "New"`, `type here "Buy milk"`}, "", "the cursor is in no field"},
		"in one for a password":  {"Secret", 0, false, []string{`press "New"`, `type here "Buy milk"`}, "", "never filled in"},
		"with a box in front":    {"Body", 0, true, []string{`press "New"`, `type here "Buy milk"`}, "", "a box is in front"},
		"far down is not looked": {"", 0, false, []string{`enter here`}, "", "the cursor is in no field"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				var opened time.Time
				holds, scrolled := map[string]string{}, false
				app := window(act.App{Name: "Pad"}, "Pad", func() []screen.Item {
					out := []screen.Item{item(0, screen.Button, "New"), field(screen.Search, "Find", "")}
					out[0].Focused = c.cursor == "" || time.Since(opened) < c.after // as a button is that was pressed
					if opened.IsZero() || time.Since(opened) < c.after {
						return out
					}
					out = append(out, text(0, "A new page"))
					for _, f := range []screen.Item{field(screen.Field, "Heading", holds["Heading"]), field(screen.Document, "Body", holds["Body"]), field(screen.Password, "Secret", "")} {
						f.Focused = f.Name == c.cursor
						out = append(out, f)
					}
					if c.box {
						out = append(out, item(0, screen.Dialog, "Sure?"))
					}
					return out
				})
				app.Press = func(it screen.Item) {
					if it.Name == "New" {
						opened = time.Now()
					}
				}
				app.Write = func(it screen.Item, s string) { holds[it.Label()] = s }
				app.Scroll = func(bool) { scrolled = true }
				got := run(t, pretend.New(app), &person{}, nil, app.App, "a new page that says buy milk", c.steps...)
				var typed []string
				for f, s := range holds {
					typed = append(typed, f+": "+s)
				}
				if strings.Join(typed, "|") != c.typed || scrolled {
					t.Errorf("typed %q, scrolled %v, want %q", typed, scrolled, c.typed)
				}
				if (got.Next == act.Failed) != (c.fails != "") || !strings.Contains(got.Text, c.fails) {
					t.Errorf("it says %+v, want %q", got, c.fails)
				}
			})
		})
	}
}
