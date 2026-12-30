package act_test

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// Their mail comes to the front as they want it open: the tab that is there, and else a new one.
// Nobody is asked, and a browser that agents may not use is not read for that.
func TestAHomeComesToTheFront(t *testing.T) {
	t.Parallel()
	gmail := act.Home{App: "Chrome", Address: "https://mail.google.com", Called: "Gmail"}
	tab := func(name string) screen.Item { return screen.Item{Kind: screen.Choice, Name: name, Enabled: true} }
	const news, browse, press = "https://news.example/", "browse https://mail.google.com", `Chrome: press "Inbox (3) - sam@example.com - Gmail"`
	for name, c := range map[string]struct {
		home  act.Home
		tabs  []screen.Item
		at    string // the page that the browser has
		front string
		off   bool // agents may not use the browser
		stuck bool // a tab that is pressed shows nothing
		did   []string
		told  []string
		reads bool
	}{
		"its tab is open": {
			home: gmail, tabs: []screen.Item{tab("News"), tab("Inbox (3) - sam@example.com - Gmail")}, at: news,
			did: []string{"launch Chrome", press}, told: []string{"Opened Chrome", "Opened mail.google.com"}, reads: true,
		},
		"it is on show": {home: gmail, at: "https://mail.google.com/mail/u/0/#inbox", front: "Chrome", told: []string{"Opened mail.google.com"}, reads: true},
		"it has no tab": {
			home: gmail, tabs: []screen.Item{tab("News"), tab("Outlook tips")}, at: news, front: "Chrome",
			did: []string{browse}, told: []string{"Opened mail.google.com"}, reads: true,
		},
		"its tab does nothing": {
			home: gmail, tabs: []screen.Item{tab("Inbox (3) - sam@example.com - Gmail")}, at: news, front: "Chrome", stuck: true,
			did: []string{press, browse}, told: []string{"Opened mail.google.com"}, reads: true,
		},
		"a page has a choice of that name": {
			home: gmail, tabs: []screen.Item{{Kind: screen.Page, Name: "News"}, {Kind: screen.Choice, Name: "I use Gmail", Enabled: true, Parent: 1}}, at: news, front: "Chrome",
			did: []string{browse}, told: []string{"Opened mail.google.com"}, reads: true,
		},
		"agents may not use the browser": {
			home: gmail, tabs: []screen.Item{tab("Inbox (3) - sam@example.com - Gmail")}, at: news, off: true,
			did: []string{"launch Chrome", browse}, told: []string{"Opened Chrome", "Opened mail.google.com"},
		},
		"it is an app":        {home: act.Home{App: "Mail"}, front: "Chrome", did: []string{"launch Mail"}, told: []string{"Opened Mail"}},
		"that is in front":    {home: act.Home{App: "Mail"}},
		"it has no app named": {home: act.Home{Address: "https://www.google.com/search?q=red+shoes"}, did: []string{"browse https://www.google.com/search?q=red+shoes"}, told: []string{"Opened google.com"}, reads: true},
	} {
		synctest.Test(t, func(t *testing.T) {
			page := act.Page{Address: c.at, Loaded: true}
			browser := window(act.App{Name: "Chrome", Kind: act.Browser}, "Tab", func() []screen.Item {
				if len(c.tabs) > 0 && c.tabs[0].Kind == screen.Page {
					return c.tabs
				}
				return append(slices.Clone(c.tabs), item(0, screen.Page, page.Address))
			})
			browser.Page = func() act.Page { return page }
			browser.Go = func(address string) { page.Address = address }
			browser.Press = func(it screen.Item) {
				if !c.stuck && strings.Contains(it.Name, "Gmail") {
					page.Address = "https://mail.google.com/mail/u/0/#inbox"
				}
			}
			mail := inbox()
			on := pretend.New(&mail.Program, browser)
			if c.front == "Chrome" {
				on.Switch(browser)
			}
			who := &person{}
			if c.off {
				who.off("Chrome")
			}
			w := act.New(on, who, nil, mail.App, "Check my mail")
			began := time.Now()
			if err := w.GoesHome(t.Context(), c.home); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			equal(t, name, on.Did(), c.did)
			equal(t, name+": they are told", who.did, c.told)
			if want := map[bool]string{true: "Mail", false: "Chrome"}[c.home.App == "Mail"]; w.App().Name != want || len(who.asked) != 0 {
				t.Errorf("%s: the work is in %s, want %s, and they are asked %q", name, w.App().Name, want, who.asked)
			}
			if got := on.Reads("Chrome") > 0; got != c.reads {
				t.Errorf("%s: the browser was read: %v", name, got)
			}
			if c.off && len(who.may) != 0 {
				t.Errorf("%s: they are asked to let %q be used", name, who.may)
			}
			if took := time.Since(began); took > 3*time.Second {
				t.Errorf("%s: it took %s", name, took)
			}
		})
	}
}

