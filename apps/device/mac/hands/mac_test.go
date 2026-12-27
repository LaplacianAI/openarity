//go:build darwin

package hands_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
	"github.com/LaplacianAI/openarity/apps/device/mac/hands"
	"github.com/LaplacianAI/openarity/apps/device/mac/testapp/window"
)

func program(items func() []screen.Item) *pretend.Program {
	return &pretend.Program{App: act.App{Name: "Test"}, Draw: func() []screen.Item {
		return append([]screen.Item{{Kind: screen.Window, Name: "A window", Parent: -1, Enabled: true}}, items()...)
	}}
}

func thing(parent int, k screen.Kind, name, holds string) screen.Item {
	return screen.Item{Kind: k, Name: name, Value: holds, Lines: map[bool]string{true: holds}[k.TakesText()], Parent: parent, Enabled: true}
}

// letters are rows of a list, more than a window shows.
func letters(n int) (out []screen.Item) {
	for i := range n {
		out = append(out, thing(0, screen.Row, "", ""), thing(len(out)+1, screen.Text, "", fmt.Sprintf("letter %d", i)))
	}
	return out
}

func rows(t *testing.T, on act.Computer, app act.App) (names []string) {
	t.Helper()
	v, err := on.Read(t.Context(), app)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range v {
		if it.Kind == screen.Row {
			names = append(names, it.Label())
		}
	}
	return names
}

// A mailbox has thousands of letters. Only those that show are read, and the
// others once they are scrolled to.
func TestOfALongListWhatShowsIsRead(t *testing.T) {
	p := program(func() []screen.Item { return letters(3000) })
	on := show(t, p)
	first := rows(t, on, p.App)
	if len(first) < 3 || len(first) > 12 || first[0] != "letter 0" {
		t.Fatalf("read %q, want the few that show", first)
	}
	began := time.Now()
	for range 50 {
		rows(t, on, p.App)
	}
	if took := time.Since(began) / 50; took > 25*time.Millisecond {
		t.Errorf("a reading takes %s, though nearly all of it does not show", took)
	}
	for _, up := range []bool{false, true} {
		if err := on.Scroll(t.Context(), p.App, up); err != nil {
			t.Fatal(err)
		}
		var now []string
		for wait := time.Now(); time.Since(wait) < 2*time.Second; time.Sleep(10 * time.Millisecond) {
			if now = rows(t, on, p.App); slices.Contains(now, "letter 0") == up {
				break
			}
		}
		if slices.Contains(now, "letter 0") != up {
			t.Errorf("scrolled up %v and it shows %q", up, now)
		}
	}
}

// A question is looked after four times a second, and a wait two hundred times.
// Nothing of it may add up.
func TestReadingAThousandTimesLosesNothing(t *testing.T) {
	p := program(func() []screen.Item {
		var out []screen.Item
		for i := range 28 {
			out = append(out, thing(0, screen.Button, fmt.Sprint("button ", i), ""))
		}
		return out
	})
	on := show(t, p)
	reads := func(n int) time.Duration {
		began := time.Now()
		for range n {
			if v, err := on.Read(t.Context(), p.App); err != nil || len(v) < 20 {
				t.Fatalf("%d things, %v", len(v), err)
			}
		}
		return time.Since(began) / time.Duration(n)
	}
	reads(100)
	held, first := window.Held(), reads(100)
	last := reads(1000)
	// Each holds over a hundred pieces.
	if more := window.Held() - held; more > 5000 {
		t.Errorf("%d pieces of memory more are held after a thousand readings", more)
	}
	t.Logf("a reading of 30 things takes %s, and %s in the end", first, last)
	if last > 2*first+time.Millisecond {
		t.Errorf("a reading took %s, and takes %s in the end", first, last)
	}
}

