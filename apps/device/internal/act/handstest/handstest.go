// Package handstest is what the hands of every system have to do, tried on a
// pretend program that a window of that system shows. The pretend computer
// passes it as well: what thinks is tried on that one, so it has to be like the
// real ones. A system has hands once they pass it.
package handstest

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
)

// Desk is hands, and the program they work.
type Desk interface {
	act.Computer
	// Change is something that happens in the program by itself, or that the
	// person does by hand.
	Change(f func())
}

// Run tries hands. show puts a program on the screen, in front of nothing else,
// until its test is over.
func Run(t *testing.T, show func(t *testing.T, p *pretend.Program) Desk) {
	for name, f := range map[string]func(*testing.T, func(*testing.T, *pretend.Program) Desk){
		"a window is read as it is":                     read,
		"what a password box holds is never told":       password,
		"who gets a mail is told":                       names,
		"a box in front goes by what it says":           box,
		"a press does what a click does":                press,
		"nothing is pressed once a word has changed":    holding,
		"a name that counts down is the same":           counts,
		"a row used again for another is another":       again,
		"what was there before stays as it was":         write,
		"return in a box is one press of it":            enter,
		"a shortcut is a command with a name":           shortcut,
		"a file is opened":                              open,
		"it goes back by the app's own way":             back,
		"an app with no window is told apart":           closed,
		"a box that was closed is gone":                 away,
		"nothing is begun once it was stopped":          stopped,
		"a mail is answered":                            job,
		"a mail is forwarded":                           forward,
		"a yes counts for the words that were on show":  yes,
		"what is typed and what is there are not mixed": mixed,
	} {
		t.Run(name, func(t *testing.T) { f(t, show) })
	}
}

// program is a window with some things, drawn anew each time.
func program(items func() []screen.Item) *pretend.Program {
	return &pretend.Program{App: act.App{Name: "Test"}, Draw: func() []screen.Item {
		return append([]screen.Item{{Kind: screen.Window, Name: "A window", Parent: -1, Enabled: true, W: 540, H: 760}}, items()...)
	}}
}

func thing(parent int, k screen.Kind, name, holds string) screen.Item {
	return screen.Item{Kind: k, Name: name, Value: holds, Lines: map[bool]string{true: holds}[k.TakesText()], Parent: parent, Enabled: true, W: 90, H: 20}
}

// find is a thing of the window as it is now. It is waited for a little.
func find(t *testing.T, on Desk, app act.App, name string) screen.Item {
	t.Helper()
	var v screen.View
	for began := time.Now(); time.Since(began) < 2*time.Second; time.Sleep(5 * time.Millisecond) {
		var err error
		if v, err = on.Read(t.Context(), app); err != nil {
			continue
		}
		for _, it := range v {
			if it.Label() == name && it.Kind != screen.Text {
				return it
			}
		}
	}
	t.Fatalf("there is no %q in:\n%s", name, v.List().Text)
	return screen.Item{}
}

// until waits for something the program was told.
func until(t *testing.T, on Desk, what string, is func() bool) {
	t.Helper()
	for began := time.Now(); time.Since(began) < 2*time.Second; time.Sleep(2 * time.Millisecond) {
		ok := false
		if on.Change(func() { ok = is() }); ok {
			return
		}
	}
	t.Errorf("it never came: %s", what)
}

