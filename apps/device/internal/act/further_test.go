package act_test

import (
	"fmt"
	"slices"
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

// notAll is said where something may yet be further down.
const notAll = ", and the rest of the window was not looked through: look again"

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
		"nowhere":             {9, nil, `press "Tune"`, "", 0, 5, "“Tune” is not on the screen, or not as it was: look again"},
		"in one with no end":  {3000, nil, `press "Song 2000"`, "", 0, 10, "“Song 2000” is not on the screen, or not as it was" + notAll},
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

// A window that reads or scrolls slowly is not gone through for long, and is left as it was.
func TestWhatIsNowhereIsNotLookedForLong(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		app, on, at := long(3000)
		scroll, times := app.Scroll, 0
		app.Scroll = func(up bool) { times++; scroll(up) }
		app.Takes = 1200 * time.Millisecond // until it shows that it scrolled
		began := time.Now()
		got := run(t, pretend.New(app), &person{}, nil, app.App, "play it", `press "Song 2000"`)
		if took := time.Since(began); *on != "" || *at != 0 || times != 6 || took > 11*time.Second || got.Next != act.Failed || !strings.Contains(got.Text, notAll) {
			t.Errorf("after %s and %d scrolls it is at %d, pressed %q, and says %+v", took, times, *at, *on, got)
		}
	})
}

// What is named right after words were typed, or a place was clicked, is in what that opened, which a scroll would
// close. A field is looked for all the same, and so is what is named after any other step.
func TestWhatAStepOpenedIsNotScrolledAway(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		first   []string
		then    string
		scrolls bool
	}{
		"words are typed":              {[]string{`type "Search" "tune"`}, `press "Song 8"`, false},
		"words are added":              {[]string{`add "Search" "tune"`}, `press "Song 8"`, false},
		"a place is clicked":           {[]string{`click 200,200 "the red ball"`}, `press "Song 8"`, false},
		"a button is pressed":          {[]string{`press "Song 2"`}, `press "Song 8"`, true},
		"a field further down":         {[]string{`type "Search" "tune"`}, `type "Note" "loud"`, true},
		"and a place is pointed at":    {[]string{`type "Search" "tune"`, `hover 200,200`}, `press "Song 8"`, false},
		"and that is scrolled":         {[]string{`click 200,200 "the red ball"`, `scroll down 200,200`}, `press "Song 8"`, false},
		"the whole window is scrolled": {[]string{`type "Search" "tune"`, `scroll down`}, `press "Song 8"`, true},
		"something else came after":    {[]string{`type "Search" "tune"`, `press "Song 2"`}, `press "Song 8"`, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				d := drawing(t, nil, nil)
				words, on, times, own := "", "", 0, 0
				if slices.Contains(c.first, "scroll down") {
					own = 1 // what is looked for is further down than that
				}
				d.Draw = func() []screen.Item {
					out := []screen.Item{
						{Kind: screen.Window, Name: d.Title, Parent: -1, X: d.X, Y: d.Y, W: float64(d.W), H: float64(d.H), Enabled: true},
						{Kind: screen.Field, Name: "Search", Value: words, X: 60, Y: 50, W: 90, H: 20, Enabled: true},
						{Kind: screen.Button, Name: "Song 2", X: 60, Y: float64(90 - times), W: 90, H: 20, Enabled: true},
						{Kind: screen.Text, Value: "Now on: " + on, X: 60, Y: 200, W: 90, H: 20, Enabled: true},
					}
					if times > own {
						out = append(out, screen.Item{Kind: screen.Button, Name: "Song 8", X: 60, Y: 120, W: 90, H: 20, Enabled: true},
							screen.Item{Kind: screen.Field, Name: "Note", X: 60, Y: 150, W: 90, H: 20, Enabled: true})
					}
					return out
				}
				d.Press = func(it screen.Item) { on = it.Label() }
				d.Write = func(_ screen.Item, s string) { words = s }
				d.Scroll = func(bool) { times++ }
				got := d.does(t, slices.Concat(c.first, []string{c.then})...)
				if (times > own) != c.scrolls || len(got.Done) < len(c.first) || !c.scrolls && !strings.Contains(got.Text, ", and the rest of the window was not looked through") {
					t.Errorf("it was scrolled %d times, and did %q: %q", times, got.Done, got.Text)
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

// Also right after words were typed: it was there, so it is in nothing that those opened.
func TestANumberIsLookedForAfterWordsToo(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		words := ""
		app, on, at := long(30)
		list := app.Draw
		app.Draw = func() []screen.Item {
			return append(list(), screen.Item{Kind: screen.Field, Name: "Search", Value: words, X: 10, Y: 300, W: 90, H: 20, Enabled: true})
		}
		app.Write = func(_ screen.Item, s string) { words = s }
		*at = 6
		w := act.New(pretend.New(app), &person{}, nil, app.App, "play it")
		sight, err := w.Look(t.Context(), false)
		if err != nil {
			t.Fatal(err)
		}
		*at = 0
		if got := w.Run(t.Context(), sight.List, steps(`type "Search" "tune"`, `press 2`), nil); *on != "Song 8" || words != "tune" {
			t.Errorf("pressed %q, typed %q, and it says %+v", *on, words, got)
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
		if *on != "" || *at != 3 || got.Next != act.Failed || got.Text != "They spoke." || !slices.Equal(who.did, []string{"Scrolled down"}) {
			t.Errorf("pressed %q at %d, told %q, and it says %+v", *on, *at, who.did, got)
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
		news       time.Duration // until something else is to be done first, 0 is never
		lost       bool          // the first look reached nobody
	}{
		"the first look":  {0, false, true, 0, 0, 0, false},
		"it comes":        {time.Second, true, true, 900 * time.Millisecond, 1200 * time.Millisecond, 0, false},
		"it never does":   {0, true, false, 1900 * time.Millisecond, 2300 * time.Millisecond, 0, false},
		"it is too late":  {5 * time.Second, true, false, 1900 * time.Millisecond, 2300 * time.Millisecond, 0, false},
		"they speak":      {0, true, true, 400 * time.Millisecond, 800 * time.Millisecond, 500 * time.Millisecond, false},
		"it was not told": {0, true, true, 0, 0, 0, true},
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
					sight, err := w.Look(t.Context(), false)
					if err != nil {
						t.Fatal(err)
					}
					if !c.lost {
						w.Told(sight)
					}
				}
				at := time.Now()
				drawn = 0
				news := func() bool { return c.news > 0 && time.Since(at) >= c.news }
				if got, took := w.Changes(t.Context(), news), time.Since(at); got != c.changes || took < c.from || took > c.most {
					t.Errorf("new is %v after %s, want %v after %s to %s", got, took, c.changes, c.from, c.most)
				}
				if (!c.looked || c.lost) && drawn > 0 {
					t.Error("the window is read before a first look, which reads it anyway")
				}
			})
		})
	}
}

