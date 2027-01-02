//go:build darwin

package hands_test

import (
	"cmp"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
	"github.com/LaplacianAI/openarity/apps/device/mac/hands"
	"github.com/LaplacianAI/openarity/apps/device/mac/testapp/window"
)

// What is tried here takes another program: a web page, which is one of its own even
// in our window, real keys and clicks, and an app that hangs or quits.
func besides(t *testing.T) {
	t.Helper()
	if !beside {
		t.Skip("it needs DEVICE_TEST_SCREEN=1, and shows windows")
	}
}

func soon(t *testing.T, what string, is func() bool) {
	t.Helper()
	for began := time.Now(); time.Since(began) < 5*time.Second; time.Sleep(10 * time.Millisecond) {
		if is() {
			return
		}
	}
	t.Errorf("it never came: %s", what)
}

func item(t *testing.T, on act.Computer, app act.App, name string) (it screen.Item) {
	t.Helper()
	var v screen.View
	soon(t, name+" is there", func() bool {
		v, _ = on.Read(t.Context(), app)
		at := slices.IndexFunc(v, func(t screen.Item) bool { return t.Label() == name && t.Kind != screen.Text && t.Kind != screen.Group })
		if at >= 0 {
			it = v[at]
		}
		return at >= 0
	})
	if t.Failed() {
		t.Fatalf("it shows:\n%s", v.List().Text)
	}
	return it
}

func TestAWebPageIsReadAndWorked(t *testing.T) {
	besides(t)
	var mu sync.Mutex
	did, holds := []string{}, map[string]string{"Message": "Dear Priya,", "Note": "It is on Monday"}
	const styled = "Dear <b>Priya</b>, <i>hi</i>"
	note := func(s string) { mu.Lock(); defer mu.Unlock(); did = append(did, s) }
	p := program(func() []screen.Item {
		page := thing(0, screen.Page, "Tickets", "https://shop.example/tickets")
		link := thing(1, screen.Link, "Read more", "")
		link.To = "https://shop.example/more"
		mail := thing(1, screen.Document, "Mail", styled)
		mail.Hint = "styled"
		hidden := thing(1, screen.Button, "Send all", "")
		hidden.Hint = "hidden"
		entry := thing(1, screen.Text, "", "Row twelve")
		entry.Hint = "takes a click"
		return []screen.Item{
			page, thing(1, screen.Heading, "", "Two are left"), thing(1, screen.Text, "", "They cost 4 each."), thing(1, screen.Button, "Buy", ""), link,
			thing(1, screen.Field, "Name", holds["Name"]), thing(1, screen.Password, "Password", ""), thing(1, screen.Document, "Message", holds["Message"]),
			thing(1, screen.Document, "Note", holds["Note"]), mail, hidden, entry,
		}
	})
	p.Press = func(it screen.Item) {
		if it.Kind == screen.Text { // its hint is how it is drawn
			it.Hint = ""
		}
		note("press " + it.Label())
	}
	p.Return = func(it screen.Item, _ steps.Keys) { note("return in " + it.Label()) }
	p.Write = func(it screen.Item, s string) { holds[it.Label()] = s }
	on := show(t, p)

	buy := item(t, on, p.App, "Buy")
	v, err := on.Read(t.Context(), p.App)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(v.List().Text, "Send all") {
		t.Errorf("what nobody can see is told:\n%s", v.List().Text)
	}
	at := v.First(screen.Page)
	if at < 0 || v.Part(v.Place(buy)) != at {
		t.Fatalf("no page with the button in it:\n%s", v.List().Text)
	}
	for _, want := range []string{"Two are left", "They cost 4 each."} {
		if !slices.ContainsFunc(v, func(it screen.Item) bool { return it.Says() == want }) {
			t.Errorf("%q is missing in:\n%s", want, v.List().Text)
		}
	}
	if it := item(t, on, p.App, "Read more"); it.Kind != screen.Link || it.To != "https://shop.example/more" {
		t.Errorf("the link is %+v", it)
	}
	if it := item(t, on, p.App, "Password"); it.Kind != screen.Password || it.Value != "" || it.Lines != "" {
		t.Errorf("the password is told: %+v", it)
	}
	var page act.Page
	soon(t, "the page is loaded", func() bool {
		page, err = on.Page(t.Context(), p.App, v[at])
		return err == nil && page.Loaded && strings.Contains(page.Words, "They cost 4 each.")
	})
	if page.Address != "https://shop.example/tickets" || strings.Contains(page.Words, "secret") {
		t.Errorf("the page is %+v", page)
	}

	if err := on.Press(t.Context(), p.App, buy); err != nil {
		t.Error(err)
	}
	if err := on.Press(t.Context(), p.App, item(t, on, p.App, "Read more")); err != nil {
		t.Error(err)
	}
	texts, fit := v.Shown("Row twelve")
	if len(texts) != 1 || fit != screen.Whole {
		t.Fatalf("the text to click is %+v", texts)
	}
	if err := on.Press(t.Context(), p.App, texts[0]); err != nil {
		t.Errorf("a text that takes a click: %v", err)
	}
	for name, w := range map[string]struct {
		keep      int
		put, want string
	}{
		"Name": {0, "Sam", "Sam"}, "Message": {11, "\nFriday works.", "Dear Priya,\nFriday works."},
		"Note": {9, "the friday after. ok", "It is on the friday after. ok"}, // and not The Friday, as Monday had a capital
		"Mail": {14, "\nFriday works.", styled},                              // whose own words stay set as they were
	} {
		if err := on.Write(t.Context(), p.App, item(t, on, p.App, name), w.keep, w.put); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		soon(t, name+" holds "+w.want, func() (ok bool) {
			on.Change(func() {
				if ok = holds[name] == w.want; name == "Mail" {
					ok = strings.HasPrefix(holds[name], strings.TrimSuffix(w.want, "</i>")) && strings.Contains(holds[name], "Friday works.") && strings.Contains(holds[name], "<div>")
				}
			})
			return ok
		})
	}
	name := item(t, on, p.App, "Name")
	if err := on.KeysIn(t.Context(), p.App, steps.Keys{Key: "return"}, name, []screen.Item{name}); err != nil {
		t.Error(err)
	}
	want := []string{"press Buy", "press Read more", "press Row twelve", "return in Name"}
	soon(t, "all of them", func() bool { mu.Lock(); defer mu.Unlock(); return len(did) >= len(want) })
	if mu.Lock(); !slices.Equal(did, want) {
		t.Errorf("did %q, want %q", did, want)
	}
	mu.Unlock()
	on.Window.Close()
	if page, err := on.Page(t.Context(), p.App, v[at]); err == nil {
		t.Errorf("a page that is gone is told as %+v", page)
	}
}

