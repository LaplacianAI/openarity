package reel

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// Moment is something that changed in a window, as an agent is told of it. Between two looks something
// may come and go, and neither of them shows it.
type Moment struct {
	Shot
	// Came and Went are the words of the window that were new then, and that were there no more. It has none
	// where only how it looks changed, or where one of the two could not be read.
	Came, Went []string
	// Gone is that something that came is not in its window any more, and Now that this is how things look.
	Gone, Now bool
	// first is that nobody saw the window before, so that what it says may have been there for long, and away
	// that another one is in front since: it may be closed, as a box is.
	first, away bool
	// tick is that it is one step of a count that went on.
	tick bool
}

const (
	// textsMost is how many texts of a window are kept one by one, to tell what changed.
	textsMost = 200
	// partsMost is how many of those that came or went are told of a moment, and partMost how long one is.
	partsMost, partMost = 3, 80
	// lately is how long ago a window was seen for it to be taken to look the same still.
	lately = 10 * time.Second
)

// Moments are what changed in the windows of an app since then, the oldest first, each window by itself: to go
// from one to another changes neither. What was gone from the screen before from is not told, also not as gone.
func (r *Reel) Moments(app string, from, since time.Time) []Moment {
	r.mu.Lock()
	_ = r.flush()
	all := slices.DeleteFunc(slices.Clone(r.shots), func(s Shot) bool {
		return s.App != app || s.Until.Add(2*each).Before(from) // it is looked at once a second
	})
	r.mu.Unlock()
	if len(all) == 0 {
		return nil
	}
	last := all[len(all)-1]
	now := r.now().Sub(last.Until) <= lately // else they went elsewhere, or are muted
	var out []Moment
	had := map[uint64][]string{all[0].Window: all[0].Texts} // what each window said last
	step := map[uint64]int{}                                // and which of out is its last with words
	for i, s := range all[1:] {                             // of the first nobody knows what was there before
		texts, seen := had[s.Window]
		had[s.Window] = s.Texts
		if s.At.Before(since) {
			continue
		}
		m, was := Moment{Shot: s, Now: now && s.ID == last.ID, away: s.Window != last.Window}, all[i]
		switch {
		case !seen:
			m.Came, m.first = s.Texts, true
		case len(texts) > 0 && len(s.Texts) > 0:
			if m.Came, m.Went = without(s.Texts, texts), without(texts, s.Texts); m.wordless() && s.Window != was.Window {
				continue // they only went back to it
			}
		}
		if k := len(out) - 1; k >= 0 && m.wordless() && out[k].wordless() && s.Window == out[k].Window && s.Title == out[k].Title { // it goes on
			out[k].Until, out[k].Now = m.Until, m.Now
			continue
		}
		if !m.wordless() {
			if k, is := step[s.Window]; is {
				out[k].tick = out[k].counts(m)
			}
			step[s.Window] = len(out)
		}
		out = append(out, m)
	}
	for i, m := range out {
		end := had[m.Window] // another window tells nothing of this one
		out[i].Gone = len(end) > 0 && m.lost(end)
	}
	return out
}

// Telling are n of these at most. Those of which something is gone again come before the others, as a look does
// not show it, and so do windows that may be closed, and then the newest. The steps of a count are the first to
// be left out.
func Telling(all []Moment, n int) []Moment {
	all = slices.Clone(all)
	for len(all) > n {
		i := slices.IndexFunc(all, func(m Moment) bool { return m.tick })
		if i < 0 {
			i = max(0, slices.IndexFunc(all, func(m Moment) bool { return !m.Gone && (!m.first || !m.away) }))
		}
		all = slices.Delete(all, i, i+1)
	}
	return all
}

func (m Moment) wordless() bool { return len(m.Came)+len(m.Went) == 0 }

var number = regexp.MustCompile(`[0-9]+`)

// alike are those of some texts that are like this one but for its numbers.
func alike(s string, of []string) (out []string) {
	shape := func(s string) string { return number.ReplaceAllLiteralString(s, "#") }
	for _, o := range of {
		if shape(o) == shape(s) {
			out = append(out, o)
		}
	}
	return out
}

// lost is whether something that came is not in now. A count that goes on is not lost: one like it went as it
// came, and one is there still. It is where what it took the place of is back: "500", between two "200".
func (m Moment) lost(now []string) bool {
	return slices.ContainsFunc(without(m.Came, now), func(s string) bool {
		was := alike(s, m.Went)
		return len(was) == 0 || len(alike(s, now)) == 0 || len(without(was, now)) < len(was)
	})
}

// counts is whether all that came was a step of a count, which next goes on with.
func (m Moment) counts(next Moment) bool {
	return len(m.Came) > 0 && !slices.ContainsFunc(m.Came, func(s string) bool {
		on := alike(s, next.Came)
		return len(alike(s, m.Went)) == 0 || !slices.Contains(next.Went, s) || len(on) == 0 || len(without(on, m.Went)) < len(on)
	})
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

// String is a moment in a line for an agent.
func (m Moment) String() string {
	var b strings.Builder
	b.WriteString(m.Clock())
	switch stays := m.Until.Sub(m.At); {
	case m.Now:
		b.WriteString(", and still so")
	case stays < 100*time.Millisecond: // it was seen once
		b.WriteString(", briefly")
	default:
		fmt.Fprintf(&b, ", for %.1f s", stays.Seconds())
	}
	fmt.Fprintf(&b, ", in %s: ", screen.Quote(m.Title, partMost))
	if m.wordless() {
		b.WriteString("it looked different")
		return b.String()
	}
	var parts []string
	for _, p := range []struct {
		what string
		of   []string
	}{{"came", m.Came}, {"went", m.Went}} {
		if len(p.of) == 0 {
			continue
		}
		if m.first {
			p.what = "first seen, with"
		}
		told := make([]string, 0, partsMost)
		for _, s := range p.of[:min(len(p.of), partsMost)] {
			told = append(told, screen.Quote(s, partMost))
		}
		if more := len(p.of) - len(told); more > 0 {
			told = append(told, fmt.Sprintf("and %d more", more))
		}
		parts = append(parts, p.what+" "+strings.Join(told, ", "))
	}
	b.WriteString(strings.Join(parts, "; "))
	return b.String()
}
