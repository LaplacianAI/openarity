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
	// app that is closed or a private window: then nothing is known, and nothing has changed. Of a window its
	// title comes first.
	Look(ctx context.Context, w agents.Watcher) ([]string, error)
	// Matters is whether a change is what they wait for: what came there, and what went. It says no only where
	// it is sure.
	Matters(ctx context.Context, w agents.Watcher, came, went []string) bool
	// May is whether what was seen for a watcher may be told still. They may have said no since.
	May(w agents.Watcher) bool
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
	// pagesMost is how many pages of one window are known, by their titles.
	pagesMost = 30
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
	// pages is how each page of a window was. They go to another one and back, and what changed is
	// told by how that one was.
	pages [][]string // the one they were at last at the end, each with its title first
	// told is a find that the server has not taken yet, and back has all of it be as it was until then, for it to
	// be found once more.
	told *agents.Find
	back func()
	// full is that they were told that the team's agents have done as much as they may.
	full bool
}

// before is how what is there now was.
func (l *looked) before(now []string) []string {
	if len(now) > 0 && !l.samePage(now) {
		if at := l.at(now[0]); at >= 0 {
			return l.pages[at]
		}
	}
	return l.was
}

// samePage is whether nearly all but the title is as it was a look ago. Then it is that page with another title, as
// one that says how far something is, and not another page: what its title says is news, also if it said so before.
func (l *looked) samePage(now []string) bool {
	if len(l.was) == 0 {
		return false
	}
	was, is := l.was[1:], now[1:]
	return 5*(len(is)-len(without(is, was))) >= 4*max(len(is), len(was))
}

// keeps is that it is so from now on.
func (l *looked) keeps(w agents.Watcher, now []string) {
	l.seen, l.was = true, now
	if w.Source != "window" || len(now) == 0 {
		return
	}
	if at := l.at(now[0]); at >= 0 {
		l.pages = slices.Delete(l.pages, at, at+1)
	}
	l.pages = append(l.pages, now)
	l.pages = l.pages[max(0, len(l.pages)-pagesMost):]
}

// at is where a page is among those known, or -1.
func (l *looked) at(title string) int {
	return slices.IndexFunc(l.pages, func(p []string) bool { return p[0] == title })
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
		was := is.before(now)
		if !is.seen || slices.Equal(was, now) {
			is.keeps(w, now)
			return false, nil
		}
		came, went := without(now, was), without(was, now)
		if len(came)+len(went) == 0 || !l.eyes.Matters(ctx, w, came, went) { // or in another order alone
			is.keeps(w, now)
			return false, ctx.Err()
		}
		last, pages := is.was, slices.Clone(is.pages)
		is.back = func() { is.was, is.pages = last, pages }
		is.keeps(w, now)
		is.told = &agents.Find{Key: rand.Text(), What: what(came, went)}
	}
	return l.tells(ctx, w, is)
}

// tells has the server know of a find.
func (l *Looks) tells(ctx context.Context, w agents.Watcher, is *looked) (anew bool, err error) {
	if !l.eyes.May(w) {
		is.told = nil
		is.back()
		return false, nil
	}
	b, err := l.brain.ItFound(ctx, w.ID, *is.told)
	no, out := new(agents.RefusedError), new(agents.SignedOutError)
	said := is.told.What
	switch {
	case ctx.Err() != nil:
		return false, ctx.Err()
	case errors.As(err, &out):
		return false, err
	case err == nil && b.Outcome == agents.Held:
		is.told = nil
		is.back()        // it is found once more when it may be, if it is so still
		return true, nil // which the list tells
	case err == nil && b.Outcome == agents.Capped:
		is.told = nil
		is.back()
		is.next = l.wall().Add(max(calms, time.Duration(w.Every)*time.Second))
		if !is.full {
			is.full = true
			l.eyes.Found(w, said, b, nil)
		}
		return false, nil
	case err == nil:
		if is.told, is.full = nil, false; b.Outcome != agents.Duplicate {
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
		if is.told = nil; no.Status != http.StatusNotFound && no.Status != http.StatusConflict {
			l.eyes.Found(w, said, agents.Begun{}, err)
		}
		return true, nil
	}
	is.next = l.wall().Add(again) // its agent is at work, or the server is away: it is said again
	return false, nil
}

// without are those of a that are not in b, each as often as it is there more often.
func without(a, b []string) (out []string) {
	has := make(map[string]int, len(b))
	for _, s := range b {
		has[s]++
	}
	for _, s := range a {
		if has[s] > 0 {
			has[s]--
		} else {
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
