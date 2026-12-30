package act_test

import (
	"cmp"
	"image"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	askeys "github.com/LaplacianAI/openarity/apps/device/internal/steps"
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

// The window a step opens may be slow, and the cursor is still in a field of the old one
// meanwhile. Nothing is typed there, and nothing is done there.
func TestNothingIsTypedWhereTheCursorWas(t *testing.T) {
	t.Parallel()
	type shown struct {
		window, name, holds string
		off, button, box    bool
		small               bool
	}
	old := shown{window: "Old", name: "Title", holds: "My old title"}
	body := shown{window: "Old", name: "Body", holds: "old words"}
	press := []string{`press "New"`, `type here "Buy milk"`}
	empty := shown{window: "Old", name: "Title"}
	again := []string{`press "Title"`, `type here "Buy milk"`}
	for name, c := range map[string]struct {
		was, then shown
		after     time.Duration // 0 is never
		steps     []string
		typed     string // field: what was written there
		fails     string
		done      string
	}{
		"slow, another field":               {old, shown{window: "New", name: "Body"}, 2 * time.Second, press, "Body: Buy milk", "", "in “Body”"},
		"slow, the same name":               {body, shown{window: "Old", name: "Body"}, 2 * time.Second, press, "Body: Buy milk", "", "in “Body”"},
		"never":                             {old, old, 0, press, "", "did not leave “Title”", ""},
		"something else changes":            {old, shown{window: "Old *", name: "Title", holds: "My old title"}, time.Second, press, "", "did not leave “Title”", ""},
		"after a key":                       {old, old, 0, []string{`key "cmd+n"`, `type here "Buy milk"`}, "", "did not leave", ""},
		"enter":                             {old, old, 0, []string{`press "New"`, `enter here`}, "", "did not leave", ""},
		"a key in the new window":           {old, shown{window: "New", name: "Body"}, time.Millisecond, []string{`press "New"`, `key "cmd+b"`, `type here "Buy milk"`}, "Body: Buy milk", "", "in “Body”"},
		"first step":                        {old, old, 0, []string{`type here "Buy milk"`}, "Title: Buy milk", "", "in “Title”"},
		"both empty, another window":        {shown{window: "Old", name: "Body"}, shown{window: "New", name: "Body"}, time.Second, press, "Body: Buy milk", "", "in “Body”"},
		"both empty, windows alike":         {shown{window: "Old", name: "Body"}, shown{window: "Old", name: "Body"}, time.Second, press, "", "did not leave “Body”", ""},
		"greyed out":                        {shown{window: "Old", name: "Title", off: true}, old, 0, []string{`type here "Buy milk"`}, "", "in no field", ""},
		"a box, on its button":              {old, shown{window: "Old", name: "Title", button: true, box: true}, 0, press, "", "box in front: “Sure?”", ""},
		"the focused field pressed, empty":  {empty, empty, 0, again, "Title: Buy milk", "", "in “Title”"},
		"the focused field pressed, filled": {old, old, 0, again, "Title: Buy milk", "", "in “Title”"},
		"the focused field opened":          {old, old, 0, []string{`open "Title"`, `type here "Buy milk"`}, "Title: Buy milk", "", "in “Title”"},
		"added where the cursor is":         {old, old, 0, []string{`add here " and eggs"`}, "Title: My old title and eggs", "", "in “Title”"},
		// Pad is in front already. Refused all the same: a window that is slow to come
		// looks no different, and the old words would be lost.
		"the app opened twice": {old, old, 0, []string{`open "Pad"`, `open "Pad"`, `type here "Buy milk"`}, "", "did not leave “Title”", ""},
		"too small to be seen": {shown{window: "Old", name: "Title", small: true}, old, 0, []string{`type here "Buy milk"`}, "", "in no field", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				var opened time.Time
				written := ""
				app := window(act.App{Name: "Pad"}, "", nil)
				app.Draw = func() []screen.Item {
					s := c.was
					if !opened.IsZero() && c.after > 0 && time.Since(opened) >= c.after || !opened.IsZero() && c.then.box {
						s = c.then
					}
					if holds, ok := strings.CutPrefix(written, s.name+": "); ok {
						s.holds = holds
					}
					f := field(screen.Field, s.name, s.holds)
					f.Focused, f.Enabled = !s.button, !s.off
					if s.small {
						f.W, f.H = 1, 1
					}
					out := []screen.Item{item(-1, screen.Window, s.window), item(0, screen.Button, "New"), f}
					if s.box {
						ok := item(0, screen.Button, "OK")
						ok.Focused = true
						out = append(out, item(0, screen.Dialog, "Sure?"), ok)
					}
					return out
				}
				app.Press = func(screen.Item) { opened = time.Now() }
				app.Keys = func(askeys.Keys) { opened = time.Now() }
				app.Write = func(it screen.Item, s string) { written = it.Label() + ": " + s }
				on := pretend.New(app)
				got := run(t, on, &person{}, nil, app.App, "a new page that says buy milk", c.steps...)
				if written != c.typed {
					t.Errorf("wrote %q, want %q", written, c.typed)
				}
				if slices.ContainsFunc(on.Did(), func(s string) bool { return strings.HasPrefix(s, "return in") }) {
					t.Errorf("did %q", on.Did())
				}
				if (got.Next == act.Failed) != (c.fails != "") || !strings.Contains(got.Text, c.fails) {
					t.Errorf("it says %+v, want %q", got, c.fails)
				}
				if !strings.Contains(strings.Join(got.Done, "; "), c.done) {
					t.Errorf("done %q, want %q", got.Done, c.done)
				}
			})
		})
	}
}