func TestKeysGoWhereTheyAreMeant(t *testing.T) {
	besides(t)
	var mu sync.Mutex
	var got []string
	p := program(func() []screen.Item { return []screen.Item{thing(0, screen.Text, "", "Hello")} })
	p.Keys = func(k steps.Keys) { mu.Lock(); defer mu.Unlock(); got = append(got, k.String()) }
	on := show(t, p)
	item(t, on, p.App, "A window")
	want := []string{"cmd+k", "shift+cmd+left", "tab", "page down", "ctrl+opt+j", "esc", "return", "cmd+=", "a"}
	for _, s := range want {
		k, ok := steps.ParseKeys(s)
		if err := on.Keys(t.Context(), p.App, k); err != nil || !ok {
			t.Errorf("%s: %v", s, err)
		}
	}
	soon(t, "all of them", func() bool { mu.Lock(); defer mu.Unlock(); return len(got) >= len(want) })
	if mu.Lock(); !slices.Equal(got, want) {
		t.Errorf("pressed %q, want %q", got, want)
	}
	mu.Unlock()
}

// A shortcut that the window does nothing with is the menu's, as when a hand presses it.
func TestKeysThatNobodyTakesAreTheMenus(t *testing.T) {
	besides(t)
	chosen := ""
	p := program(func() []screen.Item { return []screen.Item{thing(0, screen.Text, "", "Hello")} })
	p.Menus = screen.Menus{{Kind: screen.MenuName, Name: "Edit", Parent: -1, Enabled: true}, {Kind: screen.Command, Name: "Undo", Hint: "cmd+z", Parent: 0, Enabled: true}}
	p.Press = func(it screen.Item) { chosen = it.Name }
	on := show(t, p)
	item(t, on, p.App, "A window")
	if err := on.Keys(t.Context(), p.App, steps.Keys{Key: "z", Mods: steps.Main}); err != nil {
		t.Fatal(err)
	}
	soon(t, "the command is chosen", func() (ok bool) { on.Change(func() { ok = chosen == "Undo" }); return ok })
}

