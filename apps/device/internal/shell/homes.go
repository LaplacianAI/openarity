package shell

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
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

// toldAs is what an agent is told of it: nothing that a page wrote, as a title may say anything.
func (h spot) toldAs() string {
	if h.Address == "" {
		return Clean(h.App)
	}
	return Clean(cmp.Or(h.Site(), "a site") + ", in " + cmp.Or(h.App, "your browser"))
}

// weighedAs is what the model is told of it, with the title as what it is.
func (h spot) weighedAs() string {
	if h.Address == "" || h.Called == "" || h.Called == h.Site() {
		return h.toldAs()
	}
	return screen.Quote(h.Called, calledMost) + " at " + h.toldAs()
}

// calledMost is how much of a title that is.
const calledMost = 40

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
		places[i] = understand.Place{Is: s.weighedAs(), Said: s.Said}
	}
	at, is := h.o.Begins(ctx, said, places, agents)
	if !is {
		return act.Home{}, "", false
	}
	return all[at].Home, all[at].toldAs(), true
}

// Went is as session.Homes says.
func (h homes) Went(to act.Home, said string, turn int) { h.leads(to, said, turn, true) }

// learnsHome keeps the place that an agent opened first for something they said, so that it opens
// by itself as they say the like again.
func (s *Shell) learnsHome(st session.Step) {
	if !st.Own && s.o.Begins != nil && st.Opened != (act.Home{}) && st.Said != "" {
		s.leads(st.Opened, st.Said, st.Turn, false)
	}
}

// leads is that a place was opened for something they said: by this computer, which knew it, or by
// an agent, which it learns from. After "no, in the other one" it is that one for what they said
// before, and the wrong one is not, whoever opened that.
func (s *Shell) leads(to act.Home, said string, turn int, own bool) {
	s.leading.Lock() // one after the other, as each goes by the one before it
	defer s.leading.Unlock()
	s.mu.Lock()
	last := s.went
	s.mu.Unlock()
	if turn != 0 && turn <= last.turn {
		return // where that begins is known, or they said something else since
	}
	said = words.Plain(said)
	wrong, turned := 0, understand.Corrects(said)
	if turned {
		if last.after != 1 || time.Since(last.at) > turnsIn || !understand.Elsewhere(said, to.Address != "", to.App, to.Called, to.Site()) {
			return
		}
		said, wrong = last.said, last.spot
	}
	if n := len(strings.Fields(said)); n == 0 || n > saysMost {
		said = "" // what it is about is more than a place
	}
	at, err := 0, error(nil)
	switch {
	case own && !turned:
		at, err = s.choices.used(to)
	case said != "":
		at, err = s.choices.goesTo(to, said, wrong)
	}
	s.change(func() {
		s.went, s.now.Homes = ledTo{said: said, turn: max(turn, last.turn), spot: at, at: time.Now()}, s.homesNow()
	})
	s.kept(err)
}

// ledTo is where something led that they said last: what they say next may turn that round.
type ledTo struct {
	said string // none where it was about more than a place
	turn int    // which of all they said that was, or none where no agent heard of it
	spot int    // the place, where it is kept
	at   time.Time
	// after is how many things they said since: only the next one is about that.
	after int
}

// turnsIn is how long after that they may.
const turnsIn = 2 * time.Minute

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
	app, may := act.AppOf(s.apps, called), s.now.May && s.now.Allowed
	s.mu.Unlock()
	if app == "" || !may { // an agent hears that then, and they are told why nothing opens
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

// opensApp opens one, with no agent, and is whether they are done with that: it is open, or they
// stopped it.
func (s *Shell) opensApp(ctx context.Context, on *session.Session, app, said string) bool {
	err := on.OpensApp(ctx, app, said)
	if err == nil {
		s.leads(act.Home{App: app}, said, 0, true)
	}
	return err == nil || errors.Is(err, session.ErrStopped)
}
