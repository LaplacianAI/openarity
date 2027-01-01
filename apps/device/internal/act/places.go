package act

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// meant is the installed app that an agent wants opened, by whatever it calls it, or none.
// What is in the window by just that name comes before an app that is only called like it.
func (w *Worker) meant(ctx context.Context, called string) (string, error) {
	all, err := w.on.Apps(ctx)
	if err != nil {
		return "", err
	}
	name, several := words.Meant(all, called)
	if name != "" && words.Calls(name, called) >= words.Ending {
		return name, nil
	}
	if (name != "" || len(several) > 0) && w.may[w.app.Name] {
		if v, err := w.read(ctx); err == nil {
			if _, there, _ := w.goesBy(v, called, false); there {
				return "", nil
			}
		}
	}
	if len(several) > 0 {
		few := several[:min(len(several), severalMost)]
		return "", fmt.Errorf("several apps are called like %s: %s. Say which", quote(called), strings.Join(few, ", "))
	}
	return name, nil
}

// AppOf is the one of all apps that somebody calls so, where nothing else is meant by it, or none.
// Nor is it one that nobody works in.
func AppOf(all []string, called string) string {
	name, _ := words.Meant(all, called)
	if called == "" || name == "" || words.Calls(name, called) < words.Ending || untouchable(App{Name: name}) {
		return ""
	}
	return name
}

const (
	severalMost   = 8  // apps that are named where one of them may be meant
	installedMost = 60 // and where none is, so that an agent can tell which is "the editor"
)

// installed is the apps that there are, in a sentence for an agent that knows none by name.
func (w *Worker) installed(ctx context.Context) string {
	all, _ := w.on.Apps(ctx)
	if len(all) == 0 {
		return ""
	}
	return "Installed are: " + strings.Join(all[:min(len(all), installedMost)], ", ")
}

// launch opens an app, or brings it to the front, and the work goes on there.
func (w *Worker) launch(ctx context.Context, name string) error {
	if untouchable(App{Name: name}) {
		return errNever(name)
	}
	if launching(name, w.allSaid()) != free {
		if err := w.mayUse(ctx, App{Name: name}); err != nil {
			return err
		}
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
	// One that only starts another gives way to that, which goes by a name like it.
	if err := w.goTo(ctx, func(a App) bool { return a.PID == app.PID || words.Calls(name, a.Name) >= words.Ending }, name); err != nil {
		return err
	}
	if w.app.Kind != Browser { // which says nothing of what is wanted there
		w.opens = Home{App: name}
	}
	w.did("Opened " + name)
	w.opens = Home{}
	// Its window may still be opening. One that opens none has its menus.
	for began := time.Now(); time.Since(began) < frontIn; {
		v, err := w.look(ctx)
		if err == nil && len(v) > 1 {
			break
		}
		if err != nil && !errors.Is(err, ErrNoWindow) {
			return err
		}
		if err := pause(ctx, 4*lookEvery); err != nil {
			return err
		}
	}
	return nil
}

// asAddress is an agent's address, made one: words become a search.
func asAddress(s string) (*url.URL, error) {
	s = strings.TrimSpace(s)
	switch {
	case strings.Contains(s, "://"):
	case strings.Contains(s, " ") || !strings.Contains(s, "."):
		s = "https://www.google.com/search?q=" + url.QueryEscape(s)
	default:
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Hostname() == "" || u.User != nil {
		return nil, fmt.Errorf("%q is no web address", s)
	}
	return u, nil
}

const (
	// samePage is how long an address that was open already is waited for: it
	// may not change at all.
	samePage = 2500 * time.Millisecond
	// ledOn is how long a page at another address than the one asked for has to
	// stand: a site may send its visitors on, once or a few times.
	ledOn = time.Second
)

// toSite is the question before an address is opened: with all of it, as what
// stands at its end goes to the site as well. "http://" is said, and that a name
// has other letters than most, since one may look just like another.
func toSite(u *url.URL) Question {
	bare := *u
	bare.Host = "site" // which would be written in signs nobody can read, had it such letters
	all := strings.TrimPrefix(strings.Replace(bare.String(), "://site", "://"+u.Host, 1), "https://")
	q := Question{Text: "Open " + screen.Quote(all, wordsMost) + "?", Yes: "Open", Holds: all, Opens: true}
	if host := strings.ToLower(u.Hostname()); strings.Contains(host, "xn--") || strings.ContainsFunc(host, func(r rune) bool { return r > unicode.MaxASCII }) {
		q.Text = "The name of this site has letters of another alphabet. " + q.Text
	}
	q.about = q.Text + "\x00" + all
	return q
}

// browse opens a web address and waits until its page is there.
func (w *Worker) browse(ctx context.Context, address string) error {
	u, err := asAddress(address)
	if err != nil {
		return err
	}
	if browsing(u, w.allSaid()) != free {
		if err := w.once(ctx, toSite(u)); err != nil {
			return err
		}
	}
	before := ""
	if w.app.Kind == Browser && w.may[w.app.Name] {
		before = w.page(ctx).Address
	}
	if err := w.still(ctx); err != nil {
		return err
	}
	if err := w.on.Browse(ctx, u.String(), w.app); err != nil {
		return err
	}
	if err := w.goTo(ctx, func(a App) bool { return a.Kind == Browser }, "the browser"); err != nil {
		return err
	}
	host := site(u.Hostname())
	if err := w.mayUse(ctx, w.app); err != nil {
		w.did("Opened " + host)
		return err
	}
	at, err := w.lands(ctx, host, before)
	if at == host && u.RawQuery == "" { // a search is of that moment alone
		w.opens = Home{App: w.app.Name, Address: Kept(u.String(), w.allSaid()), Called: w.pageCalled(ctx, host)}
	}
	switch {
	case at == host:
		w.did("Opened " + host)
	case at != "":
		w.did("Opened " + host + ", which led on to " + at)
	default:
		w.did("Opened " + host + ", and its page is not there yet")
	}
	w.opens = Home{} // which is of that step alone
	return err
}

func site(host string) string { return strings.TrimPrefix(host, "www.") }

// lands waits for the page of a site, and gives the site that is there in the
// end, or none.
func (w *Worker) lands(ctx context.Context, host, before string) (string, error) {
	at, since := "", time.Now()
	for began := time.Now(); time.Since(began) < loadsIn; {
		p := w.page(ctx)
		if p.Address != at {
			at, since = p.Address, time.Now()
		}
		if p.Loaded && (at != before || time.Since(began) > samePage) {
			u, err := url.Parse(at)
			there := err == nil && (site(u.Hostname()) == host || time.Since(since) > ledOn)
			if there {
				return site(u.Hostname()), nil
			}
		}
		if err := pause(ctx, 8*lookEvery); err != nil {
			return "", err
		}
	}
	return "", nil
}

// page is the web page in the window, or none.
func (w *Worker) page(ctx context.Context) Page {
	v, err := w.look(ctx)
	if err != nil {
		return Page{}
	}
	at := v.First(screen.Page)
	if at < 0 {
		return Page{}
	}
	p, err := w.on.Page(ctx, w.app, v[at])
	if err != nil {
		return Page{}
	}
	return p
}