func read(t *testing.T, show func(*testing.T, *pretend.Program) Desk) {
	p := program(func() []screen.Item {
		off, on, grey := thing(0, screen.Checkbox, "Everyone", ""), thing(0, screen.Choice, "Weekly", ""), thing(0, screen.Button, "Publish", "")
		off.State, on.State, grey.Enabled = screen.Off, screen.On, false
		return []screen.Item{
			thing(0, screen.Heading, "", "Tickets"), thing(0, screen.Text, "", "Two are left"),
			thing(0, screen.Row, "", ""), thing(3, screen.Text, "", "Dana Kim"), thing(3, screen.Text, "", "Lunch?"),
			thing(0, screen.Row, "", ""), thing(6, screen.Text, "", "Priya Nair"), thing(6, screen.Button, "Delete", ""),
			thing(0, screen.Button, "Send", ""), grey, off, on, thing(0, screen.Link, "Read more", ""),
			thing(0, screen.Field, "To", "priya@x.io"), thing(0, screen.Search, "Find", "friday"),
			thing(0, screen.Document, "Message", "Dear Priya,\nFriday  works.\n"),
		}
	})
	on := show(t, p)
	v, err := on.Read(t.Context(), p.App)
	if err != nil {
		t.Fatal(err)
	}
	if v.Title() != "A window" || v[0].Kind != screen.Window || v[0].W < 100 {
		t.Errorf("the window is %+v", v[0])
	}
	var got []string
	for i, it := range v {
		s := string(it.Kind) + " " + it.Label()
		switch {
		case it.Kind == screen.Group, it.Kind == screen.Window:
			continue
		case it.Kind == screen.Text, it.Kind == screen.Heading:
			s = string(it.Kind) + " " + it.Says()
		case it.Kind.TakesText():
			s += "=" + it.Lines
		}
		for what, is := range map[string]bool{" (off)": it.State == screen.Off, " (on)": it.State == screen.On, " (grey)": !it.Enabled} {
			if is {
				s += what
			}
		}
		if it.Of != "" {
			s += " of " + it.Of
		}
		if it.Parent >= i || it.Parent < 0 {
			t.Errorf("%s comes before what it is in", s)
		}
		if it.X < v[0].X || it.Y < v[0].Y || it.W < 2 || it.H < 2 {
			if _, there := on.(*pretend.Computer); !there {
				t.Errorf("%s is at %v,%v and %v by %v, which is not in the window", s, it.X, it.Y, it.W, it.H)
			}
		}
		got = append(got, s)
	}
	want := []string{
		"heading Tickets", "text Two are left", "row Dana Kim, Lunch?", "text Dana Kim of Dana Kim, Lunch?", "text Lunch? of Dana Kim, Lunch?",
		"row Priya Nair", "text Priya Nair of Priya Nair", "button Delete of Priya Nair", "button Send", "button Publish (grey)", "checkbox Everyone (off)",
		"choice Weekly (on)", "link Read more", "text field To=priya@x.io", "search field Find=friday", "document Message=Dear Priya,\nFriday  works.\n",
	}
	if !slices.Equal(got, want) {
		t.Errorf("read:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func password(t *testing.T, show func(*testing.T, *pretend.Program) Desk) {
	var on Desk
	p := program(func() []screen.Item {
		it := thing(0, screen.Password, "Password", "")
		if _, there := on.(*pretend.Computer); !there {
			it.Value = "hunter2" // which is in the box, and stays there
		}
		it.Hint = "Your secret"
		return []screen.Item{it, thing(0, screen.Button, "Sign in", "")}
	})
	on = show(t, p)
	on.Change(func() {})
	it := find(t, on, p.App, "Password")
	if it.Kind != screen.Password || it.Value != "" || it.Lines != "" {
		t.Errorf("it is told as %+v", it)
	}
}

// names are who gets a mail, which a program may show as things of their own in
// the box.
func names(t *testing.T, show func(*testing.T, *pretend.Program) Desk) {
	to := "Priya Nair, dana@x.io"
	p := program(func() []screen.Item { return []screen.Item{thing(0, screen.Field, "To:", to)} })
	p.Write = func(_ screen.Item, s string) { to = s }
	on := show(t, p)
	if it := find(t, on, p.App, "To:"); it.Lines != "Priya Nair, dana@x.io" || it.Kind != screen.Field {
		t.Errorf("it holds %q", it.Lines)
	}
	if err := on.Write(t.Context(), p.App, find(t, on, p.App, "To:"), 0, "sam@x.io"); err != nil {
		t.Fatal(err)
	}
	until(t, on, "it goes to another", func() bool { return to == "sam@x.io" })
	if it := find(t, on, p.App, "To:"); it.Lines != "sam@x.io" {
		t.Errorf("it holds %q after that", it.Lines)
	}
}

func box(t *testing.T, show func(*testing.T, *pretend.Program) Desk) {
	pressed := ""
	p := program(func() []screen.Item {
		return []screen.Item{
			thing(0, screen.Button, "New note", ""), thing(0, screen.Dialog, "Save changes?", ""),
			thing(2, screen.Text, "", "Save changes?"), thing(2, screen.Text, "", "They are lost if you do not."), thing(2, screen.Button, "Keep", ""),
		}
	})
	p.Press = func(it screen.Item) { pressed = it.Label() }
	on := show(t, p)
	it := find(t, on, p.App, "Keep")
	v, err := on.Read(t.Context(), p.App)
	if err != nil {
		t.Fatal(err)
	}
	at := v.First(screen.Dialog)
	if at < 0 || v[at].Label() != "Save changes?" || !v.Inside(v.Place(it), at) {
		t.Fatalf("no box that says what it asks, with its button in it:\n%s", v.List().Text)
	}
	if err := on.Press(t.Context(), p.App, it); err != nil {
		t.Error(err)
	}
	until(t, on, "Keep is pressed", func() bool { return pressed == "Keep" })
}

func press(t *testing.T, show func(*testing.T, *pretend.Program) Desk) {
	var pressed []string
	ticked := screen.Off
	p := program(func() []screen.Item {
		tick := thing(0, screen.Checkbox, "Everyone", "")
		tick.State = ticked
		return []screen.Item{
			thing(0, screen.Row, "", ""), thing(1, screen.Text, "", "Dana Kim"), thing(0, screen.Row, "", ""), thing(3, screen.Text, "", "Priya Nair"),
			thing(0, screen.Button, "Send", ""), thing(0, screen.Link, "Read more", ""), tick, thing(0, screen.Field, "To", ""), thing(0, screen.Document, "Message", ""),
		}
	})
	p.Press = func(it screen.Item) {
		pressed = append(pressed, it.Label())
		if it.Kind == screen.Checkbox {
			ticked = screen.On
		}
	}
	on := show(t, p)
	want := []string{"Priya Nair", "Send", "Read more", "Everyone"}
	for i, name := range want {
		if err := on.Press(t.Context(), p.App, find(t, on, p.App, name)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		until(t, on, name+" is pressed, once", func() bool { return slices.Equal(pressed, want[:i+1]) })
	}
	if it := find(t, on, p.App, "Everyone"); it.State != screen.On {
		t.Errorf("the box is not ticked: %+v", it)
	}
	if _, there := on.(*pretend.Computer); there {
		return // it has no cursor
	}
	for _, name := range []string{"Message", "To"} {
		if err := on.Press(t.Context(), p.App, find(t, on, p.App, name)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if it := find(t, on, p.App, name); !it.Focused {
			t.Errorf("a press on %s puts no cursor there", name)
		}
	}
	on.Change(func() {})
	if !slices.Equal(pressed, want) {
		t.Errorf("pressed %q, want %q", pressed, want)
	}
}

func holding(t *testing.T, show func(*testing.T, *pretend.Program) Desk) {
	for name, c := range map[string]struct {
		change func(text *string, tick *screen.State, there, send *bool)
		want   error
	}{
		"all as it was":        {func(*string, *screen.State, *bool, *bool) {}, nil},
		"spaces are no words":  {func(s *string, _ *screen.State, _, _ *bool) { *s = "Friday  works.\n" }, nil},
		"another word":         {func(s *string, _ *screen.State, _, _ *bool) { *s = "Friday works not." }, act.ErrChanged},
		"another tick":         {func(_ *string, s *screen.State, _, _ *bool) { *s = screen.On }, act.ErrChanged},
		"the box has gone":     {func(_ *string, _ *screen.State, there, _ *bool) { *there = false }, act.ErrChanged},
		"the button has gone":  {func(_ *string, _ *screen.State, _, send *bool) { *send = false }, act.ErrChanged},
		"another in its place": {func(s *string, _ *screen.State, _, _ *bool) { *s = "Friday works.␟Delete" }, act.ErrChanged},
		"it is greyed out":     {func(s *string, _ *screen.State, _, _ *bool) { *s = "Friday works.␟grey" }, act.ErrChanged},
	} {
		t.Run(name, func(t *testing.T) {
			text, tick, there, send, pressed := "Friday works.", screen.Off, true, true, 0
			p := program(func() []screen.Item {
				out := []screen.Item{thing(0, screen.Checkbox, "Everyone", "")}
				out[0].State = tick
				holds, button, _ := strings.Cut(text, "␟")
				if there {
					out = append(out, thing(0, screen.Document, "Message", holds))
				}
				if send {
					it := thing(0, screen.Button, "Send", "")
					if it.Enabled = button != "grey"; button == "Delete" {
						it.Name = button
					}
					out = append(out, it)
				}
				return out
			})
			p.Press = func(screen.Item) { pressed++ }
			on := show(t, p)
			it, boxes := find(t, on, p.App, "Send"), []screen.Item{find(t, on, p.App, "Message"), find(t, on, p.App, "Everyone")}
			on.Change(func() { c.change(&text, &tick, &there, &send) })
			if err := on.PressHolding(t.Context(), p.App, it, boxes); !errors.Is(err, c.want) {
				t.Errorf("%v, want %v", err, c.want)
			}
			if c.want == nil {
				until(t, on, "Send is pressed", func() bool { return pressed == 1 })
				return
			}
			time.Sleep(20 * time.Millisecond)
			on.Change(func() {
				if pressed != 0 {
					t.Errorf("pressed %d times, want never", pressed)
				}
			})
		})
	}
}

// "Send in 5 s" is that button still a moment later. Another number is another thing, and
// so is whoever a mail goes to.
func counts(t *testing.T, show func(*testing.T, *pretend.Program) Desk) {
	for _, c := range []struct {
		was, now, to string
		want         error
	}{
		{"Send in 5 s", "Send in 4 s", "Priya Nair", nil},
		{"Send", "Send", "Priya Nair", nil},
		{"Pay £10", "Pay £500", "Priya Nair", act.ErrChanged},
		{"Send", "Send", "Dana Kim", act.ErrChanged},
	} {
		t.Run(c.was+" "+c.now+" "+c.to, func(t *testing.T) {
			name, to, pressed := c.was, "Priya Nair", 0
			p := program(func() []screen.Item {
				return []screen.Item{thing(0, screen.Button, name, ""), thing(0, screen.Button, to, "")}
			})
			p.Press = func(screen.Item) { pressed++ }
			on := show(t, p)
			it, boxes := find(t, on, p.App, c.was), []screen.Item(nil)
			if c.was == c.now {
				boxes = append(boxes, find(t, on, p.App, "Priya Nair"))
			}
			on.Change(func() { name, to = c.now, c.to })
			if err := on.PressHolding(t.Context(), p.App, it, boxes); !errors.Is(err, c.want) {
				t.Errorf("%v, want %v", err, c.want)
			}
			if c.want == nil {
				until(t, on, "it is pressed", func() bool { return pressed == 1 })
			}
			time.Sleep(20 * time.Millisecond)
			on.Change(func() {
				if want := map[bool]int{true: 1}[c.want == nil]; pressed != want {
					t.Errorf("pressed %d times, want %d", pressed, want)
				}
			})
		})
	}
}

// A new mail comes in as they say yes, and the list puts it where the old one stood.
func again(t *testing.T, show func(*testing.T, *pretend.Program) Desk) {
	// A list of files has its names in boxes, as they can be changed there.
	for name, kind := range map[string]screen.Kind{"by a text": screen.Text, "by a box": screen.Field} {
		t.Run(name, func(t *testing.T) { rowAgain(t, show, kind) })
	}
}

func rowAgain(t *testing.T, show func(*testing.T, *pretend.Program) Desk, kind screen.Kind) {
	who, pressed := "Dana Kim", 0
	p := program(func() []screen.Item {
		return []screen.Item{
			thing(0, screen.Row, "", ""), thing(1, kind, "", who), thing(1, screen.Text, "", "12 KB"), thing(1, screen.Button, "Delete", ""),
			thing(0, screen.Row, "", ""), thing(5, kind, "", "Shop"), thing(5, screen.Text, "", "Your receipt"), thing(5, screen.Button, "Delete", ""),
		}
	})
	p.Press = func(screen.Item) { pressed++ }
	on := show(t, p)
	it := find(t, on, p.App, "Delete")
	if err := on.PressHolding(t.Context(), p.App, it, nil); err != nil {
		t.Error(err)
	}
	until(t, on, "it is pressed", func() bool { return pressed == 1 })
	on.Change(func() { who = "Priya Nair" })
	if err := on.PressHolding(t.Context(), p.App, it, nil); !errors.Is(err, act.ErrChanged) {
		t.Errorf("the Delete of another: %v, want %v", err, act.ErrChanged)
	}
	time.Sleep(20 * time.Millisecond)
	on.Change(func() {
		if pressed != 1 {
			t.Errorf("pressed %d times", pressed)
		}
	})
}

func write(t *testing.T, show func(*testing.T, *pretend.Program) Desk) {
	for name, c := range map[string]struct {
		kind     screen.Kind
		has, put string
		keep     int
		want     string
	}{
		"in an empty box":           {screen.Field, "", "priya@x.io", 0, "priya@x.io"},
		"in place of what is there": {screen.Field, "dana@x.io", "priya@x.io", 0, "priya@x.io"},
		"a search":                  {screen.Search, "monday", "friday", 0, "friday"},
		"lines":                     {screen.Document, "", "Dear Priya,\nFriday works.\n\nSam", 0, "Dear Priya,\nFriday works.\n\nSam"},
		"after their own words":     {screen.Document, "Dear Priya,", "\nFriday works.", 11, "Dear Priya,\nFriday works."},
		"in place of the end alone": {screen.Document, "Dear Priya, Monday", " Friday", 11, "Dear Priya, Friday"},
		"after signs of two halves": {screen.Document, "👍🏽 சரி 🎉", " Friday", 8, "👍🏽 சரி 🎉 Friday"},
		"behind such signs alone":   {screen.Document, "🎉 Monday", "Friday", 2, "🎉 Friday"},
	} {
		t.Run(name, func(t *testing.T) {
			has, returns := c.has, 0
			p := program(func() []screen.Item { return []screen.Item{thing(0, c.kind, "Box", has)} })
			p.Write = func(_ screen.Item, s string) { has = s }
			p.Return = func(screen.Item, steps.Keys) { returns++ }
			on := show(t, p)
			if err := on.Write(t.Context(), p.App, find(t, on, p.App, "Box"), c.keep, c.put); err != nil {
				t.Fatal(err)
			}
			until(t, on, "the program has "+c.want, func() bool { return has == c.want })
			if it := find(t, on, p.App, "Box"); it.Lines != c.want {
				t.Errorf("the box shows %q, want %q", it.Lines, c.want)
			}
			on.Change(func() {
				if returns != 0 {
					t.Error("a line break pressed Return")
				}
			})
		})
	}
}

func enter(t *testing.T, show func(*testing.T, *pretend.Program) Desk) {
	text, returns := "friday", 0
	p := program(func() []screen.Item {
		return []screen.Item{thing(0, screen.Search, "Find", text), thing(0, screen.Field, "To", "x")}
	})
	p.Return = func(it screen.Item, k steps.Keys) {
		if it.Label() == "Find" && k == (steps.Keys{Key: "return"}) {
			returns++
		}
	}
	on := show(t, p)
	it := find(t, on, p.App, "Find")
	if err := on.KeysIn(t.Context(), p.App, steps.Keys{Key: "return"}, it, []screen.Item{it}); err != nil {
		t.Fatal(err)
	}
	until(t, on, "return is pressed", func() bool { return returns == 1 })
	on.Change(func() { text = "monday" })
	if err := on.KeysIn(t.Context(), p.App, steps.Keys{Key: "return"}, it, []screen.Item{it}); !errors.Is(err, act.ErrChanged) {
		t.Errorf("%v, want it left alone once it holds something else", err)
	}
	time.Sleep(20 * time.Millisecond)
	on.Change(func() {
		if returns != 1 {
			t.Errorf("return was pressed %d times, want once", returns)
		}
	})
}

func shortcut(t *testing.T, show func(*testing.T, *pretend.Program) Desk) {
	chosen := ""
	p := program(func() []screen.Item { return []screen.Item{thing(0, screen.Text, "", "Hello")} })
	p.Menus = screen.Menus{
		{Kind: screen.MenuName, Name: "Message", Parent: -1, Enabled: true},
		{Kind: screen.Command, Name: "Send", Hint: "shift+cmd+d", Enabled: true},
		{Kind: screen.Command, Name: "Send now", Hint: "cmd+return", Enabled: true},
		{Kind: screen.Command, Name: "Archive", Enabled: false},
	}
	p.Press = func(it screen.Item) { chosen = it.Name }
	on := show(t, p)
	m, err := on.Menus(t.Context(), p.App)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.String(), "\"Message\": \"Send\", \"Send now\"\n") {
		t.Errorf("the menus are told as:\n%s", m)
	}
	if it, _, ok := m.Find("Message > Archive"); !ok || it.Enabled {
		t.Errorf("Archive is %+v, want it greyed out", it)
	}
	for keys, name := range map[string]string{"cmd+shift+d": "Send", "cmd+return": "Send now"} {
		k, _ := steps.ParseKeys(keys)
		it, ok, err := on.Shortcut(t.Context(), p.App, k)
		if !ok || it.Name != name || it.Kind != screen.Command || err != nil {
			t.Errorf("%s is %+v (%v), want %s", keys, it, err, name)
			continue
		}
		if err := on.PressHolding(t.Context(), p.App, it, nil); err != nil { // as after a yes
			t.Error(err)
		}
		until(t, on, name+" is chosen", func() bool { return chosen == name })
	}
	if it, ok, err := on.Shortcut(t.Context(), p.App, steps.Keys{Key: "d", Mods: steps.Main}); ok || err != nil {
		t.Errorf("cmd+d is %+v (%v), want none", it, err)
	}
}

func open(t *testing.T, show func(*testing.T, *pretend.Program) Desk) {
	opened := ""
	p := program(func() []screen.Item {
		return []screen.Item{thing(0, screen.Row, "", ""), thing(1, screen.Text, "", "a.pdf"), thing(0, screen.Row, "", ""), thing(3, screen.Text, "", "b.pdf")}
	})
	p.Open = func(it screen.Item) { opened = it.Label() }
	on := show(t, p)
	if err := on.Open(t.Context(), p.App, find(t, on, p.App, "b.pdf")); err != nil {
		t.Fatal(err)
	}
	until(t, on, "b.pdf is opened", func() bool { return opened == "b.pdf" })
}

func back(t *testing.T, show func(*testing.T, *pretend.Program) Desk) {
	went := 0
	p := program(func() []screen.Item { return []screen.Item{thing(0, screen.Text, "", "Page two")} })
	p.Menus = screen.Menus{
		{Kind: screen.MenuName, Name: "Go", Parent: -1, Enabled: true},
		{Kind: screen.Command, Name: "Forward", Hint: "cmd+]", Enabled: true},
		{Kind: screen.Command, Name: "Back", Hint: "cmd+[", Enabled: true},
	}
	p.Back = func() { went++ }
	p.Press = func(it screen.Item) {
		if it.Name == "Back" {
			went++
		}
	}
	on := show(t, p)
	if err := on.Back(t.Context(), p.App); err != nil {
		t.Fatal(err)
	}
	until(t, on, "it went back", func() bool { return went == 1 })
}

func closed(t *testing.T, show func(*testing.T, *pretend.Program) Desk) {
	there, pressed := true, 0
	p := program(func() []screen.Item { return []screen.Item{thing(0, screen.Button, "Send", "")} })
	p.Press = func(screen.Item) { pressed++ }
	draw := p.Draw
	p.Draw = func() []screen.Item {
		if !there {
			return nil
		}
		return draw()
	}
	on := show(t, p)
	it := find(t, on, p.App, "Send")
	on.Change(func() { there = false })
	if v, err := on.Read(t.Context(), p.App); !errors.Is(err, act.ErrNoWindow) {
		t.Errorf("%v and %d things, want that there is no window", err, len(v))
	}
	if err := on.PressHolding(t.Context(), p.App, it, []screen.Item{it}); err == nil {
		t.Error("a button of a window that closed can be pressed")
	}
	time.Sleep(20 * time.Millisecond)
	on.Change(func() {
		if pressed != 0 {
			t.Errorf("it was pressed %d times", pressed)
		}
	})
}

// The person says no to the app's own question while the agent's is still open.
func away(t *testing.T, show func(*testing.T, *pretend.Program) Desk) {
	asks, pressed := true, 0
	p := program(func() []screen.Item {
		out := []screen.Item{thing(0, screen.Button, "New note", "")}
		if asks {
			out = append(out, thing(0, screen.Dialog, "Delete all?", ""), thing(2, screen.Text, "", "Delete all?"), thing(2, screen.Button, "Delete", ""))
		}
		return out
	})
	p.Press = func(screen.Item) { pressed++ }
	on := show(t, p)
	it := find(t, on, p.App, "Delete")
	on.Change(func() { asks = false })
	if v, err := on.Read(t.Context(), p.App); err != nil || v.First(screen.Dialog) >= 0 {
		t.Errorf("%v, and there is still a box:\n%s", err, v.List().Text)
	}
	if err := on.PressHolding(t.Context(), p.App, it, nil); !errors.Is(err, act.ErrChanged) {
		t.Errorf("a press on a button of a box that was closed: %v, want %v", err, act.ErrChanged)
	}
	time.Sleep(20 * time.Millisecond)
	on.Change(func() {
		if pressed != 0 {
			t.Errorf("it was pressed %d times", pressed)
		}
	})
}

func stopped(t *testing.T, show func(*testing.T, *pretend.Program) Desk) {
	did := 0
	p := program(func() []screen.Item {
		return []screen.Item{thing(0, screen.Button, "Send", ""), thing(0, screen.Field, "To", "")}
	})
	p.Press, p.Write, p.Return = func(screen.Item) { did++ }, func(screen.Item, string) { did++ }, func(screen.Item, steps.Keys) { did++ }
	on := show(t, p)
	send, to := find(t, on, p.App, "Send"), find(t, on, p.App, "To")
	ctx, stop := context.WithCancel(t.Context())
	stop()
	for what, err := range map[string]error{
		"press": on.Press(ctx, p.App, send), "press holding": on.PressHolding(ctx, p.App, send, []screen.Item{to}), "open": on.Open(ctx, p.App, send),
		"write": on.Write(ctx, p.App, to, 0, "x"), "return": on.KeysIn(ctx, p.App, steps.Keys{Key: "return"}, to, nil), "keys": on.Keys(ctx, p.App, steps.Keys{Key: "tab"}),
	} {
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v, want it not begun", what, err)
		}
	}
	if _, err := on.Read(ctx, p.App); !errors.Is(err, context.Canceled) {
		t.Errorf("read: %v", err)
	}
	time.Sleep(20 * time.Millisecond)
	on.Change(func() {
		if did != 0 {
			t.Errorf("%d things were done", did)
		}
	})
}

// sam says yes to all, and notes what was asked.
type sam struct {
	pretend.Unseen
	asked []string
	ask   func(q act.Question, changed <-chan act.Question) act.Answer
}

func (s *sam) MayUse(context.Context, act.App, bool) (bool, error) { return true, nil }
func (s *sam) Uses(act.App) bool                                   { return true }
func (s *sam) Still(ctx context.Context) error                     { return ctx.Err() }
func (s *sam) Did(string)                                          {}
func (s *sam) Ask(ctx context.Context, q act.Question, changed <-chan act.Question) (act.Answer, error) {
	s.asked = append(s.asked, q.Text)
	if s.ask != nil {
		return s.ask(q, changed), ctx.Err()
	}
	return act.Answer{Yes: true, Of: q}, ctx.Err()
}

func inbox() *pretend.Mail {
	return pretend.NewMail(
		pretend.Letter{From: "Dana Kim", Subject: "Lunch?", At: "11:10", Text: "Are you free at one?"},
		pretend.Letter{From: "Priya Nair", Subject: "Friday", At: "10:12", Text: "Does Friday still work for you?"},
	)
}

func does(t *testing.T, w *act.Worker, lines ...string) act.Report {
	t.Helper()
	sight, err := w.Look(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	c := make(chan string, len(lines))
	for _, l := range lines {
		c <- l
	}
	close(c)
	return w.Run(t.Context(), sight.List, c, nil)
}

func job(t *testing.T, show func(*testing.T, *pretend.Program) Desk) {
	mail, who := inbox(), &sam{}
	on := show(t, &mail.Program)
	began := time.Now()
	got := does(t, act.New(on, who, nil, mail.App, "Answer Priya that Friday works for me"),
		`press "Priya Nair"`, `press "Reply"`, `type "Message" "Friday works for me."`, `press "Send"`, `say "Done."`)
	t.Logf("it took %s", time.Since(began).Round(time.Millisecond))
	on.Change(func() {
		if want := []pretend.Reply{{To: "Priya Nair", Text: "Friday works for me."}}; got.Next != act.Answered || !slices.Equal(mail.Sent, want) {
			t.Errorf("%+v, sent %+v, want %+v", got, mail.Sent, want)
		}
	})
	if want := []string{"“Friday works for me.” Send it to Priya Nair?"}; !slices.Equal(who.asked, want) {
		t.Errorf("asked %q, want %q", who.asked, want)
	}
}

func forward(t *testing.T, show func(*testing.T, *pretend.Program) Desk) {
	mail, who := inbox(), &sam{}
	on := show(t, &mail.Program)
	got := does(t, act.New(on, who, nil, mail.App, "Forward Priya's mail to dana@x.io and say see below"),
		`press "Priya Nair"`, `press "Forward"`, `type "To:" "dana@x.io"`, `type "Message" "See below."`, `press "Send"`)
	on.Change(func() {
		if want := []pretend.Reply{{To: "dana@x.io", Text: "See below."}}; !slices.Equal(mail.Sent, want) {
			t.Errorf("%+v, sent %+v, want %+v", got, mail.Sent, want)
		}
	})
	if want := []string{"“See below.” Send it to dana@x.io?"}; !slices.Equal(who.asked, want) {
		t.Errorf("asked %q, want %q", who.asked, want)
	}
}

// yes is given to the first words while the person changes them by hand. It sends
// nothing: they are asked again, with what stands there now.
func yes(t *testing.T, show func(*testing.T, *pretend.Program) Desk) {
	mail, who := inbox(), &sam{}
	on := show(t, &mail.Program)
	who.ask = func(q act.Question, _ <-chan act.Question) act.Answer {
		if len(who.asked) == 1 {
			on.Change(func() { mail.Draft = "Friday works. See you!" })
		}
		return act.Answer{Yes: true, Of: q}
	}
	does(t, act.New(on, who, nil, mail.App, "Answer Priya that Friday works"), `press "Priya Nair"`, `press "Reply"`, `type "Message" "Friday works."`, `press "Send"`)
	on.Change(func() {
		if want := []pretend.Reply{{To: "Priya Nair", Text: "Friday works. See you!"}}; !slices.Equal(mail.Sent, want) {
			t.Errorf("sent %+v, want %+v", mail.Sent, want)
		}
	})
	if want := []string{"“Friday works.” Send it to Priya Nair?", "“Friday works. See you!” Send it to Priya Nair?"}; !slices.Equal(who.asked, want) {
		t.Errorf("asked %q, want %q", who.asked, want)
	}
}

// mixed is two boxes of one name. What is written goes in the one that was read.
func mixed(t *testing.T, show func(*testing.T, *pretend.Program) Desk) {
	has := []string{"one", "two"}
	p := program(func() []screen.Item {
		return []screen.Item{thing(0, screen.Field, "Name", has[0]), thing(0, screen.Field, "Name", has[1])}
	})
	p.Write = func(it screen.Item, s string) {
		for i := range has {
			if it.Lines == has[i] || it.Value == has[i] {
				has[i] = s
				return
			}
		}
	}
	on := show(t, p)
	v, err := on.Read(t.Context(), p.App)
	if err != nil {
		t.Fatal(err)
	}
	both, _ := v.Named("Name", true)
	if len(both) != 2 {
		t.Fatalf("%d boxes, want both", len(both))
	}
	if err := on.Write(t.Context(), p.App, both[1], 0, "three"); err != nil {
		t.Fatal(err)
	}
	until(t, on, "the second is written in", func() bool { return slices.Equal(has, []string{"one", "three"}) })
}
