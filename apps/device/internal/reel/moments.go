package reel

import (
	"fmt"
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
)

// Moments are what changed in the windows of an app since then, the oldest first, and n at most. Those of which
// something is gone again come before the others, as a look does not show it, and then the newest.
func (r *Reel) Moments(app string, since time.Time, n int) []Moment {
	r.mu.Lock()
	_ = r.flush()
	all := slices.DeleteFunc(slices.Clone(r.shots), func(s Shot) bool { return s.App != app })
	r.mu.Unlock()
	if len(all) == 0 {
		return nil
	}
	last := all[len(all)-1]
	var out []Moment
	for i, s := range all[1:] { // of the first nobody knows what was there before
		if s.At.Before(since) {
			continue
		}
		m, was := Moment{Shot: s, Now: s.ID == last.ID}, all[i]
		if len(was.Texts) > 0 && len(s.Texts) > 0 {
			m.Came, m.Went = without(s.Texts, was.Texts), without(was.Texts, s.Texts)
		}
		m.Gone = len(last.Texts) > 0 && len(without(m.Came, last.Texts)) > 0
		if k := len(out) - 1; k >= 0 && m.wordless() && out[k].wordless() && s.Title == was.Title { // it goes on
			out[k].Until, out[k].Now = m.Until, m.Now
			continue
		}
		out = append(out, m)
	}
	for len(out) > n {
		i := max(0, slices.IndexFunc(out, func(m Moment) bool { return !m.Gone }))
		out = slices.Delete(out, i, i+1)
	}
	return out
}

func (m Moment) wordless() bool { return len(m.Came)+len(m.Went) == 0 }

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
	if m.Now {
		b.WriteString(", and still so")
	} else {
		fmt.Fprintf(&b, ", for %.1f s", m.Until.Sub(m.At).Seconds())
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
