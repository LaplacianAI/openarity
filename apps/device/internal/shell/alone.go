package shell

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
)

// What is watched and what begins at a time on this computer is kept by the team's server. This is how that is
// shown, and switched.

// Alone is what this computer does without a word of theirs: what it Watches for them, and what begins there at
// its Times.
type Alone struct {
	Watches []Set `json:"watches"`
	Times   []Set `json:"times"`
	// After is that they want that to go on once they quit the app, and Stays that some of it would just now.
	After bool `json:"after"`
	Stays bool `json:"stays"`
}

// Set is one thing that was set: how it stands in Text, and whether it is On.
type Set struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Text string `json:"text"`
	On   bool   `json:"on"`
}

// aloneAs is what is known of that, under the shell's lock.
type aloneAs struct {
	watchers []agents.Watcher
	times    []agents.Scheduled
	seen     map[string]time.Time // when each was looked at last
	cannot   map[string]string    // and why it could not be, just now

	knowsWatchers, knowsTimes bool // whether these were read yet
}

func (a aloneAs) known() bool { return a.knowsWatchers && a.knowsTimes }

// any is whether any of it is on.
func (a aloneAs) any() bool {
	return slices.ContainsFunc(a.watchers, func(w agents.Watcher) bool { return !w.Paused }) ||
		slices.ContainsFunc(a.times, func(t agents.Scheduled) bool { return !t.Paused })
}

func nothingAlone() aloneAs {
	return aloneAs{seen: map[string]time.Time{}, cannot: map[string]string{}}
}

// Knows has them see what is looked for here (watch.Eyes).
func (l looksAt) Knows(all []agents.Watcher) {
	l.change(func() {
		l.alone.watchers, l.alone.knowsWatchers = all, true
		l.standsAlone()
	})
}

// Knows has them see what is to begin here (watch.Person).
func (t atTime) Knows(all []agents.Scheduled) {
	t.change(func() {
		t.alone.times, t.alone.knowsTimes = all, true
		t.standsAlone()
	})
}

// lookedAt notes how a look went.
func (s *Shell) lookedAt(id string, err error) {
	s.change(func() {
		if err == nil {
			s.alone.seen[id] = time.Now()
			delete(s.alone.cannot, id)
		} else {
			s.alone.cannot[id] = "it can’t look now: " + Clean(err.Error())
			switch {
			case errors.Is(err, act.ErrClosed):
				s.alone.cannot[id] = "not open now"
			case errors.Is(err, errLocked):
				s.alone.cannot[id] = "waits until you unlock"
			}
		}
		s.standsAlone()
	})
}

// standsAlone has all of that on show as it is known. The lock is held.
func (s *Shell) standsAlone() {
	if s.now.Linked == nil { // it was signed out meanwhile
		return
	}
	now := &Alone{Watches: []Set{}, Times: []Set{}}
	for _, w := range s.alone.watchers {
		now.Watches = append(now.Watches, Set{ID: w.ID, Name: Clean(w.Name), Text: s.alone.watches(w), On: !w.Paused})
	}
	for _, t := range s.alone.times {
		text := "off"
		if !t.Paused && !t.Next.IsZero() {
			text = "next " + nextOn(t.Next.Local(), time.Now()) + ", with " + orAgent(t.Agent)
		}
		now.Times = append(now.Times, Set{ID: t.ID, Name: Clean(t.Name), Text: text, On: !t.Paused})
	}
	s.now.Alone = now
}

// watches is how one stands that something is looked for by.
func (a aloneAs) watches(w agents.Watcher) string {
	place := Clean(w.Place)
	if w.Paused {
		return place + ", " + cmp.Or(pausedFor[w.Why], "off")
	}
	how := []string{place, "every " + often(w.Every)}
	seen, once := a.seen[w.ID]
	switch why := a.cannot[w.ID]; {
	case why != "":
		how = append(how, why)
	case once:
		how = append(how, "last look "+seen.Format("15:04"))
	}
	return strings.Join(how, ", ")
}

// pausedFor is why one is off that they did not switch off themselves, by the server's words for it.
var pausedFor = map[string]string{
	"found":            "found it. Switch it on to look again",
	"failing":          "off: its agent failed five times",
	"maker_cannot_run": "off: you may not start agents in this team any more",
	"no_agent":         "off: its agent is not there any more",
	"device_gone":      "off: this computer was signed out",
}

// often is so many seconds in words, as they follow "every".
func often(seconds int) string {
	for _, u := range []struct {
		of   int
		name string
	}{{86400, "day"}, {3600, "hour"}, {60, "minute"}} {
		if seconds >= u.of && seconds%u.of == 0 {
			if seconds == u.of {
				return u.name
			}
			return fmt.Sprintf("%d %ss", seconds/u.of, u.name)
		}
	}
	return fmt.Sprintf("%d seconds", seconds)
}

// nextOn is when something begins, as people say it.
func nextOn(at, now time.Time) string {
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	clock := at.Format("15:04")
	switch {
	case at.Before(today):
		return at.Format("2 January") + " at " + clock
	case at.Before(today.AddDate(0, 0, 1)):
		return "today at " + clock
	case at.Before(today.AddDate(0, 0, 2)):
		return "tomorrow at " + clock
	case at.Before(today.AddDate(0, 0, 7)):
		return at.Format("Monday") + " at " + clock
	}
	return at.Format("2 January") + " at " + clock
}

// sets switches one of them on or off, by its id. The server has it, and the list tells how it stands then.
func (s *Shell) sets(ctx context.Context, change func(ctx context.Context, id string, on bool) error, id string, on bool) {
	err := change(ctx, id, on)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		what := "off"
		if on {
			what = "on"
		}
		s.note(Entry{Title: "It could not be switched " + what, Text: sentence(Clean(err.Error())) + "."})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.times != nil {
		s.times.Changed()
		s.looking.Changed()
	}
}