// partOf is a third of the time that it takes to read all of a window here, at its quickest: enough for some of it,
// and never for all.
func partOf(t *testing.T, on desk, app act.App) time.Duration {
	t.Helper()
	best := time.Duration(math.MaxInt64)
	for range 4 {
		began := time.Now()
		if v, err := on.Read(t.Context(), app); err != nil || v.Cut() {
			t.Fatalf("all of it is to be read at first: %v", err)
		}
		best = min(best, time.Since(began))
	}
	return best / 3
}

// A window with very much in it takes too long to read. It is one that tells nothing then, but for its
// title and where the cursor is: half of the names would be no names to go by. It is typed in there all the same.
func TestAWindowThatIsTooSlowIsWorkedBySight(t *testing.T) {
	besides(t)
	defer hands.WindowIn(time.Minute)() // however slow this Mac is, all of it is read at first
	holds := ""
	p := program(func() []screen.Item {
		out := []screen.Item{thing(0, screen.Field, "Ask", holds)}
		for i := range 300 {
			out = append(out, thing(0, screen.Button, fmt.Sprintf("Button %d", i), ""))
		}
		return out
	})
	p.Write = func(_ screen.Item, s string) { holds = s }
	on := show(t, p)
	if err := on.Write(t.Context(), p.App, item(t, on, p.App, "Ask"), 0, "hello"); err != nil { // which puts the cursor there
		t.Fatal(err)
	}
	soon(t, "the cursor is there", func() bool {
		v, _ := on.Read(t.Context(), p.App)
		return slices.ContainsFunc(v, func(t screen.Item) bool { return t.Focused && t.Label() == "Ask" })
	})
	defer hands.WindowIn(partOf(t, on, p.App))() // some of it is read, and never all, on any Mac
	v, err := on.Read(t.Context(), p.App)
	if err != nil || v.Title() != "A window" || !act.Bare(v) || !v.Cut() {
		t.Fatalf("it is read as (%v):\n%.400s", err, v.List().Text)
	}
	if w := v[0]; w.W < 40 || w.H < 40 || w.Kind != screen.Window {
		t.Errorf("the window is %+v", w)
	}
	at := slices.IndexFunc(v, func(t screen.Item) bool { return t.Focused })
	if at < 0 || len(v) != 2 {
		t.Fatalf("the cursor is nowhere among %d things", len(v))
	}
	if err := on.Write(t.Context(), p.App, v[at], 0, "/compact"); err != nil {
		t.Error(err)
	}
	soon(t, "it is typed", func() (ok bool) { on.Change(func() { ok = holds == "/compact" }); return ok })
	began := time.Now()
	if _, err := on.Read(t.Context(), p.App); err != nil || time.Since(began) > time.Second {
		t.Errorf("it is read again after %s (%v)", time.Since(began), err)
	}
}

// Of an app that does not answer macOS itself knows the window. Its title is told only where pictures are allowed.
func TestTheWindowOfAnAppThatHangsIsKnown(t *testing.T) {
	besides(t)
	p := program(func() []screen.Item { return []screen.Item{thing(0, screen.Text, "", "Hello")} })
	on := show(t, p)
	item(t, on, p.App, "A window")
	v, err := hands.Titled(p.App)
	switch {
	case !hands.SeeAllowed():
		if err == nil && v.Title() == "" {
			t.Error("a window with no title is given, which may be a private one")
		}
	case err != nil || v.Title() != "A window" || v[0].W < 40 || !act.Bare(v):
		t.Errorf("it is %+v (%v)", v, err)
	}
	if _, err := hands.Titled(act.App{Name: "None", PID: 999999}); err == nil {
		t.Error("an app that is not there has a window")
	}
	p.Kind = act.Browser
	if v, err := hands.Titled(p.App); err == nil {
		t.Errorf("that of a browser, which may be a private one, is given: %+v", v)
	}
}

// That one window was slow says nothing of another of its app, and nothing of itself for ever.
func TestAnotherWindowOfASlowAppIsReadInFull(t *testing.T) {
	besides(t)
	defer hands.WindowIn(time.Minute)()
	closed := false
	p := program(func() []screen.Item {
		out := []screen.Item{}
		for i := range 300 {
			out = append(out, thing(0, screen.Button, fmt.Sprintf("Button %d", i), ""))
		}
		return out
	})
	all := p.Draw
	p.Draw = func() []screen.Item {
		if closed {
			return nil
		}
		return all()
	}
	on := show(t, p)
	item(t, on, p.App, "Button 9") // those further down are asked as well, and left out, as nobody can see them
	third := partOf(t, on, p.App)
	slowed := func() {
		t.Helper()
		defer hands.WindowIn(third)()
		soon(t, "it is too slow", func() bool { v, err := on.Read(t.Context(), p.App); return err == nil && v.Cut() && v[0].Ref != nil })
	}
	full := func() bool { v, err := on.Read(t.Context(), p.App); return err == nil && !v.Cut() && len(v) > 9 }

	undo := hands.Slow(third, time.Minute)
	defer func() { undo() }()
	slowed()
	if full() {
		t.Error("all of a window that is known to be slow is read again at once")
	}
	on.Change(func() { closed = true })
	on.Change(func() { closed = false })
	soon(t, "another window is read in full", full)

	slowed()
	undo()
	undo = hands.Slow(third, 0)
	if !full() {
		t.Error("a window that was slow once is not tried again")
	}
}

