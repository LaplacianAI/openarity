package act

import (
	"context"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// Home is a place that they were at: an App, and where that is a browser the Address of a site
// too, which its pages are Called by. With an address alone it is in the browser they use.
type Home struct {
	App     string `json:"app,omitempty"`
	Address string `json:"address,omitempty"`
	Called  string `json:"called,omitempty"`
}

const (
	// tabIn is how long a tab that was pressed may take to show its page. Then the site is opened anew.
	tabIn = time.Second
	// pageIn is how long a page that was opened is waited for: whoever goes on there sees more of it.
	pageIn = 1500 * time.Millisecond
)

// GoesHome brings one to the front, or opens it, and the work goes on there. Nobody is asked: it is
// theirs, and only opens. Which tabs there are is looked at only where agents may use the browser.
func (w *Worker) GoesHome(ctx context.Context, h Home) error {
	if h.App != "" {
		if err := w.brings(ctx, h.App); err != nil || h.Address == "" {
			return err
		}
	} else if front, err := w.on.Front(ctx); err == nil {
		w.app = front
	}
	u, err := asAddress(h.Address)
	if err != nil {
		return err
	}
	host := site(u.Hostname())
	if w.app.Kind == Browser && u.RawQuery == "" && w.who.Uses(w.app) && w.toTab(ctx, host, h.Called) {
		w.did("Opened " + host)
		return nil
	}
	if err := w.still(ctx); err != nil {
		return err
	}
	before := ""
	if w.app.Kind == Browser && w.who.Uses(w.app) {
		before = w.page(ctx).Address
	}
	if err := w.on.Browse(ctx, u.String(), w.app); err != nil {
		return err
	}
	if err := w.goTo(ctx, func(a App) bool { return a.Kind == Browser }, "the browser"); err != nil {
		return err
	}
	w.did("Opened " + host)
	if w.who.Uses(w.app) {
		soon, done := context.WithTimeout(ctx, pageIn)
		defer done()
		_, _ = w.lands(soon, host, before) // it is open either way
	}
	return nil
}

// brings has an app come to the front, if it is not there.
func (w *Worker) brings(ctx context.Context, name string) error {
	if untouchable(App{Name: name}) {
		return errNever(name)
	}
	if front, err := w.on.Front(ctx); err == nil && front.Name == name {
		w.app = front
		return nil
	}
	if err := w.still(ctx); err != nil {
		return err
	}
	app, err := w.on.Launch(ctx, name)
	if err != nil {
		return err
	}
	if untouchable(app) {
		return errNever(name)
	}
	if err := w.goTo(ctx, func(a App) bool { return a.PID == app.PID || words.Calls(name, a.Name) >= words.Ending }, name); err != nil {
		return err
	}
	w.did("Opened " + name)
	return nil
}

// toTab is whether a site is on show in the browser, after its tab was brought to the front if it
// has one. What is on a page itself is no tab, whatever it is called.
func (w *Worker) toTab(ctx context.Context, host, called string) bool {
	if w.atSite(ctx, host) {
		return true
	}
	v, err := w.look(ctx)
	if err != nil || called == "" {
		return false
	}
	at := -1
	for i, t := range v {
		if t.Kind == screen.Choice && t.Enabled && v.Part(i) < 0 && slices.Contains(words.Of(t.Label()), lastOf(called)) && strings.Contains(words.Fold(t.Label()), words.Fold(called)) {
			at = i // the last one: a page that speaks of a site has that before it in its title
		}
	}
	if at < 0 || w.still(ctx) != nil || w.on.Press(ctx, w.app, v[at]) != nil {
		return false
	}
	for began := time.Now(); time.Since(began) < tabIn; {
		if pause(ctx, 8*lookEvery) != nil {
			return false
		}
		if w.atSite(ctx, host) {
			return true
		}
	}
	return false
}

// lastOf is the last word of a name: "calendar" of "Google Calendar".
func lastOf(called string) string {
	all := words.Of(called)
	if len(all) == 0 {
		return ""
	}
	return all[len(all)-1]
}

// atSite is whether a page of a site is on show.
func (w *Worker) atSite(ctx context.Context, host string) bool {
	u, err := url.Parse(w.page(ctx).Address)
	return err == nil && site(u.Hostname()) == host
}

// pageCalled is what the pages of a site go by, as the last part of a title has it: "Inbox (3) |
// Acme" in the browser Chrome is Acme. Where a title has no such part it is the site itself.
func (w *Worker) pageCalled(ctx context.Context, host string) string {
	v, err := w.look(ctx)
	if err != nil {
		return host
	}
	title, _, _ := strings.Cut(v.Title(), " - "+w.app.Name)
	parts := titleParts.Split(title, -1)
	if len(parts) < 2 {
		return host
	}
	if last := strings.TrimSpace(parts[len(parts)-1]); last != "" && len(last) <= calledMost && !strings.Contains(last, "@") {
		return last
	}
	return host
}

// titleParts stands between the parts of a title.
var titleParts = regexp.MustCompile(`\s+[-–—|·•]\s+`)

// calledMost is how long the name of a site is, at most.
const calledMost = 40

// doesPath is a part of an address that does something as it is opened, or lets somebody in.
var doesPath = regexp.MustCompile(`(?i)(?:log|sign)[-_]?(?:in|out|off|up)|reset|token|auth|invit|join|verif|confirm|cancel|revoke|unsubscribe|delete|remove|activat|accept|approve|magic|callback|share|passw|recover|unlock`)

// Kept is what of an address is kept to open again, that was opened for something they said: its
// path where that is made of their own words, as "/board" is for "show me the board", and else the
// site alone. Whatever else stands in one may be a key to it.
func Kept(address, said string) string {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return ""
	}
	kept := url.URL{Scheme: u.Scheme, Host: u.Host}
	var theirs []string
	for _, w := range strings.Fields(said) {
		if !strings.ContainsAny(strings.Trim(w, ".,;:!?"), "./") { // an address that they said is none of their words
			theirs = append(theirs, w)
		}
	}
	have := words.Stems(strings.Join(theirs, " "))
	parts := strings.FieldsFunc(u.Path, func(r rune) bool { return r == '/' || r == '-' || r == '_' })
	if len(parts) > 0 && !doesPath.MatchString(u.Path) && !slices.ContainsFunc(parts, func(p string) bool { return !have[words.Stem(strings.ToLower(p))] }) {
		kept.Path = u.Path
	}
	return kept.String()
}

// Site is the name of the site that a place is on, or none.
func (h Home) Site() string {
	u, err := url.Parse(h.Address)
	if err != nil {
		return ""
	}
	return site(u.Hostname())
}