// The pages someone was on and the files they had open stand in the menus. No agent
// is told of them, but the commands beside them are found by their keys.
func TestTheMenusTellNothingOfTheirs(t *testing.T) {
	p := program(func() []screen.Item { return []screen.Item{thing(0, screen.Text, "", "Hello")} })
	name := func(s string) screen.Item {
		return screen.Item{Kind: screen.MenuName, Name: s, Parent: -1, Enabled: true}
	}
	in := func(parent int, s, keys string) screen.Item {
		return screen.Item{Kind: screen.Command, Name: s, Hint: keys, Parent: parent, Enabled: true}
	}
	p.Menus = screen.Menus{
		name("File"), in(0, "New Window", "cmd+n"), in(0, "Open Recent", ""), in(2, "salary.pdf", ""),
		name("History"), in(4, "Back", "cmd+["), in(4, "My bank: balance", ""),
		name("Bookmarks"), in(7, "Add Bookmark…", "cmd+d"), in(7, "The clinic", ""),
		name("Help"), in(10, "Report a problem", "opt+cmd+r"),
		name("Go"), in(12, "Up", "cmd+up"), in(12, "Trash", "cmd+delete"), in(12, "Larger", "cmd+="), in(12, "Stop", "esc"), in(12, "Next", "ctrl+tab"), in(12, "Play", "space"),
	}
	on := show(t, p)
	m, err := on.Menus(t.Context(), p.App)
	if err != nil {
		t.Fatal(err)
	}
	told := m.String()
	for _, s := range []string{"New Window", "Back", "Add Bookmark…", "Trash"} {
		if !strings.Contains(told, s) {
			t.Errorf("%s is missing in:\n%s", s, told)
		}
	}
	for _, s := range []string{"salary", "bank", "clinic", "Report"} {
		if strings.Contains(told, s) {
			t.Errorf("an agent is told of %s:\n%s", s, told)
		}
	}
	for _, it := range p.Menus {
		if it.Hint == "" {
			continue
		}
		k, ok := steps.ParseKeys(it.Hint)
		if got, found := on.Shortcut(t.Context(), p.App, k); !ok || !found || got.Name != it.Name {
			t.Errorf("%s is %q, want %q", it.Hint, got.Name, it.Name)
		}
	}
}

func TestNoPasswordIsWritten(t *testing.T) {
	p := program(func() []screen.Item { return []screen.Item{thing(0, screen.Password, "Password", "")} })
	p.Write = func(_ screen.Item, s string) { t.Errorf("%q was written", s) }
	on := show(t, p)
	v, err := on.Read(t.Context(), p.App)
	if err != nil {
		t.Fatal(err)
	}
	if err := on.Write(t.Context(), p.App, v[v.First(screen.Password)], 0, "x"); err == nil {
		t.Error("it says that it did")
	}
	time.Sleep(50 * time.Millisecond)
}

// Someone says "open Code" or "open mail". An app of just that name comes before one
// that ends in it, wherever each lies.
func TestAnAppIsFoundByItsName(t *testing.T) {
	apps, more := t.TempDir(), t.TempDir()
	for _, p := range []string{
		filepath.Join(apps, "Visual Studio Code.app"), filepath.Join(apps, "Mailspring.app"), filepath.Join(apps, "Proton Mail.app"),
		filepath.Join(apps, "Tools", "Activity Monitor.app"), filepath.Join(apps, "Code.txt"), filepath.Join(more, "Mail.app"),
	} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	defer hands.Places(apps, more, filepath.Join(more, "Mail.app"))()
	h := hands.New()
	for said, want := range map[string]string{
		"Code": "Visual Studio Code", "visual studio code": "Visual Studio Code", "mail": "Mail", "Proton Mail": "Proton Mail",
		"activity monitor": "Activity Monitor", "Monitor": "Activity Monitor", "spring": "", "Studio": "", "": "", "..": "",
	} {
		if got, ok := h.Installed(said); got != want || ok != (want != "") {
			t.Errorf("%q is %q, %v; want %q", said, got, ok, want)
		}
	}
	if err := h.Launch(t.Context(), "Nothing of that name"); err == nil {
		t.Error("an app that is not there was opened")
	}
}

func TestWhatKindOfAppItIs(t *testing.T) {
	if browses, silent := hands.Traits("/Applications/Safari.app"); !browses || silent {
		t.Errorf("Safari opens addresses: %v, and has to be asked: %v", browses, silent)
	}
	if browses, _ := hands.Traits("/System/Applications/Calculator.app"); browses {
		t.Error("the Calculator is taken for a browser")
	}
	for id, want := range map[string]bool{
		"com.apple.Passwords": true, "com.apple.systempreferences": true, "com.apple.keychainaccess": true, "com.1password.1password": true, "com.bitwarden.desktop": true,
		"com.apple.mail": false, "com.apple.Safari": false, "com.example.passwords": false,
	} {
		if hands.Never(id) != want {
			t.Errorf("%s is never touched: %v, want %v", id, !want, want)
		}
	}
	app, err := hands.New().Front(t.Context())
	if err != nil || app.PID == 0 || app.Name == "" {
		t.Errorf("in front is %+v, %v", app, err)
	}
}