// What has the cursor in a web page is typed in by the ways of a page, though the page was not read that far.
func TestAPageThatIsTooSlowIsTypedIn(t *testing.T) {
	besides(t)
	defer hands.WindowIn(time.Minute)()
	defer hands.Slow(time.Minute, 0)()
	const styled = "Dear <b>Priya</b>, <i>hi</i>"
	holds := ""
	p := program(func() []screen.Item {
		out := []screen.Item{thing(0, screen.Page, "A new one", "https://shop.example/mail")}
		for i := range 60 {
			out = append(out, thing(1, screen.Button, fmt.Sprintf("Button %d", i), ""))
		}
		mail := thing(1, screen.Document, "Mail", styled)
		mail.Hint = "styled"
		return append(out, mail)
	})
	p.Write = func(_ screen.Item, s string) { holds = s }
	on := show(t, p)
	var v screen.View
	soon(t, "the page is loaded", func() bool {
		v, _ = on.Read(t.Context(), p.App)
		page := v.First(screen.Page)
		if page < 0 {
			return false
		}
		is, err := on.Page(t.Context(), p.App, v[page])
		return err == nil && is.Loaded && strings.Contains(is.Words, "Priya")
	})
	if err := on.Write(t.Context(), p.App, item(t, on, p.App, "Mail"), 14, "\nFriday works."); err != nil { // which puts the cursor there
		t.Fatal(err)
	}
	soon(t, "the first of it is typed", func() (ok bool) {
		on.Change(func() { ok = strings.Contains(holds, "Friday works.") })
		return ok
	})
	at := -1
	for try := 0; at < 0 && try < 400; try++ {
		undo := hands.WindowIn(time.Duration(1+try%20) * time.Millisecond)
		v, _ = on.Read(t.Context(), p.App)
		undo()
		if v.Cut() {
			at = slices.IndexFunc(v, func(t screen.Item) bool { return t.Focused && t.Kind.TakesText() })
		}
	}
	if at < 0 {
		t.Fatal("where the cursor is was never told of a page that is too slow")
	}
	if err := on.Write(t.Context(), p.App, v[at], utf8.RuneCountInString(v[at].Lines), " Bye."); err != nil {
		t.Fatal(err)
	}
	soon(t, "it is typed", func() (ok bool) {
		on.Change(func() { ok = strings.Contains(holds, "Bye.") && strings.Contains(holds, "<b>Priya</b>") })
		return ok
	})
}

// Some apps draw what they show themselves, and it offers nothing by its name. It is
// clicked where it stands, and typed in. The pointer is the person's, and goes back.
func TestWhatOffersNothingIsClickedAndTyped(t *testing.T) {
	besides(t)
	var pressed, returns int
	holds := "$ "
	p := program(func() []screen.Item {
		button, lost, box := thing(0, screen.Button, "Draw", ""), thing(0, screen.Button, "Erase", ""), thing(0, screen.Document, "Terminal", holds)
		button.Hint, lost.Hint, box.Hint = "bare", "bare, lost", "bare"
		return []screen.Item{button, lost, box}
	})
	p.Press = func(screen.Item) { pressed++ }
	p.Write = func(_ screen.Item, s string) { holds = s }
	p.Return = func(screen.Item, steps.Keys) { returns++ }
	on := show(t, p)
	x, y := window.Pointer()
	if err := on.Press(t.Context(), p.App, item(t, on, p.App, "Draw")); err != nil {
		t.Fatal(err)
	}
	soon(t, "it is clicked", func() (ok bool) { on.Change(func() { ok = pressed == 1 }); return ok })
	if nx, ny := window.Pointer(); nx != x || ny != y {
		t.Errorf("the pointer is at %v,%v and was at %v,%v", nx, ny, x, y)
	}
	if err := on.Press(t.Context(), p.App, item(t, on, p.App, "Erase")); err == nil {
		t.Error("it was clicked where nobody can tell what lies there")
	}
	began := time.Now()
	if err := on.Write(t.Context(), p.App, item(t, on, p.App, "Terminal"), 2, "echo “hi” 🎉\nrm -rf x"); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took > time.Second {
		t.Errorf("it was typed after %s, though it says that it takes no text", took)
	}
	soon(t, "it is typed", func() (ok bool) { on.Change(func() { ok = holds == "$ echo “hi” 🎉 rm -rf x" }); return ok })
	time.Sleep(100 * time.Millisecond)
	on.Change(func() {
		if holds != "$ echo “hi” 🎉 rm -rf x" || returns != 0 || pressed != 1 {
			t.Errorf("it holds %q, return was pressed %d times, and %d buttons", holds, returns, pressed)
		}
	})
}

