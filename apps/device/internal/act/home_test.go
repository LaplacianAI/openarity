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
