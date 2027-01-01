package reel

import (
	"slices"
	"time"
)

const (
	// clock is how a time is told to an agent, and tenth the last part of it: the time itself may be so
	// much later.
	clock = "15:04:05.0"
	tenth = 100 * time.Millisecond
	// between is how long a window may not have been looked at for it to be taken to look the same.
	between = 5 * time.Second
)

// clocked is the last time that a clock said this, as an agent has it from a Moment.
func clocked(said string, now time.Time) (time.Time, bool) {
	t, err := time.ParseInLocation("15:04:05", said, now.Location())
	if err != nil {
		return time.Time{}, false
	}
	y, m, d := now.Date()
	at := time.Date(y, m, d, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), now.Location())
	if at.After(now) {
		at = at.AddDate(0, 0, -1)
	}
	return at.Add(tenth - 1), true
}

// ends is when a while is over that began at first: the next time that a clock says this, or now where that is
// still to come. One that is far off was said backwards.
func ends(said string, first, now time.Time) (time.Time, bool) {
	t, err := time.ParseInLocation("15:04:05", said, now.Location())
	if err != nil {
		return time.Time{}, false
	}
	y, m, d := first.Date()
	at := time.Date(y, m, d, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), now.Location()).Add(tenth - 1)
	if at.Before(first) {
		at = at.AddDate(0, 0, 1)
	}
	if at.Sub(now) > time.Hour {
		return time.Time{}, false
	}
	if at.After(now) {
		at = now
	}
	return at, true
}

// Then are the shots of how the windows of an app looked at some times, and from one time to another, as a
// clock says them, the oldest first and n at most. It has none of a time that it was not looked at, nor of one
// that was gone from the screen before since.
func (r *Reel) Then(app string, since time.Time, at []string, from, to string, n int) (out []Shot) {
	r.mu.Lock()
	_ = r.flush()
	all := slices.DeleteFunc(slices.Clone(r.shots), func(s Shot) bool { return s.App != app || s.Until.Before(since) })
	r.mu.Unlock()
	now := r.now()
	add := func(some ...Shot) {
		for _, s := range some {
			if len(out) < n && !slices.ContainsFunc(out, func(o Shot) bool { return o.ID == s.ID }) {
				out = append(out, s)
			}
		}
	}
	// seen is the one that was there at a time, by its place in all, or -1.
	seen := func(t time.Time) int {
		i := len(all) - 1
		for i >= 0 && all[i].At.After(t) {
			i--
		}
		if i >= 0 && t.Sub(all[i].Until) > between {
			return -1
		}
		return i
	}
	for _, said := range at {
		if t, ok := clocked(said, now); ok {
			if i := seen(t); i >= 0 {
				add(all[i])
			}
		}
	}
	first, ok := clocked(from, now)
	last, too := ends(to, first, now)
	if ok && too {
		was := seen(first)
		some := slices.DeleteFunc(slices.Clone(all), func(s Shot) bool {
			return s.At.After(last) || !s.At.After(first) && (was < 0 || s.ID != all[was].ID) ||
				slices.ContainsFunc(out, func(o Shot) bool { return o.ID == s.ID }) // it goes along already
		})
		add(spread(some, n-len(out))...)
	}
	slices.SortFunc(out, func(a, b Shot) int { return a.At.Compare(b.At) })
	return out
}

// spread are n of some, as far from each other as may be, with the first and the last of them.
func spread(some []Shot, n int) []Shot {
	if len(some) <= n || n <= 0 {
		return some[:min(len(some), max(n, 0))]
	}
	if n == 1 {
		return some[len(some)-1:]
	}
	out := make([]Shot, n)
	for i := range out {
		out[i] = some[i*(len(some)-1)/(n-1)]
	}
	return out
}

// Clock is when a shot was taken, as an agent is told it.
func (s Shot) Clock() string { return s.At.Format(clock) }
