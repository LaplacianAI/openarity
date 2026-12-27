package act

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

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
	if err := w.on.Launch(ctx, name); err != nil {
		return err
	}
	// An app may go by the end of its full name: Code is Visual Studio Code. But
	// Mail is not Mailspring.
	full := words.Of(name)
	is := func(a App) bool {
		short := words.Of(a.Name)
		return len(short) > 0 && len(short) <= len(full) && slices.Equal(short, full[len(full)-len(short):])
	}
	if err := w.goTo(ctx, is, name); err != nil {
		return err
	}
	w.freely(steps.Open, screen.Item{Name: name})
	w.did("Opened " + name)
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
	q := Question{Text: "Open " + screen.Quote(all, wordsMost) + "?", Yes: "Open", Holds: all}
	if host := strings.ToLower(u.Hostname()); strings.Contains(host, "xn--") || strings.ContainsFunc(host, func(r rune) bool { return r > unicode.MaxASCII }) {
		q.Text = "The name of this site has letters of another alphabet. " + q.Text
	}
	return q
}

// browse opens a web address and waits until its page is there.
func (w *Worker) browse(ctx context.Context, address string) error {
	u, err := asAddress(address)
	if err != nil {
		return err
	}
	if browsing(u, w.allSaid()) != free {
		if _, err := w.yes(ctx, toSite(u), nil); err != nil {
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
	w.apart = w.apart || !front(u)
	w.freely(steps.Web, screen.Item{Name: u.Host})
	switch {
	case at == host:
		w.did("Opened " + host)
	case at != "":
		w.did("Opened " + host + ", which led on to " + at)
	default:
		w.did("Opened " + host + ", and its page is not there yet")
	}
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
