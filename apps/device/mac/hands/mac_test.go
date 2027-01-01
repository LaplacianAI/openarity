//go:build darwin

package hands_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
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
	// The smaller part above it scrolls as well, and is not what they mean.
	mailbox := func(n int) *pretend.Program {
		return program(func() []screen.Item {
			all := []screen.Item{thing(0, screen.Document, "Note", strings.Repeat("A line.\n", 40))}
			for i, it := range letters(n) {
				if i%2 == 1 {
					it.Parent++
				}
				all = append(all, it)
			}
			return all
		})
	}
	fastest := func(on desk, app act.App) time.Duration {
		least := time.Minute
		for range 20 {
			began := time.Now()
			rows(t, on, app)
			least = min(least, time.Since(began))
		}
		return least
	}
	few := mailbox(12)
	small := show(t, few)
	one := fastest(small, few.App)
	small.Close()
	p := mailbox(3000)
	on := show(t, p)
	first := rows(t, on, p.App)
	if len(first) < 3 || len(first) > 12 || first[0] != "letter 0" {
		t.Fatalf("read %q, want the few that show", first)
	}
	if all := fastest(on, p.App); all > 15*one { // three times as long, and fifty when each is asked for
		t.Errorf("a reading takes %s, and %s of a short list", all, one)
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
	if is, err := on.Scrolls(t.Context(), p.App); !is || err != nil {
		t.Errorf("a list scrolls: %v (%v)", is, err)
	}
	still := program(func() []screen.Item { return []screen.Item{thing(0, screen.Button, "Send", "")} })
	if is, err := show(t, still).Scrolls(t.Context(), still.App); is || err != nil {
		t.Errorf("nothing scrolls in this one, and it says %v (%v)", is, err)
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
	reads := func(n int) (fastest time.Duration) { // the others say how busy this Mac is
		fastest = time.Minute
		for range n {
			began := time.Now()
			if v, err := on.Read(t.Context(), p.App); err != nil || len(v) < 20 {
				t.Fatalf("%d things, %v", len(v), err)
			}
			fastest = min(fastest, time.Since(began))
		}
		return fastest
	}
	reads(100)
	held, first := window.Held(), reads(100)
	reads(900)
	last := reads(100)
	// Each holds over a hundred pieces.
	if more := window.Held() - held; more > 5000 {
		t.Errorf("%d pieces of memory more are held after a thousand readings", more)
	}
	t.Logf("a reading of 30 things takes %s, and %s in the end", first, last)
	if last > 3*first+time.Millisecond { // what adds up over so many takes far longer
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
		if got, found, err := on.Shortcut(t.Context(), p.App, k); !ok || !found || got.Name != it.Name || err != nil {
			t.Errorf("%s is %q (%v), want %q", it.Hint, got.Name, err, it.Name)
		}
	}
}

// macOS fills a list of files as someone reads it, with an icon for each. That took one
// Mac for ever, and it is the person's own. So it is not opened for any keys either.
func TestNoListOfTheirFilesIsOpened(t *testing.T) {
	p := program(func() []screen.Item { return []screen.Item{thing(0, screen.Text, "", "Hello")} })
	p.Menus = screen.Menus{
		{Kind: screen.MenuName, Name: "File", Parent: -1, Enabled: true},
		{Kind: screen.Command, Name: "Open Recent", Parent: 0, Enabled: true},
		{Kind: screen.Command, Name: "salary.pdf", Parent: 1, Enabled: true},
		{Kind: screen.Command, Name: "Quit", Hint: "cmd+q", Parent: 0, Enabled: true},
	}
	on := show(t, p)
	commands, deep := 0, 0 // of the Apple menu, which is there a moment after the rest
	soon(t, "the Apple menu is there", func() bool {
		m, err := on.Every(t.Context(), p.App)
		if err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(m, func(it screen.Item) bool { return it.Name == "salary.pdf" }) {
			t.Fatal("the files they had open are read")
		}
		for _, it := range m {
			above, top := 0, it
			for top.Parent > 0 { // the bar itself is the first
				above, top = above+1, m[top.Parent]
			}
			if top.Name == "Apple" {
				commands, deep = commands+1, max(deep, above)
			}
		}
		return commands > 5
	})
	if deep > 2 {
		t.Errorf("the lists of the Apple menu are read, %d deep", deep)
	}
}

// Also not in a box that only became one since it was read, as pages do that hide what
// they showed.
func TestNoPasswordIsWritten(t *testing.T) {
	hint := ""
	p := program(func() []screen.Item {
		code := thing(0, screen.Field, "Code", "")
		code.Hint = hint
		return []screen.Item{thing(0, screen.Password, "Password", ""), code}
	})
	p.Write = func(_ screen.Item, s string) { t.Errorf("%q was written", s) }
	p.Return = func(it screen.Item, _ steps.Keys) { t.Errorf("return was pressed in %s", it.Label()) }
	on := show(t, p)
	v, err := on.Read(t.Context(), p.App)
	if err != nil {
		t.Fatal(err)
	}
	if err := on.Write(t.Context(), p.App, v[v.First(screen.Password)], 0, "x"); err == nil {
		t.Error("it says that it did")
	}
	code := v[v.First(screen.Field)]
	on.Change(func() { hint = "secret" })
	if err := on.Write(t.Context(), p.App, code, 0, "x"); err == nil {
		t.Error("it says that it wrote in what is a password box by now")
	}
	if err := on.KeysIn(t.Context(), p.App, steps.Keys{Key: "return"}, code, nil); err == nil {
		t.Error("it says that it pressed return in what is a password box by now")
	}
	time.Sleep(50 * time.Millisecond)
}

// The app ends while it still looks where the person is.
func TestClosingWaitsForNobody(t *testing.T) {
	h := hands.New()
	var all sync.WaitGroup
	for range 4 {
		all.Go(func() {
			for range 100 {
				_, _ = h.Front(t.Context())
			}
		})
	}
	over := make(chan struct{})
	go func() {
		defer close(over)
		for range 100 {
			h.Close()
		}
		all.Wait()
	}()
	select {
	case <-over:
	case <-time.After(10 * time.Second):
		t.Error("closing waits for ever")
	}
}

func TestOnlyWebAddressesAreOpened(t *testing.T) {
	on := hands.New()
	for _, address := range []string{"file:///etc/hosts", "x-apple.systempreferences:com.apple.preference.security", "ssh://example.com", "example.com", ""} {
		if err := on.Browse(t.Context(), address, act.App{}); err == nil {
			t.Errorf("%q was opened", address)
		}
	}
	if err := on.Keys(t.Context(), act.App{Name: "Gone"}, steps.Keys{Key: "tab"}); err == nil {
		t.Error("keys for an app that is not there went somewhere")
	}
}

// The apps that are open are known by the names that people have for them, and nothing comes to the front for it.
func TestOpenAppsAreKnown(t *testing.T) {
	h := hands.New()
	front, _ := h.Front(t.Context())
	all, err := h.Running(t.Context())
	if err != nil || len(all) == 0 {
		t.Fatalf("open are %v, %v", all, err)
	}
	for _, app := range all {
		if app.PID == 0 || app.Name == "" {
			t.Errorf("one is %+v", app)
		}
	}
	if front.PID != 0 && !slices.Contains(all, front) {
		t.Errorf("%+v is in front, and not among the open ones", front)
	}
}

// All that can be opened is found: in the usual folders, one folder further down, and
// wherever else macOS's search knows of one. Of two with one name it is the first.
func TestAllInstalledAppsAreFound(t *testing.T) {
	apps, more := t.TempDir(), t.TempDir()
	for _, p := range []string{
		filepath.Join(apps, "Blender.app"), filepath.Join(apps, "Adobe Photoshop 2026", "Adobe Photoshop 2026.app"), filepath.Join(apps, "Notes.txt"), filepath.Join(apps, "Unity Hub.app"),
		filepath.Join(more, "Mail.app"), filepath.Join(more, "Unity", "Hub", "Editor", "6000.1", "Unity.app"), filepath.Join(more, "Blender.app"), filepath.Join(more, "Photoshop.app"), filepath.Join(more, "Adobe Photoshop 2099.app"),
		filepath.Join(more, "own", "Blender.app"),
	} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	defer hands.Places([]string{apps, filepath.Join(more, "own"), filepath.Join(more, "Mail.app")}, []string{filepath.Join(more, "Unity", "Hub", "Editor", "6000.1", "Unity.app"), filepath.Join(more, "Blender.app"), filepath.Join(more, "Photoshop.app"), filepath.Join(more, "Adobe Photoshop 2099.app")})()
	h := hands.New()
	if got, err := h.Apps(t.Context()); err != nil || !slices.Equal(got, []string{"Blender", "Unity Hub", "Adobe Photoshop 2026", "Mail", "Unity"}) {
		t.Errorf("%q (%v)", got, err) // the Photoshop that lies somewhere is not the one they mean
	}
	if _, err := h.Launch(t.Context(), "Nothing of that name"); err == nil {
		t.Error("an app that is not there was opened")
	}
}

// Of what macOS's search finds, many are parts of another app or kept by one for itself.
func TestAPartOfAnAppIsNone(t *testing.T) {
	for path, want := range map[string]bool{
		"/Applications/Blender.app": false, "/Users/sam/Downloads/Blender.app": false, "/Applications/Unity/Hub/Editor/6000.1/Unity.app": false, "/Volumes/Work/Tools/OBS.app": false,
		"/Applications/Slack.app/Contents/Frameworks/Slack Helper.app": true, "/Users/sam/Library/Application Support/zoom.us/Plugins/ZoomClips.app": true,
		"/Users/sam/code/site/node_modules/electron/dist/Electron.app": true, "/Users/sam/.Trash/Old.app": true, "/System/Library/CoreServices/Dock.app": true,
	} {
		if got := hands.Inner(path); got != want {
			t.Errorf("%s is a part of another: %v, want %v", path, got, want)
		}
	}
}

// What is off limits is not even opened, whoever wants it.
func TestWhatIsOffLimitsIsNotOpened(t *testing.T) {
	h := hands.New()
	for _, name := range []string{"Passwords", "System Settings"} {
		path := "/System/Applications/" + name + ".app"
		undo := hands.Places([]string{path}, nil)
		all, err := h.Apps(t.Context())
		if err != nil || len(all) != 1 {
			t.Fatalf("%q (%v)", all, err)
		}
		if app, err := h.Launch(t.Context(), all[0]); err != nil || app.Kind != act.Locked || app.PID != 0 {
			t.Errorf("%s: %+v (%v), want it left alone", name, app, err)
		}
		undo()
	}
}

func TestWhatKindOfAppItIs(t *testing.T) {
	if browses, silent := hands.Traits("/Applications/Safari.app"); !browses || silent {
		t.Errorf("Safari opens addresses: %v, and has to be asked: %v", browses, silent)
	}
	if browses, _ := hands.Traits("/System/Applications/Calculator.app"); browses {
		t.Error("the Calculator is taken for a browser")
	}
	for id, want := range map[string]act.AppKind{
		"com.apple.Passwords": act.Locked, "com.apple.systempreferences": act.Locked, "com.apple.keychainaccess": act.Locked, "com.1password.1password": act.Locked,
		"io.github.laplacianai.openarity": act.Locked, "io.github.laplacianai.openarity.other": act.Plain,
		"com.bitwarden.desktop": act.Locked, "com.apple.mail": act.Plain, "org.example.com.apple.passwords": act.Plain, "com.apple.finder": act.Files, "": act.Plain,
	} {
		if got := hands.Kind(id, ""); got != want {
			t.Errorf("%s is %d, want %d", id, got, want)
		}
	}
	if got := hands.Kind("com.apple.Safari", "/Applications/Safari.app"); got != act.Browser {
		t.Errorf("Safari is %d", got)
	}
	for pid, want := range map[int]act.AppKind{os.Getpid(): act.Locked, os.Getppid(): act.Locked, 0: act.Plain} {
		if got := hands.Front(pid, "org.example.blorp"); got != want {
			t.Errorf("an app with the number %d is %d, want %d", pid, got, want)
		}
	}
	for id, want := range map[string]bool{
		"com.apple.UserNotificationCenter": true, "com.apple.SecurityAgent": false, "com.apple.LocalAuthentication.UIAgent": false, "com.apple.loginwindow": false, "com.example.launcher": false, "": false,
	} {
		if hands.Passes(id) != want {
			t.Errorf("%q in front is passed over: %v", id, !want)
		}
	}
	app, err := hands.New().Front(t.Context())
	if err != nil || app.PID == 0 || app.Name == "" {
		t.Errorf("in front is %+v, %v", app, err)
	}
}

// What lies below the end of the window is not there for a person either.
func TestWhatLiesOutsideTheWindowIsLeftOut(t *testing.T) {
	p := program(func() []screen.Item {
		hidden := thing(0, screen.Button, "Send all", "")
		hidden.Hint = "bare, hidden"
		out := []screen.Item{hidden}
		for i := range 60 {
			out = append(out, thing(0, screen.Checkbox, fmt.Sprint("box ", i), ""))
		}
		return out
	})
	on := show(t, p)
	v, err := on.Read(t.Context(), p.App)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(v) - 1; n < 20 || n > 30 || v[1].Label() != "box 0" {
		t.Errorf("read %d of 60 boxes, from %q on; want those of the window", n, v[1].Label())
	}
}

func TestAThingThatIsGoneIsNotPressed(t *testing.T) {
	there := true
	p := program(func() []screen.Item {
		if !there {
			return []screen.Item{thing(0, screen.Text, "", "Sent")}
		}
		return []screen.Item{thing(0, screen.Button, "Send", ""), thing(0, screen.Field, "To", ""), thing(0, screen.Row, "", ""), thing(3, screen.Text, "", "Dana Kim")}
	})
	on := show(t, p)
	v, err := on.Read(t.Context(), p.App)
	if err != nil {
		t.Fatal(err)
	}
	on.Change(func() { there = false })
	time.Sleep(50 * time.Millisecond)
	for _, it := range v {
		if !it.Kind.Usable() {
			continue
		}
		if err := on.Press(t.Context(), p.App, it); err == nil {
			t.Errorf("%s %q was pressed, and is gone", it.Kind, it.Label())
		}
	}
}

func TestATextIsWrittenOnlyWhereItIsMeant(t *testing.T) {
	holds, wrote := map[string]string{"Message": "Dear Priya, Monday␀works", "To:": "Priya Nair, dana@x.io", "Subject": "Friday"}, 0
	p := program(func() []screen.Item {
		return []screen.Item{thing(0, screen.Document, "Message", holds["Message"]), thing(0, screen.Field, "To:", holds["To:"]), thing(0, screen.Field, "Subject", holds["Subject"])}
	})
	p.Write = func(it screen.Item, s string) { wrote++; holds[it.Label()] = s }
	on := show(t, p)
	v, err := on.Read(t.Context(), p.App)
	if err != nil {
		t.Fatal(err)
	}
	box := func(name string) screen.Item {
		all, _ := v.Named(name, true)
		if len(all) != 1 {
			t.Fatalf("%d boxes go by %s", len(all), name)
		}
		return all[0]
	}
	if got := box("Message").Lines; got != "Dear Priya, Monday works" {
		t.Errorf("a sign that shows nothing cuts the text: %q", got)
	}
	if err := on.Write(t.Context(), p.App, box("Subject"), 0, "Friday"); err != nil {
		t.Error(err)
	}
	on.Change(func() {
		if wrote != 0 {
			t.Errorf("what it held was written %d times", wrote)
		}
	})
	if err := on.Write(t.Context(), p.App, box("To:"), len("Priya"), " Kim"); err == nil { // a name is one thing there
		t.Error("it is said to be written in the middle of a name")
	}
	if err := on.Write(t.Context(), p.App, box("To:"), len("Priya Nair, dana@x.io"), " sam@x.io"); err != nil {
		t.Error(err)
	}
	time.Sleep(100 * time.Millisecond)
	on.Change(func() {
		if strings.ReplaceAll(holds["To:"], " ", "") != "PriyaNair,dana@x.io,sam@x.io" {
			t.Errorf("one more gets it, and it goes to %q", holds["To:"])
		}
	})
	on.Change(func() { holds["Message"] = "Dear Dana" }) // whose words are fewer than those that were to stay
	if err := on.Write(t.Context(), p.App, box("Message"), 12, "Friday"); !errors.Is(err, act.ErrChanged) {
		t.Errorf("%v, want it left alone", err)
	}
	on.Change(func() {
		if holds["Message"] != "Dear Dana" {
			t.Errorf("it holds %q", holds["Message"])
		}
	})
}

func TestThereIsNothingToGoBackTo(t *testing.T) {
	p := program(func() []screen.Item { return []screen.Item{thing(0, screen.Text, "", "Page one")} })
	p.Menus = screen.Menus{{Kind: screen.MenuName, Name: "Go", Parent: -1, Enabled: true}, {Kind: screen.Command, Name: "Back", Hint: "cmd+["}}
	p.Press = func(it screen.Item) { t.Errorf("%s was pressed", it.Name) }
	on := show(t, p)
	if err := on.Back(t.Context(), p.App); err == nil {
		t.Error("it says that it went")
	}
	time.Sleep(50 * time.Millisecond)
}

func TestAReadingThatIsCutShortIsNone(t *testing.T) {
	if hands.CutShort() == nil {
		t.Error("nobody knows what is missing from it, and it is gone by")
	}
}