func TestAnAppThatHangs(t *testing.T) {
	besides(t)
	p := program(func() []screen.Item { return []screen.Item{thing(0, screen.Button, "Send", "")} })
	on := show(t, p)
	it := item(t, on, p.App, "Send")
	const hangs = 8 * time.Second
	on.Hang(hangs)
	began := time.Now()
	if v, err := on.Read(t.Context(), p.App); err == nil && (len(v) != 1 || v.Title() != "A window") { // that alone macOS knows
		t.Errorf("it was read while it hangs:\n%s", v.List().Text)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("that was known after %s", took)
	}
	if err := on.PressHolding(t.Context(), p.App, it, []screen.Item{it}); err == nil {
		t.Error("it was pressed while nobody knows what it holds")
	}
	time.Sleep(hangs - time.Since(began))
	item(t, on, p.App, "Send") // and goes on
}

func TestAnAppThatQuits(t *testing.T) {
	besides(t)
	p := program(func() []screen.Item {
		return []screen.Item{thing(0, screen.Button, "Send", ""), thing(0, screen.Field, "To", "")}
	})
	on := show(t, p)
	send, to := item(t, on, p.App, "Send"), item(t, on, p.App, "To")
	on.Window.Close()
	began := time.Now()
	for what, err := range map[string]error{
		"read": func() error { _, err := on.Read(t.Context(), p.App); return err }(), "press": on.Press(t.Context(), p.App, send),
		"press holding": on.PressHolding(t.Context(), p.App, send, []screen.Item{to}), "write": on.Write(t.Context(), p.App, to, 0, "x"),
	} {
		if err == nil {
			t.Errorf("%s: it says that it did", what)
		}
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("that was known after %s", took)
	}
}

func TestAppsAndAddressesAreOpened(t *testing.T) {
	besides(t)
	p := program(func() []screen.Item { return []screen.Item{thing(0, screen.Text, "", "Hello")} })
	on := show(t, p)
	front := func(is func(act.App) bool) func() bool {
		return func() bool { app, err := on.Front(t.Context()); return err == nil && is(app) }
	}
	soon(t, "our window is in front", front(func(a act.App) bool { return a.PID == p.PID && a.Kind == act.Plain }))
	all, err := on.Apps(t.Context())
	name, _ := words.Meant(all, "calculator")
	if err != nil || name == "" {
		t.Fatalf("there is no Calculator among %q (%v)", all, err)
	}
	app, err := on.Launch(t.Context(), name)
	if err != nil || app.Name != name || app.PID == 0 {
		t.Fatalf("%+v (%v)", app, err)
	}
	soon(t, "the Calculator is in front", front(func(a act.App) bool { return a == app && a.Kind == act.Plain }))
	if err := on.Browse(t.Context(), "https://example.com/", act.App{}); err != nil {
		t.Fatal(err)
	}
	soon(t, "the browser is in front", front(func(a act.App) bool { return a.Kind == act.Browser }))
	if _, err := on.Launch(t.Context(), "Finder"); err != nil {
		t.Fatal(err)
	}
	soon(t, "the Finder is in front", front(func(a act.App) bool { return a.Kind == act.Files }))
}

