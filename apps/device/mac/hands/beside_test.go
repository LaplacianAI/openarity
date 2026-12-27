//go:build darwin

package hands_test

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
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
		return []screen.Item{
			page, thing(1, screen.Heading, "", "Two are left"), thing(1, screen.Text, "", "They cost 4 each."), thing(1, screen.Button, "Buy", ""), link,
			thing(1, screen.Field, "Name", holds["Name"]), thing(1, screen.Password, "Password", ""), thing(1, screen.Document, "Message", holds["Message"]),
			thing(1, screen.Document, "Note", holds["Note"]), mail,
		}
	})
	p.Press = func(it screen.Item) { note("press " + it.Label()) }
	p.Return = func(it screen.Item, _ steps.Keys) { note("return in " + it.Label()) }
	p.Write = func(it screen.Item, s string) { holds[it.Label()] = s }
	on := show(t, p)

	buy := item(t, on, p.App, "Buy")
	v, err := on.Read(t.Context(), p.App)
	if err != nil {
		t.Fatal(err)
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
	for name, w := range map[string]struct {
		keep      int
		put, want string
	}{
		"Name": {0, "Sam", "Sam"}, "Message": {11, "\nFriday works.", "Dear Priya,\nFriday works."},
		"Note": {9, "the friday after. ok", "It is on the friday after. ok"}, // and not The Friday, as Monday had a capital
		"Mail": {15, "\nFriday works.", styled + "<div>Friday works.</div>"},
	} {
		if err := on.Write(t.Context(), p.App, item(t, on, p.App, name), w.keep, w.put); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		soon(t, name+" holds "+w.want, func() (ok bool) {
			on.Change(func() { ok = holds[name] == w.want })
			return ok
		})
	}
	name := item(t, on, p.App, "Name")
	if err := on.KeysIn(t.Context(), p.App, steps.Keys{Key: "return"}, name, []screen.Item{name}); err != nil {
		t.Error(err)
	}
	want := []string{"press Buy", "press Read more", "return in Name"}
	soon(t, "all three", func() bool { mu.Lock(); defer mu.Unlock(); return len(did) >= len(want) })
	if mu.Lock(); !slices.Equal(did, want) {
		t.Errorf("did %q, want %q", did, want)
	}
	mu.Unlock()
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

// Some apps draw what they show themselves, and it offers nothing by its name. It is
// clicked where it stands, and typed in. The pointer is the person's, and goes back.
func TestWhatOffersNothingIsClickedAndTyped(t *testing.T) {
	besides(t)
	var pressed, returns int
	holds := "$ "
	p := program(func() []screen.Item {
		button, box := thing(0, screen.Button, "Draw", ""), thing(0, screen.Document, "Terminal", holds)
		button.Hint, box.Hint = "bare", "bare"
		return []screen.Item{button, box}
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
	if err := on.Write(t.Context(), p.App, item(t, on, p.App, "Terminal"), 2, "echo “hi” 🎉\nrm -rf x"); err != nil {
		t.Fatal(err)
	}
	soon(t, "it is typed", func() (ok bool) { on.Change(func() { ok = holds == "$ echo “hi” 🎉 rm -rf x" }); return ok })
	time.Sleep(100 * time.Millisecond)
	on.Change(func() {
		if holds != "$ echo “hi” 🎉 rm -rf x" || returns != 0 {
			t.Errorf("it holds %q, and return was pressed %d times", holds, returns)
		}
	})
}

func TestAnAppThatHangs(t *testing.T) {
	besides(t)
	p := program(func() []screen.Item { return []screen.Item{thing(0, screen.Button, "Send", "")} })
	on := show(t, p)
	it := item(t, on, p.App, "Send")
	on.Hang(5 * time.Second)
	began := time.Now()
	if _, err := on.Read(t.Context(), p.App); err == nil {
		t.Error("it was read while it hangs")
	}
	if took := time.Since(began); took > 4*time.Second {
		t.Errorf("that was known after %s", took)
	}
	if err := on.PressHolding(t.Context(), p.App, it, []screen.Item{it}); err == nil {
		t.Error("it was pressed while nobody knows what it holds")
	}
	time.Sleep(5*time.Second - time.Since(began))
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
	name, ok := on.Installed("calculator")
	if !ok {
		t.Fatal("there is no Calculator")
	}
	if err := on.Launch(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	soon(t, "the Calculator is in front", front(func(a act.App) bool { return a.Name == "Calculator" && a.Kind == act.Plain }))
	if err := on.Browse(t.Context(), "https://example.com/", act.App{}); err != nil {
		t.Fatal(err)
	}
	soon(t, "the browser is in front", front(func(a act.App) bool { return a.Kind == act.Browser }))
	if err := on.Launch(t.Context(), "Finder"); err != nil {
		t.Fatal(err)
	}
	soon(t, "the Finder is in front", front(func(a act.App) bool { return a.Kind == act.Files }))
}
