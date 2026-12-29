package act_test

import (
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// long is a list of so many entries that shows three at a time, and tells of no others. on is what
// was pressed in it, and at the first entry in sight.
func long(entries int, more ...screen.Item) (app *pretend.Program, on *string, at *int) {
	on, at = new(string), new(int)
	app = window(act.App{Name: "Songs"}, "Songs", func() []screen.Item {
		var out []screen.Item
		for i := *at; i < min(*at+3, entries); i++ {
			out = append(out, item(0, screen.Button, fmt.Sprintf("Song %d", i+1)))
		}
		return append(out, append(more, text(0, "Now on: "+*on))...)
	})
	app.Press = func(it screen.Item) { *on = it.Label() }
	app.Scroll = func(up bool) {
		if up {
			*at = max(0, *at-3)
		} else if *at+3 < entries {
			*at += 3
		}
	}
	return app, on, at
}

// What a step names may stand further down than the window shows. A person scrolls to it, and so
// does the step. Where it is nowhere, they find the window as they left it.
func TestAStepGoesDownToWhatItNames(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		entries  int
		more     []screen.Item
		step     string
		pressed  string
		at       int
		scrolled int
		fails    string
	}{
		"in sight":            {30, nil, `press "Song 2"`, "Song 2", 0, 0, ""},
		"further down":        {30, nil, `press "Song 8"`, "Song 8", 6, 2, ""},
		"nowhere":             {9, nil, `press "Tune"`, "", 0, 5, "“Tune” is not on the screen"},
		"in one with no end":  {3000, nil, `press "Song 2000"`, "", 0, 10, "“Song 2000” is not on the screen"},
		"greyed out":          {30, []screen.Item{{Kind: screen.Button, Name: "Song 8", W: 90, H: 20}}, `press "Song 8"`, "", 0, 0, "greyed out"},
		"behind a box":        {30, []screen.Item{item(0, screen.Dialog, "Sure?")}, `press "Song 8"`, "", 0, 0, "a box is in front"},
		"a number of no list": {30, nil, `press 8`, "", 0, 0, "there is no item 8"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				app, on, at := long(c.entries, c.more...)
				scroll, times := app.Scroll, 0
				app.Scroll = func(up bool) { times++; scroll(up) }
				who := &person{}
				got := run(t, pretend.New(app), who, nil, app.App, "play it", c.step)
				if *on != c.pressed || *at != c.at || times != c.scrolled {
					t.Errorf("pressed %q at %d after %d scrolls, want %q at %d after %d", *on, *at, times, c.pressed, c.at, c.scrolled)
				}
				if (got.Next == act.Failed) != (c.fails != "") || !strings.Contains(got.Text, c.fails) {
					t.Errorf("it says %+v, want %q", got, c.fails)
				}
				if told := strings.Contains(strings.Join(who.did, "|"), "Scrolled down to “"); told != (c.at > 0) {
					t.Errorf("they are told %q", who.did)
				}
			})
		})
	}
}

// So does one by the number of something that was scrolled out of sight since.
func TestANumberIsLookedForFurtherDown(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		app, on, at := long(30)
		*at = 6
		w := act.New(pretend.New(app), &person{}, nil, app.App, "play it")
		sight, err := w.Look(t.Context(), false)
		if err != nil {
			t.Fatal(err)
		}
		*at = 0
		if got := w.Run(t.Context(), sight.List, steps(`press 2`), nil); *on != "Song 8" || got.Next != act.More {
			t.Errorf("pressed %q, and it says %+v", *on, got)
		}
	})
}

// Nothing is scrolled once they said stop.
func TestNothingIsLookedForOnceTheySpoke(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		app, on, at := long(30)
		who := &person{still: []func() error{func() error { return nil }, func() error { return act.Held("They spoke.") }}}
		got := run(t, pretend.New(app), who, nil, app.App, "play it", `press "Song 20"`)
		if *on != "" || *at != 3 || got.Next != act.Failed || got.Text != "They spoke." {
			t.Errorf("pressed %q at %d, and it says %+v", *on, *at, got)
		}
	})
}

// A second look waits for something new, for a while, and tells whether there is any.
func TestASecondLookWaitsForSomethingNew(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		after      time.Duration // until the window shows something new, 0 is never
		looked     bool
		changes    bool
		from, most time.Duration
	}{
		"the first look": {0, false, true, 0, 0},
		"it comes":       {time.Second, true, true, 900 * time.Millisecond, 1200 * time.Millisecond},
		"it never does":  {0, true, false, 1900 * time.Millisecond, 2300 * time.Millisecond},
		"it is too late": {5 * time.Second, true, false, 1900 * time.Millisecond, 2300 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				began, drawn := time.Now(), 0
				app := window(act.App{Name: "Songs"}, "Songs", func() []screen.Item {
					drawn++
					return []screen.Item{text(0, fmt.Sprint("Loaded ", c.after > 0 && time.Since(began) >= c.after))}
				})
				w := act.New(pretend.New(app), &person{}, nil, app.App, "play it")
				if c.looked {
					if _, err := w.Look(t.Context(), false); err != nil {
						t.Fatal(err)
					}
				}
				at := time.Now()
				drawn = 0
				if got, took := w.Changes(t.Context()), time.Since(at); got != c.changes || took < c.from || took > c.most {
					t.Errorf("new is %v after %s, want %v after %s to %s", got, took, c.changes, c.from, c.most)
				}
				if !c.looked && drawn > 0 {
					t.Error("the window is read before a first look, which reads it anyway")
				}
			})
		})
	}
}