// A click on the field the cursor is in keeps it there. After a click on anything else, or
// with another button, the cursor still in that field is not where it is to be typed.
func TestAClickOnTheFieldWithTheCursor(t *testing.T) {
	t.Parallel()
	const onField, onButton = "100,50", "100,150"
	for name, c := range map[string]struct {
		holds, click, typed, fails string
	}{
		"click, empty":             {"", "click " + onField, "Buy milk", ""},
		"click, filled":            {"old words", "click " + onField, "Buy milk", ""},
		"double click, empty":      {"", "double click " + onField, "Buy milk", ""},
		"double click, filled":     {"old words", "double click " + onField, "Buy milk", ""},
		"click on a button":        {"old words", "click " + onButton, "", "did not leave “Title”"},
		"right click on the field": {"old words", "right click " + onField, "", "did not leave “Title”"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				written := ""
				app := &pretend.Program{App: act.App{Name: "Pad"}, Takes: 20 * time.Millisecond}
				app.Draw = func() []screen.Item {
					f := field(screen.Field, "Title", cmp.Or(written, c.holds))
					f.Focused, f.X, f.Y, f.W, f.H = true, 50, 40, 100, 20
					b := item(0, screen.Button, "New")
					b.X, b.Y, b.W, b.H = 50, 140, 100, 20
					top := item(-1, screen.Window, "Old")
					top.W, top.H = 400, 200
					return []screen.Item{top, f, b}
				}
				app.Look = func() act.Picture {
					return act.Picture{Image: image.NewRGBA(image.Rect(0, 0, 400, 200)), W: 400, H: 200, Window: 1}
				}
				app.Write = func(_ screen.Item, s string) { written = s }
				on := pretend.New(app)
				w := act.New(on, &person{}, &judge{}, app.App, "a page that says buy milk")
				sight, err := w.Look(t.Context(), true)
				if err != nil || sight.Picture == nil {
					t.Fatalf("no picture: %v %q", err, sight.NoPicture)
				}
				got := w.Run(t.Context(), screen.List{}, steps(c.click+` "it"`, `type here "Buy milk"`), nil)
				if written != c.typed {
					t.Errorf("wrote %q, want %q", written, c.typed)
				}
				if (got.Next == act.Failed) != (c.fails != "") || !strings.Contains(got.Text, c.fails) {
					t.Errorf("it says %+v, want %q", got, c.fails)
				}
			})
		})
	}
}

// Another field was pressed, and the cursor is still in the old one: it is not that one that was
// meant. In another app there is nothing that it had to leave.
func TestTheCursorHasToFollowAPress(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		follows time.Duration // 0 is never
		steps   []string
		wrote   string
		fails   string
	}{
		"it follows":                   {time.Second, []string{`press "Body"`, `type here "Buy milk"`}, "Body: Buy milk", ""},
		"it does not":                  {0, []string{`press "Body"`, `type here "Buy milk"`}, "", "did not leave “Title”"},
		"another app":                  {0, []string{`press "New"`, `open "Notes"`, `type here "Buy milk"`}, "Title in Notes: Buy milk", ""},
		"another of its name":          {0, []string{`press "Next"`, `type here "Buy milk"`}, "Title 2: Buy milk", ""},
		"it stays after a return":      {0, []string{`enter here`, `type here "Buy milk"`}, "", "did not leave “Title”"},
		"the old one after all":        {0, []string{`press "New"`, `press "Title"`, `type here "Buy milk"`}, "Title: Buy milk", ""},
		"in an answer after the press": {0, []string{`press "New"`, "", `type here "Buy milk"`}, "Title: Buy milk", ""},
	} {
		synctest.Test(t, func(t *testing.T) {
			var pressed time.Time
			wrote, next, returns := "", false, 0
			pad := window(act.App{Name: "Pad"}, "Pad", func() []screen.Item {
				title, body := field(screen.Field, "Title", "My old title"), field(screen.Field, "Body", "")
				body.Focused = !pressed.IsZero() && c.follows > 0 && time.Since(pressed) >= c.follows
				title.Focused = !body.Focused && !next
				all := []screen.Item{title, body, item(0, screen.Button, "New"), item(0, screen.Button, "Next"), text(0, strings.Repeat("sent ", returns))}
				if name == "another of its name" { // which was there before
					second := field(screen.Field, "Title", "Another title")
					second.Focused = next
					all = append(all, second)
				}
				return all
			})
			pad.Press = func(it screen.Item) {
				if next = it.Label() == "Next"; it.Label() == "Body" {
					pressed = time.Now()
				}
			}
			pad.Return = func(screen.Item, askeys.Keys) { returns++ }
			pad.Write = func(it screen.Item, s string) {
				if wrote = it.Label() + ": " + s; it.Value == "Another title" {
					wrote = it.Label() + " 2: " + s
				}
			}
			notes := window(act.App{Name: "Notes"}, "Notes", func() []screen.Item {
				title := field(screen.Field, "Title", "An old note")
				title.Focused = true
				return []screen.Item{title}
			})
			notes.Write = func(it screen.Item, s string) { wrote = it.Label() + " in Notes: " + s }
			w, got := act.New(pretend.New(pad, notes), &person{}, nil, pad.App, "write buy milk in Notes"), act.Report{}
			for _, answer := range strings.Split(strings.Join(c.steps, "\n"), "\n\n") {
				got = w.Run(t.Context(), screen.List{}, steps(strings.Split(answer, "\n")...), nil)
			}
			if wrote != c.wrote || !strings.Contains(got.Text, c.fails) {
				t.Errorf("%s: wrote %q (%+v), want %q and %q", name, wrote, got, c.wrote, c.fails)
			}
		})
	}
}