// What is looked for further down has to be the very thing, and what is there and greyed out ends
// it. The window is left as it was, and nothing else than it is looked through.
func TestWhatIsFoundFurtherDownIsWhatWasMeant(t *testing.T) {
	t.Parallel()
	button := func(name string) screen.Item { return item(0, screen.Button, name) }
	grey := func(name string) screen.Item { return screen.Item{Kind: screen.Button, Name: name, W: 90, H: 20} }
	high := func(names ...string) (all []screen.Item) { // one beneath the other
		for i, name := range names {
			it := button(name)
			it.Y = float64(30 * i)
			all = append(all, it)
		}
		return all
	}
	for name, c := range map[string]struct {
		pages   [][]screen.Item
		start   int // the page in sight at first, and that which the window is left at
		end     int
		step    string
		pressed string
		fails   string
		slow    time.Duration // until a scroll shows
		on      func(app *pretend.Program, at int)
		fixed   bool // nothing in it scrolls
	}{
		"greyed out further down": {
			[][]screen.Item{{button("a"), button("b"), button("c")}, {grey("Play"), button("d"), button("e")}, {button("Play")}},
			0, 0, `press "Play"`, "", "greyed out", 0, nil, false,
		},
		"a page that keeps most of what it had": {
			[][]screen.Item{high("a", "b", "c", "d"), high("b", "c", "d", "e"), high("c", "d", "e", "Play")},
			0, 2, `press "Play"`, "Play", "", 0, nil, false,
		},
		"a scroll that shows late": {
			[][]screen.Item{{button("a"), button("b"), button("c")}, {button("d"), button("e"), button("f")}, {button("g"), button("h"), button("i")}},
			0, 0, `press "Play"`, "", "not on the screen", 600 * time.Millisecond, nil, false,
		},
		"from the middle, to the end and back": {
			[][]screen.Item{{button("a"), button("b"), button("c")}, {button("d"), button("e"), button("f")}, {button("g"), button("h"), button("i")}},
			1, 1, `press "Play"`, "", "not on the screen", 0, nil, false,
		},
		"two on a page": {
			[][]screen.Item{{button("a"), button("b")}, {button("c"), button("d")}, {button("Play"), button("e")}},
			0, 2, `press "Play"`, "Play", "", 0, nil, false,
		},
		"two on a page, and nowhere": {
			[][]screen.Item{{button("a"), button("b")}, {button("c"), button("d")}, {button("e"), button("f")}},
			1, 1, `press "Play"`, "", "not on the screen", 0, nil, false,
		},
		"a field with no name": {
			[][]screen.Item{{button("a"), button("b"), button("c")}, {field(screen.Field, "", ""), button("d"), button("e")}},
			0, 0, `type "Email" "sam@example.com"`, "", "not on the screen", 0, nil, false,
		},
		"a box comes": {
			[][]screen.Item{{button("a"), button("b"), button("c")}, {item(0, screen.Dialog, "Sure?"), button("Play"), button("e")}, {button("Play")}},
			0, 1, `press "Play"`, "", "a box came in front: “Sure?”", 0, nil, false,
		},
		"another window comes": {
			[][]screen.Item{{button("a"), button("b"), button("c")}, {button("Play"), button("e"), button("f")}, {button("Play")}},
			0, 1, `press "Play"`, "", "another window came", 0, func(app *pretend.Program, at int) {
				if at == 1 {
					draw := app.Draw
					app.Draw = func() []screen.Item { all := draw(); all[0].Name = "Another"; return all }
				}
			}, false,
		},
		"another window comes as it was found": {
			[][]screen.Item{{button("a"), button("b"), button("c")}, {button("Play"), button("e"), button("f")}},
			0, 1, `press "Play"`, "", "another window came", 0, func(app *pretend.Program, at int) {
				draw, read := app.Draw, 0
				app.Draw = func() []screen.Item {
					all := draw()
					if read++; read > 2 {
						all[0].Name = "Another"
					}
					return all
				}
			}, false,
		},
		"nothing in it scrolls": {
			[][]screen.Item{{button("a"), button("b"), button("c")}, {button("Play")}},
			0, 0, `press "Play"`, "", "not on the screen", 0, nil, true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				at, pressed, wrote := c.start, "", ""
				began := time.Now()
				app := window(act.App{Name: "Songs"}, "Songs", func() []screen.Item {
					n := time.Since(began).Milliseconds() / 300 // which is no scroll
					again := item(0, screen.Button, fmt.Sprint("Resend in ", 900-n))
					again.Y = 700
					return append(slices.Clone(c.pages[at]), text(0, fmt.Sprint(n)), again)
				})
				on := pretend.New(app)
				app.Press = func(it screen.Item) { pressed = it.Label() }
				app.Write = func(_ screen.Item, s string) { wrote = s }
				if !c.fixed {
					app.Scroll = func(up bool) {
						to := min(at+1, len(c.pages)-1)
						if up {
							to = max(0, at-1)
						}
						goes := func() {
							if at = to; c.on != nil {
								c.on(app, at)
							}
						}
						if c.slow == 0 {
							goes()
							return
						}
						time.AfterFunc(c.slow, func() { on.Change(goes) })
					}
				}
				got := run(t, on, &person{}, nil, app.App, "play it", c.step)
				if scrolled := strings.Contains(strings.Join(on.Did(), "|"), "scroll"); scrolled == c.fixed {
					t.Errorf("did %q", on.Did())
				}
				if at != c.end || pressed != c.pressed || wrote != "" || !strings.Contains(got.Text, c.fails) {
					t.Errorf("it is left at %d, pressed %q, wrote %q (%+v); want %d, %q and %q", at, pressed, wrote, got, c.end, c.pressed, c.fails)
				}
			})
		})
	}
}

