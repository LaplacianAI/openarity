package session

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// A job does each step by itself. What a step leaves the cursor in is not written over by a later
// one, until its agent has seen the window. Another job starts clean.
func TestAJobDoesNotTypeWhereTheCursorWas(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		after time.Duration // until the new window is there, 0 is never
		again bool          // whether the agent writes there after it has looked
		later bool          // whether another run does, with no look
		wrote string
		fails bool // the first step that types
	}{
		"slow":                      {after: time.Second, wrote: "Body: Buy milk"},
		"never":                     {fails: true},
		"never, and seen":           {again: true, fails: true, wrote: "Title: Buy milk"},
		"never, and then a new job": {later: true, fails: true, wrote: "Title: Buy milk"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				var opened time.Time
				wrote := ""
				pad := &pretend.Program{App: act.App{Name: "Pad"}, Takes: 20 * time.Millisecond, Draw: func() []screen.Item {
					there := c.after > 0 && !opened.IsZero() && time.Since(opened) >= c.after
					f := screen.Item{Kind: screen.Field, Name: "Title", Value: "My old title", Lines: "My old title", Focused: true, Enabled: true, W: 90, H: 20}
					if there {
						f.Name, f.Value, f.Lines = "Body", "", ""
					}
					return []screen.Item{
						{Kind: screen.Window, Name: "Pad", Parent: -1, Enabled: true, W: 90, H: 20},
						{Kind: screen.Button, Name: "New", Enabled: true, W: 90, H: 20},
						f,
					}
				}}
				pad.Press = func(screen.Item) { opened = time.Now() }
				pad.Write = func(it screen.Item, s string) { wrote = it.Label() + ": " + s }
				runs := 0
				b := newBrain(func(r *run) {
					runs++
					if runs > 1 {
						r.does(`type here "Buy milk"`)
						r.told(t)
						return
					}
					r.does(`press "New"`, `type here "Buy milk"`)
					got := r.told(t)
					if strings.Contains(got.Problem, "which may be the old one") != c.fails {
						t.Errorf("it is told %q, want a failure: %v", got.Problem, c.fails)
					}
					if c.again {
						r.does(`type here "Buy milk"`)
						r.told(t)
					}
				})
				s := New(b, mac, pretend.New(pad), &person{}, nil, &minds{})
				s.Allow(true)
				if err := s.tells(t.Context(), "Make a new page that says buy milk", true); err != nil {
					t.Fatal(err)
				}
				if c.later {
					if err := s.tells(t.Context(), "Put buy milk in the title", true); err != nil {
						t.Fatal(err)
					}
				}
				if wrote != c.wrote {
					t.Errorf("wrote %q, want %q", wrote, c.wrote)
				}
			})
		})
	}
}
