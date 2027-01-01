package watch

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// Finder is the team's server, for what this computer looks for.
type Finder interface {
	Watchers(ctx context.Context) ([]agents.Watcher, error)
	ItFound(ctx context.Context, id string, f agents.Find) (agents.Begun, error)
}

// Eyes look at a window or a folder, without touching anything.
type Eyes interface {
	// Knows is told of all that is looked for here, also of what is paused, as it is read.
	Knows(all []agents.Watcher)
	// Look is what is there, a line for each thing. It is an error where that is not to be seen just now, as an
	// app that is closed or a private window: then nothing is known, and nothing has changed.
	Look(ctx context.Context, w agents.Watcher) ([]string, error)
	// Matters is whether a change is what they wait for: what came there, and what went. It says no only where
	// it is sure.
	Matters(ctx context.Context, w agents.Watcher, came, went []string) bool
	// Shows is the leave to work this computer, with the window that it was found in.
	Shows(ctx context.Context, w agents.Watcher) agents.Computer
	// Found is told that a watcher found something, or why the server took none of it.
	Found(w agents.Watcher, what string, b agents.Begun, why error)
}

const (
	// least is how often something is looked at at most, whatever the server says: it is their battery.
	least = 10 * time.Second
	// spares is how much longer it rests than a look took, as a large window costs its own app as much.
	spares = 4
	// whatMost is how much is told of a find, in bytes, and tellsMost how many lines of each side.
	whatMost, tellsMost = 3 << 10, 12
	// calms is how long it is left alone after a false alarm. It is twice as long after each more, up to calmsMost:
	// a window that is never still would have an agent at work all day.
	calms, calmsMost = 5 * time.Minute, time.Hour
)

// Looks looks for what is to be found on this computer.
type Looks struct {
	brain   Finder
	eyes    Eyes
	changed chan struct{}
	wall    func() time.Time
	now     map[string]*looked
	alarms  map[string]alarm
}

// alarm is when one that looks for one thing found it last, whether it is known yet if that was so, and how often
// it was not, one after the other.
type alarm struct {
	at    time.Time
	open  bool
	wrong int
}

// looked is what is known of one of them.
type looked struct {
	next time.Time // when it is looked at again
	seen bool      // whether was is something
	was  []string
	// told is a find that the server has not taken yet, and before how it was until then.
	told   *agents.Find
	before []string
}

// NewLooks looks with these eyes.
func NewLooks(b Finder, eyes Eyes) *Looks {
	return &Looks{brain: b, eyes: eyes, changed: make(chan struct{}, 1), wall: func() time.Time { return time.Now().Round(0) }, now: map[string]*looked{}, alarms: map[string]alarm{}}
}

// Changed is that there may be others to look for, as an agent was at work.
func (l *Looks) Changed() {
	select {
	case l.changed <- struct{}{}:
	default:
	}
}

// Run goes on until ctx ends, or this computer is signed out.
func (l *Looks) Run(ctx context.Context) error {
	var all []agents.Watcher
	var read time.Time
	for ctx.Err() == nil {
		if !l.wall().Before(read) {
			now, err := l.brain.Watchers(ctx)
			if out := new(agents.SignedOutError); errors.As(err, &out) {
				return err
			}
			if read = l.wall().Add(again); err == nil {
				all, read = now, l.wall().Add(reads)
				l.eyes.Knows(all)
				l.keeps(all)
			}
		}
		next := read
		for _, w := range all {
			is := l.now[w.ID]
			if is == nil { // paused
				continue
			}
			if w.Ready != nil && is.next.Before(*w.Ready) {
				is.next = *w.Ready // nothing begins until then, so nothing is looked at
			}
			if until := l.alarms[w.ID].until(); is.next.Before(until) {
				is.next = until
			}
			if !l.wall().Before(is.next) {
				began := l.wall()
				anew, err := l.once(ctx, w, is)
				if err != nil {
					return err
				}
				if anew {
					read, next = time.Time{}, time.Time{}
				}
				now := l.wall()
				if due := now.Add(max(least, time.Duration(w.Every)*time.Second, spares*now.Sub(began))); is.next.Before(due) && !is.next.After(now) {
					is.next = due
				}
			}
			if is.next.Before(next) {
				next = is.next
			}
		}
		select {
		case <-ctx.Done():
		case <-l.changed:
			read = time.Time{}
		case <-time.After(min(max(next.Sub(l.wall()), 0), ticks)): // a timer stands still while the computer sleeps
		}
	}
	return ctx.Err()
}