// Another app's window is on top of what would be clicked. That one is not what the
// agent was shown.
func TestWhatIsCoveredIsNotClicked(t *testing.T) {
	besides(t)
	pressed, sent := map[string]int{}, map[string]int{}
	drawn := func(name string, pressed map[string]int) *pretend.Program {
		p := program(func() []screen.Item {
			it := thing(0, screen.Button, name, "")
			it.Hint = "bare"
			return []screen.Item{it}
		})
		p.Press = func(it screen.Item) { pressed[it.Label()]++ }
		return p
	}
	under, over := drawn("Draw", pressed), drawn("Send", sent)
	on := show(t, under)
	it := item(t, on, under.App, "Draw")
	top := show(t, over) // at the same place
	item(t, top, over.App, "Send")
	soon(t, "it is in front", func() bool { app, err := top.Front(t.Context()); return err == nil && app.PID == over.PID })
	if err := on.Press(t.Context(), under.App, it); err == nil {
		t.Error("it was clicked through what covers it")
	}
	time.Sleep(200 * time.Millisecond)
	on.Change(func() {
		if under := pressed["Draw"]; under != 0 {
			t.Errorf("what is covered was pressed %d times", under)
		}
	})
	top.Change(func() {
		if over := sent["Send"]; over != 0 {
			t.Errorf("what covers it was pressed %d times", over)
		}
	})
}

// A box of the app's own stands over a button that has no name for its press. What is there
// is not what was meant, though it is the same app's.
func TestABoxInFrontTakesNoClickMeantForAnother(t *testing.T) {
	besides(t)
	asks, pressed := false, []string{}
	p := program(func() (out []screen.Item) {
		for i := range 20 { // some of them are beneath the box, wherever macOS hangs it
			draw := thing(0, screen.Button, fmt.Sprint("Draw ", i), "")
			draw.Hint = "bare"
			out = append(out, draw)
		}
		if asks {
			box := len(out) + 1
			out = append(out, thing(0, screen.Dialog, "Delete all?", ""), thing(box, screen.Text, "", "Delete all?"), thing(box, screen.Button, "Delete", ""))
		}
		return out
	})
	p.Press = func(it screen.Item) { pressed = append(pressed, it.Label()) }
	on := show(t, p)
	item(t, on, p.App, "Draw 0")
	on.Change(func() { asks = true })
	item(t, on, p.App, "Delete")
	time.Sleep(time.Second) // it slides down
	v, err := on.Read(t.Context(), p.App)
	if err != nil || v.First(screen.Dialog) < 0 {
		t.Fatalf("no box (%v):\n%s", err, v.List().Text)
	}
	box, tried := v[v.First(screen.Dialog)], 0
	for _, it := range v {
		if it.Kind != screen.Button || !strings.HasPrefix(it.Name, "Draw") || it.Y < box.Y+10 || it.Y+it.H > box.Y+box.H-10 {
			continue
		}
		tried++
		for what, err := range map[string]error{"press": on.Press(t.Context(), p.App, it), "open": on.Open(t.Context(), p.App, it)} {
			if err == nil {
				t.Errorf("%s %s: it says that it did", what, it.Name)
			}
		}
	}
	if tried == 0 {
		t.Errorf("none is beneath the box, which is at %v,%v and %v high", box.X, box.Y, box.H)
	}
	time.Sleep(200 * time.Millisecond)
	on.Change(func() {
		if len(pressed) != 0 {
			t.Errorf("%q was pressed", pressed)
		}
	})
}

// chrome shows a page in a Chrome with a profile of its own, which is not the person's. It
// tells what is on its page once it is asked to.
func chrome(t *testing.T, html string) (act.App, *hands.Hands) {
	t.Helper()
	besides(t)
	const program = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	if _, err := os.Stat(program); err != nil && os.Getenv("CI") == "" {
		t.Skip("there is no Chrome")
	}
	dir, err := os.MkdirTemp("", "chrome")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for began := time.Now(); os.RemoveAll(dir) != nil && time.Since(began) < 5*time.Second; { // its helpers write until they are gone
			time.Sleep(100 * time.Millisecond)
		}
	})
	page := filepath.Join(dir, "page.html")
	if err := os.WriteFile(page, []byte(html), 0o600); err != nil {
		t.Fatal(err)
	}
	c := exec.CommandContext(t.Context(), program, "--user-data-dir="+dir, "--no-first-run", "--no-default-browser-check", "--disable-sync", "--use-mock-keychain", "file://"+page)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })
	app, h := act.App{PID: c.Process.Pid, Name: "Google Chrome", Kind: act.Browser}, hands.New()
	t.Cleanup(h.Close)
	for began := time.Now(); time.Since(began) < 40*time.Second; time.Sleep(200 * time.Millisecond) { // its first start takes a while
		if v, err := h.Read(t.Context(), app); err == nil && v.First(screen.Page) >= 0 {
			break
		}
	}
	return app, h
}