// A number is of one thing. Another of the same name further down is not that.
func TestANumberIsOfNothingElseFurtherDown(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		at, pressed := 0, ""
		app := window(act.App{Name: "People"}, "People", func() []screen.Item {
			if at == 0 {
				return []screen.Item{text(0, "Dana"), item(0, screen.Button, "Follow"), text(0, "Lee"), text(0, "Sam")}
			}
			return []screen.Item{text(0, "Mallory"), text(0, "Eve"), text(0, "Trent"), item(0, screen.Button, "Follow"), text(0, "Oscar")}
		})
		gone := false
		draw := app.Draw
		app.Draw = func() []screen.Item {
			all := draw()
			if gone && at == 0 { // it was pressed by hand, say
				all = slices.DeleteFunc(all, func(t screen.Item) bool { return t.Kind == screen.Button })
			}
			return all
		}
		app.Press = func(it screen.Item) { pressed = it.Label() }
		app.Scroll = func(up bool) { at = map[bool]int{true: 0, false: 1}[up] }
		w := act.New(pretend.New(app), &person{}, nil, app.App, "follow Dana")
		sight, err := w.Look(t.Context(), false)
		if err != nil {
			t.Fatal(err)
		}
		gone = true
		if got := w.Run(t.Context(), sight.List, steps(`press 1`), nil); pressed != "" || at != 0 || got.Next != act.Failed {
			t.Errorf("pressed %q at %d, and it says %+v", pressed, at, got)
		}
	})
}

// One that does not go back again is left further down, and that is told.
func TestAWindowThatDoesNotGoBack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		app, _, at := long(9)
		app.Scroll = func(up bool) {
			if !up {
				*at = min(6, *at+3)
			}
		}
		who := &person{}
		got := run(t, pretend.New(app), who, nil, app.App, "play it", `press "Tune"`)
		if *at != 6 || got.Next != act.Failed || !slices.Equal(who.did, []string{"Scrolled down"}) {
			t.Errorf("it is at %d, told %q, and it says %+v", *at, who.did, got)
		}
	})
}