// keeps forgets what is not looked for any more, and begins with what is new. One that was paused, or is another
// by now, begins anew: how it is then is where it starts from.
func (l *Looks) keeps(all []agents.Watcher) {
	now, alarms := map[string]*looked{}, map[string]alarm{}
	for _, w := range all {
		if a, is := l.alarms[w.ID]; is {
			if a.open && !w.Paused { // it looks on, so it was not that, or they want it once more
				a.open, a.wrong = false, a.wrong+1
			}
			alarms[w.ID] = a
		}
		if w.Paused {
			continue
		}
		if now[w.ID] = l.now[w.ID]; now[w.ID] == nil {
			now[w.ID] = &looked{}
		}
	}
	l.now, l.alarms = now, alarms
}

// until is how long one is left alone after its false alarms.
func (a alarm) until() time.Time {
	if a.wrong == 0 {
		return time.Time{}
	}
	return a.at.Add(min(calms<<min(a.wrong-1, 8), calmsMost))
}

// once looks at one. anew is that the list is to be read again.
func (l *Looks) once(ctx context.Context, w agents.Watcher, is *looked) (anew bool, err error) {
	if is.told == nil {
		now, err := l.eyes.Look(ctx, w)
		if err != nil {
			return false, ctx.Err() // closed, or not to be seen: it may come back as it was
		}
		was := is.was
		if !is.seen || slices.Equal(was, now) {
			is.seen, is.was = true, now
			return false, nil
		}
		came, went := without(now, was), without(was, now)
		if len(came)+len(went) == 0 { // in another order alone
			is.was = now
			return false, nil
		}
		if !l.eyes.Matters(ctx, w, came, went) {
			is.was = now
			return false, ctx.Err()
		}
		is.was, is.before = now, was
		is.told = &agents.Find{Key: rand.Text(), What: what(came, went)}
	}
	is.told.Computer = l.eyes.Shows(ctx, w)
	b, err := l.brain.ItFound(ctx, w.ID, *is.told)
	no, out := new(agents.RefusedError), new(agents.SignedOutError)
	switch {
	case ctx.Err() != nil:
		return false, ctx.Err()
	case errors.As(err, &out):
		return false, err
	case err == nil && b.Outcome == agents.Held:
		is.told, is.was = nil, is.before // it is found once more when it may be, if it is so still
		return true, nil                 // which the list tells
	case err == nil:
		said := is.told.What
		if is.told = nil; b.Outcome != agents.Duplicate {
			l.eyes.Found(w, said, b, nil)
		}
		if w.Once && b.Run != "" {
			a := l.alarms[w.ID]
			if l.wall().Sub(a.at) > 2*calmsMost { // that was long ago
				a.wrong = 0
			}
			a.at, a.open = l.wall(), true
			l.alarms[w.ID] = a
		}
		return true, nil
	case errors.As(err, &no) && no.Status/100 == 4:
		said := is.told.What
		if is.told = nil; no.Status != http.StatusNotFound && no.Status != http.StatusConflict {
			l.eyes.Found(w, said, agents.Begun{}, err)
		}
		return true, nil
	}
	is.next = l.wall().Add(again) // its agent is at work, or the server is away: it is said again
	return false, nil
}

// without are those of a that are not in b.
func without(a, b []string) (out []string) {
	has := make(map[string]bool, len(b))
	for _, s := range b {
		has[s] = true
	}
	for _, s := range a {
		if !has[s] {
			out = append(out, s)
		}
	}
	return out
}

// what is a find in words: what came, and what went.
func what(came, went []string) string {
	var b strings.Builder
	for _, p := range []struct {
		is string
		of []string
	}{{"New there: ", came}, {"Not there any more: ", went}} {
		if len(p.of) == 0 {
			continue
		}
		told := make([]string, 0, tellsMost)
		for _, s := range p.of[:min(len(p.of), tellsMost)] {
			told = append(told, screen.Quote(s, 200))
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(p.is + strings.Join(told, ", "))
		if len(p.of) > tellsMost {
			b.WriteString(", and more")
		}
	}
	return cut(b.String(), whatMost)
}

// cut is a text of so many bytes at most, whole letters alone.
func cut(s string, most int) string {
	if len(s) <= most {
		return s
	}
	return strings.ToValidUTF8(s[:most], "") + "…"
}