// A page keeps the text of a box for formatted text itself. It is to know of what is typed
// there, and what it does not know of is not to stand there as if it were written: a page
// has its own text back a moment later, or sends nothing.
func TestAPageOfChromeKnowsWhatIsTyped(t *testing.T) {
	app, h := chrome(t, `<!doctype html><title>Chat</title><style>.none::before, [aria-label=Drawn]:empty::before { content: 'Write a message'; float: left; height: 0 }</style>
<div contenteditable role=textbox aria-label=Bare></div>
<div contenteditable role=textbox aria-label=Drawn></div>
<div contenteditable role=textbox aria-label=Kept></div>
<div contenteditable role=textbox aria-label=Hinted></div>
<textarea aria-label=Plain></textarea>
<script>
const box = name => document.querySelector('[aria-label=' + name + ']');
const tell = (name, has) => document.title = name + ' has ' + (has || 'nothing');
for (const name of ['Bare', 'Drawn', 'Plain']) box(name).oninput = e => {
  if (e.target.innerHTML === '<br>') e.target.replaceChildren();
  tell(name, e.target.value ?? e.target.innerText.trim());
};
function keeps(name, hint) {
  let has = ''; const at = box(name), seen = new MutationObserver(() => setTimeout(draw, 300));
  function draw() {
    const p = document.createElement('p');
    if (has) p.textContent = has; else { p.append(document.createElement('br')); if (hint) p.className = 'none'; }
    at.replaceChildren(p); seen.takeRecords();
    if (document.activeElement === at) getSelection().selectAllChildren(p), getSelection().collapseToEnd();
  }
  seen.observe(at, { childList: true, characterData: true, subtree: true });
  at.addEventListener('beforeinput', e => {
    e.preventDefault();
    if (!getSelection().isCollapsed) has = has.replace(getSelection().toString().trim(), '');
    has += e.data ?? ''; draw(); tell(name, has);
  });
  draw();
}
keeps('Kept'); keeps('Hinted', true);
</script>`)
	knows := func(want string) {
		t.Helper()
		soon(t, "the page says "+want, func() bool {
			v, err := h.Read(t.Context(), app)
			return err == nil && strings.HasPrefix(v.Title(), want)
		})
	}
	goTo(t, h, app.PID)
	for _, name := range []string{"Bare", "Drawn", "Kept", "Hinted", "Plain"} {
		hinted := name == "Drawn" || name == "Hinted"
		box := item(t, h, app, name)
		blank, err := h.Blank(t.Context(), app, box)
		if err != nil || blank != hinted {
			t.Errorf("%s: it shows %q alone as its hint: %v, %v", name, box.Lines, blank, err)
		}
		keep := 0
		if blank {
			keep = utf8.RuneCountInString(box.Lines) // nothing is to be deleted
		}
		for _, words := range []string{"Friday works.", "Monday does.", ""} {
			if err := h.Write(t.Context(), app, item(t, h, app, name), keep, words); err != nil {
				t.Errorf("%s, %q: %v", name, words, err)
			}
			knows(name + " has " + cmp.Or(words, "nothing"))
			keep = 0
			if blank, err := h.Blank(t.Context(), app, item(t, h, app, name)); err != nil || blank != (hinted && words == "") {
				t.Errorf("%s with %q: its hint alone: %v, %v", name, words, blank, err)
			}
			if words != "" && name != "Plain" { // their next key takes nothing away; a plain field is never given the cursor
				if err := h.Keys(t.Context(), app, steps.Keys{Key: "x"}); err != nil {
					t.Error(err)
				}
				knows(name + " has " + words + "x")
			}
		}
	}

	finder, err := exec.CommandContext(t.Context(), "pgrep", "-x", "Finder").Output()
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(finder)))
	goTo(t, h, pid)
	for _, name := range []string{"Drawn", "Hinted"} {
		if blank, err := h.Blank(t.Context(), app, item(t, h, app, name)); blank || err == nil || !strings.Contains(err.Error(), "only while it is in front") {
			t.Errorf("%s behind the Finder: its hint alone: %v, %v", name, blank, err)
		}
	}
	for _, name := range []string{"Bare", "Kept"} {
		if err := h.Write(t.Context(), app, item(t, h, app, name), 0, "Friday works."); err == nil || !strings.Contains(err.Error(), "only while it is in front") {
			t.Errorf("%s behind the Finder: %v", name, err)
		}
		soon(t, name+" shows nothing", func() bool { return strings.TrimSpace(item(t, h, app, name).Lines) == "" })
	}
	if err := h.Write(t.Context(), app, item(t, h, app, "Plain"), 0, "Friday works."); err != nil {
		t.Error(err)
	}
	knows("Plain has Friday works.")
}

