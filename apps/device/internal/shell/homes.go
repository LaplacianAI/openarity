package shell

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/session"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// spot is a place that they were at, in any app or on any site, and what they said as it was
// opened, the newest last. This app knows no app and no site by itself.
type spot struct {
	act.Home
	ID   int      `json:"id"`
	Said []string `json:"said"`
}

const (
	spotsMost = 40 // places that are kept: the one that they were not at for longest goes
	saidMost  = 3  // things they said, for each
	saysMost  = 16 // words of one of these: what is longer is about more than a place
)

// shownAs is what a place is called: "Notes", or "Acme, in Chrome" where that is a site.
func (h spot) shownAs() string {
	if h.Address == "" {
		return Clean(h.App)
	}
	return Clean(cmp.Or(h.Called, h.Address) + ", in " + cmp.Or(h.App, "your browser"))
}

// homes tells which place something they say opens at once (session.Homes).
type homes struct{ *Shell }

var _ session.Homes = homes{}

func (h homes) For(ctx context.Context, said string) (act.Home, string, bool) {
	h.mu.Lock()
	agents := slices.Clone(h.called)
	h.mu.Unlock()
	all := h.choices.spots()
	places := make([]understand.Place, len(all))
	for i, s := range all {
		places[i] = understand.Place{Is: s.shownAs(), Said: s.Said}
	}
	at, is := h.o.Begins(ctx, said, places, agents)
	if !is {
		return act.Home{}, "", false
	}
	return all[at].Home, all[at].shownAs(), true
}

// learnsHome keeps the place that an agent opened first for something they said, so that it opens
// by itself as they say the like again. After "no, in the other one" it is that one for what they
// said before, and the wrong one is not.
func (s *Shell) learnsHome(st session.Step) {
	if st.Own || s.o.Begins == nil || st.Opened == (act.Home{}) {
		return
	}
	s.mu.Lock()
	said, id := s.lastSaid()
	if learned := s.went.of == id; learned {
		s.mu.Unlock()
		return
	}
	wrong := 0
	if understand.Corrects(said) {
		said, wrong = s.went.said, s.went.spot
	}
	s.mu.Unlock()
	said = words.Plain(said)
	if n := len(strings.Fields(said)); n == 0 || n > saysMost {
		return
	}
	at, err := s.choices.goesTo(st.Opened, said, wrong)
	s.change(func() {
		s.went, s.now.Homes = ledTo{of: id, said: said, spot: at}, s.homesNow()
	})
	s.kept(err)
}

// ledTo is where something led that they said last: what they say next may turn that round.
type ledTo struct {
	of   int // what they said, by its entry
	said string
	spot int
}

// lastSaid is what they said last, as it is on show, and which entry that is. The lock is held.
func (s *Shell) lastSaid() (string, int) {
	for _, e := range slices.Backward(s.now.Talk) {
		if e.Kind == Said {
			return e.Text, e.ID
		}
	}
	return "", 0
}

// homesNow is where they were, as it is shown.
func (s *Shell) homesNow() (all []Home) {
	if s.o.Begins == nil {
		return nil
	}
	for _, h := range s.choices.spots() {
		all = append(all, Home{ID: strconv.Itoa(h.ID), Is: h.shownAs(), Said: h.Said})
	}
	return all
}

// settlesHome is that a place is an app from now on, or, with none, that it is forgotten.
func (s *Shell) settlesHome(id, app string) {
	n, _ := strconv.Atoi(id)
	err := s.choices.settles(n, app)
	s.change(func() { s.now.Homes = s.homesNow() })
	s.kept(err)
}

// looksAtApps sees which apps are installed, unless that was seen so lately.
func (s *Shell) looksAtApps(ctx context.Context, lately time.Duration) {
	s.mu.Lock()
	known := s.looked.Add(lately).After(time.Now())
	if !known {
		s.looked = time.Now()
	}
	s.mu.Unlock()
	if known {
		return
	}
	if apps, err := s.on.Apps(ctx); err == nil {
		s.mu.Lock()
		s.apps = apps
		s.mu.Unlock()
	}
}

// appIn is the app that they want opened, where they say nothing more than that, or none. What they
// call so may be another place by now: then it is that one.
func (s *Shell) appIn(said string) string {
	called := understand.App(said)
	s.mu.Lock()
	app := act.AppOf(s.apps, called)
	s.mu.Unlock()
	if app == "" {
		return ""
	}
	for _, h := range s.choices.spots() {
		if h.App == app && h.Address == "" {
			continue
		}
		if slices.ContainsFunc(h.Said, func(before string) bool { return names(before, called) }) {
			return ""
		}
	}
	return app
}

// names is whether something they said names just that: "can you open my notes" does the notes.
func names(said, called string) bool {
	last := understand.Opened(said)
	return last != "" && slices.Equal(words.Of(last), words.Of(called))
}

// opensApp opens one, with no agent, and is whether that was done.
func (s *Shell) opensApp(ctx context.Context, on *session.Session, app, said string) bool {
	s.change(func() { s.begins(said) })
	if on.OpensApp(ctx, app, said) != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, id := s.lastSaid()
	s.went = ledTo{of: id, said: said}
	return true
}