// What is never touched is no home, nor is what is no web address, and an app that is gone is an error.
func TestAHomeThatIsNone(t *testing.T) {
	t.Parallel()
	for _, h := range []act.Home{{App: "1Password"}, {App: "Gone"}, {Address: "ftp://files.example"}, {}} {
		mail := inbox()
		on, who := pretend.New(&mail.Program, window(act.App{Name: "1Password"}, "Logins", func() []screen.Item { return nil })), &person{}
		if err := act.New(on, who, nil, mail.App, "").GoesHome(t.Context(), h); err == nil || len(on.Did()) != 0 || len(who.did) != 0 {
			t.Errorf("%+v: %v, and did %q, %q", h, err, on.Did(), who.did)
		}
	}
}

// notes is a person who is told what was done, and which place that opened.
type notes struct {
	*person
	w     **act.Worker
	opens *[]act.Home
}

func (n notes) Did(what string) {
	n.person.Did(what)
	*n.opens = append(*n.opens, (*n.w).Opened())
}

// Each step tells which place it opened, so that this can be found again: an app, or a site by what
// its pages go by. A search is no place, nor is a browser of which nothing is wanted yet.
func TestWhichPlaceAStepOpened(t *testing.T) {
	t.Parallel()
	const at = "https://quux.example/board"
	for name, c := range map[string]struct {
		step, title string
		want        act.Home
	}{
		"an app":                       {`open "Mail"`, "", act.Home{App: "Mail"}},
		"a browser":                    {`open "Chrome"`, "Start", act.Home{}},
		"a site":                       {`web "` + at + `"`, "Board (3) | Quux - Chrome - Sam", act.Home{App: "Chrome", Address: at, Called: "Quux"}},
		"one with a dash in a word":    {`web "` + at + `"`, "My to-do list", act.Home{App: "Chrome", Address: at, Called: "quux.example"}},
		"one whose title has a person": {`web "` + at + `"`, "Board – sam@example.com", act.Home{App: "Chrome", Address: at, Called: "quux.example"}},
		"one with more in its address": {`web "` + at + `/x7Kq"`, "Board | Quux", act.Home{App: "Chrome", Address: "https://quux.example", Called: "Quux"}},
		"a search":                     {`web "` + at + `?q=shoes"`, "Shoes - Quux", act.Home{}},
	} {
		synctest.Test(t, func(t *testing.T) {
			shown := act.Page{Address: "https://news.example/", Loaded: true}
			browser := window(act.App{Name: "Chrome", Kind: act.Browser}, c.title, func() []screen.Item { return []screen.Item{item(0, screen.Page, shown.Address)} })
			browser.Page = func() act.Page { return shown }
			browser.Go = func(address string) { shown.Address = address }
			mail := inbox()
			var w *act.Worker
			var opens []act.Home
			desk := window(act.App{Name: "Desk"}, "Desk", func() []screen.Item { return nil })
			w = act.New(pretend.New(desk, &mail.Program, browser), notes{&person{}, &w, &opens}, nil, desk.App, "open Mail and Chrome, and quux.example/board, and the board with shoes")
			lines := make(chan string, 1)
			lines <- c.step
			close(lines)
			w.Run(t.Context(), screen.List{}, lines, nil)
			if len(opens) == 0 || opens[0] != c.want || w.Opened() != (act.Home{}) {
				t.Errorf("%s: it opened %+v, want %+v, and later %+v", name, opens, c.want, w.Opened())
			}
		})
	}
}

// What stands in an address may let somebody in, or do something. Only what they said themselves is
// kept of it.
func TestWhatIsKeptOfAnAddress(t *testing.T) {
	t.Parallel()
	const said = "Show me the board, my files and the password at quux.example/reset/qwerty, please"
	for address, want := range map[string]string{
		"https://quux.example/board": "https://quux.example/board", "https://quux.example/Board/": "https://quux.example/Board/", "http://quux.example:8080/my-files": "http://quux.example:8080/my-files",
		"https://quux.example/board#access_token=abc": "https://quux.example/board", "https://quux.example/board?key=1": "https://quux.example/board",
		"https://quux.example": "https://quux.example", "https://quux.example/": "https://quux.example", "https://mail.quux.example/mail/u/0/#inbox": "https://mail.quux.example",
		"https://quux.example/s/qWeRtYuIoP": "https://quux.example", "https://quux.example/abc-defg-hij": "https://quux.example", "https://quux.example/board/AbCdEf": "https://quux.example",
		"https://quux.example/reset/qwerty": "https://quux.example", "https://quux.example/qwerty": "https://quux.example", "https://quux.example/password": "https://quux.example", "nonsense": "", "%": "",
	} {
		if got := act.Kept(address, said); got != want {
			t.Errorf("of %q is kept %q, want %q", address, got, want)
		}
	}
}
