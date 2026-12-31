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
	// Gone is that something that came is not there any more, and Now that this is how things look.
	Gone, Now bool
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
// from one to another changes neither.
func (r *Reel) Moments(app string, since time.Time) []Moment {
	r.mu.Lock()
	_ = r.flush()
	all := slices.DeleteFunc(slices.Clone(r.shots), func(s Shot) bool { return s.App != app })
	r.mu.Unlock()
	if len(all) == 0 {
		return nil
	}
	last := all[len(all)-1]
	now := r.now().Sub(last.Until) <= lately // else they went elsewhere, or are muted
	var out []Moment
	had := map[uint64][]string{all[0].Window: all[0].Texts} // what each window said last
	for i, s := range all[1:] {                             // of the first nobody knows what was there before
		texts, seen := had[s.Window]
		had[s.Window] = s.Texts
		if s.At.Before(since) {
			continue
		}
		m, was := Moment{Shot: s, Now: now && s.ID == last.ID}, all[i]
		switch {
		case !seen: // a window that was not there before, such as a box with an error
			m.Came = s.Texts
		case len(texts) > 0 && len(s.Texts) > 0:
			if m.Came, m.Went = without(s.Texts, texts), without(texts, s.Texts); m.wordless() && s.Window != was.Window {
				continue // they only went back to it
			}
		}
		m.Gone = len(last.Texts) > 0 && m.lost(last.Texts)
		if k := len(out) - 1; k >= 0 && m.wordless() && out[k].wordless() && s.Window == was.Window && s.Title == was.Title { // it goes on
			out[k].Until, out[k].Now = m.Until, m.Now
			continue
		}
		out = append(out, m)
	}
	return out
}

// Telling are n of these at most. Those of which something is gone again come before the others, as a look does
// not show it, and then the newest.
func Telling(all []Moment, n int) []Moment {
	all = slices.Clone(all)
	for len(all) > n {
		i := max(0, slices.IndexFunc(all, func(m Moment) bool { return !m.Gone }))
		all = slices.Delete(all, i, i+1)
	}
	return all
}

func (m Moment) wordless() bool { return len(m.Came)+len(m.Went) == 0 }

var number = regexp.MustCompile(`[0-9]+`)

// lost is whether something that came is not in now. A count that goes on is not lost: one like it but for its
// numbers went as it came, and one is there still.
func (m Moment) lost(now []string) bool {
	shape := func(s string) string { return number.ReplaceAllLiteralString(s, "#") }
	like := func(s string, of []string) bool {
		return slices.ContainsFunc(of, func(o string) bool { return shape(o) == shape(s) })
	}
	return slices.ContainsFunc(without(m.Came, now), func(s string) bool { return !like(s, m.Went) || !like(s, now) })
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
	b.WriteString(m.At.Format("15:04:05.0"))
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