func TestChromeTellsWhatIsOnItsPage(t *testing.T) {
	app, h := chrome(t, `<!doctype html><title>Tickets</title><h1>Two are left</h1>
<input aria-label=Name oninput="document.title='Name: '+this.value"><textarea aria-label=Message>Dear Priya,</textarea>
<div contenteditable role=textbox aria-label=Mail oninput="document.title='Mail: '+this.innerHTML">Dear <b>Priya</b>,</div>
<div contenteditable role=textbox aria-label=Reply oninput="document.title=(this.querySelector('a')?'Kept: ':'Lost: ')+this.innerText.trim()"><div>She wrote:</div><div>Does <a href="https://example.com/">Friday</a> work?</div></div>
<div contenteditable role=textbox aria-label=Logo oninput="document.title=(this.querySelector('img')?'Kept: ':'Lost: ')+this.innerText.trim()"><div><img alt=Acme width=20 height=20 src="data:image/gif;base64,R0lGODlhAQABAAAAACw="></div></div>
<button onclick="document.title='bought'">Buy</button>`)
	title := func(want string) {
		t.Helper()
		soon(t, "its title is "+want, func() bool {
			v, err := h.Read(t.Context(), app)
			return err == nil && strings.HasPrefix(v.Title(), want)
		})
	}
	title("Tickets")
	goTo(t, h, app.PID)
	if err := h.Write(t.Context(), app, item(t, h, app, "Name"), 0, "Sam"); err != nil {
		t.Error(err)
	}
	title("Name: Sam")
	if err := h.Write(t.Context(), app, item(t, h, app, "Message"), 11, "\nFriday works."); err != nil {
		t.Error(err)
	}
	soon(t, "the message is there", func() bool { return item(t, h, app, "Message").Lines == "Dear Priya,\nFriday works." })
	// How their own words are set stays, so it is typed, with no line break.
	if err := h.Write(t.Context(), app, item(t, h, app, "Mail"), 11, "\nFriday works."); err != nil {
		t.Error(err)
	}
	title("Mail: Dear <b>Priya</b>, Friday works.")
	// Nor is anything lost that its text does not tell of.
	reply := item(t, h, app, "Reply")
	if err := h.Write(t.Context(), app, reply, utf8.RuneCountInString(reply.Lines), " It does."); err != nil {
		t.Error(err)
	}
	title("Kept: She wrote:")
	soon(t, "it stands at the end", func() bool { return strings.HasSuffix(item(t, h, app, "Reply").Lines, "work? It does.") })
	if err := h.Write(t.Context(), app, item(t, h, app, "Logo"), 0, "Best, Sam"); err != nil {
		t.Error(err)
	}
	title("Kept: Best, Sam")
	if err := h.Press(t.Context(), app, item(t, h, app, "Buy")); err != nil {
		t.Error(err)
	}
	title("bought")

	// They go to another app. A plain box takes its text there too. What has to be
	// typed is not, as Chrome drops it.
	finder, err := exec.CommandContext(t.Context(), "pgrep", "-x", "Finder").Output()
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(finder)))
	goTo(t, h, pid)
	if err := h.Write(t.Context(), app, item(t, h, app, "Message"), 0, "Dear Sam,"); err != nil {
		t.Error(err)
	}
	soon(t, "the message is there", func() bool { return item(t, h, app, "Message").Lines == "Dear Sam," })
	mail := item(t, h, app, "Mail")
	if err := h.Write(t.Context(), app, mail, utf8.RuneCountInString(mail.Lines), " Or Monday."); err == nil || !strings.Contains(err.Error(), "only while it is in front") {
		t.Errorf("it was typed behind the Finder: %v", err)
	}
	if now := item(t, h, app, "Mail").Lines; now != mail.Lines {
		t.Errorf("it holds %q, and held %q", now, mail.Lines)
	}
}

// goTo has an app come to the front, as a person does who goes to it.
func goTo(t *testing.T, h *hands.Hands, pid int) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), "osascript", "-e", fmt.Sprintf(`tell application "System Events" to set frontmost of (first process whose unix id is %d) to true`, pid)).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	soon(t, "it is in front", func() bool {
		app, err := h.Front(t.Context())
		return err == nil && app.PID == pid
	})
}
