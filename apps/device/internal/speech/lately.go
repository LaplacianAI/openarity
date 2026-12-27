package speech

import (
	"slices"
	"sync"
	"time"
)

// measured is how long something took of late. What nobody can know before, as how someone
// pauses or how fast this computer is, goes by that.
type measured struct {
	mu   sync.Mutex
	last []time.Duration
}

const (
	keeps = 24 // so many of them
	knows = 4  // and from so many on it knows something
)

func (m *measured) add(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.last = append(m.last, d); len(m.last) > keeps {
		m.last = m.last[1:]
	}
}

// most is what nine of ten stay under, or what is guessed where it is not known yet.
func (m *measured) most(guess time.Duration) time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.last) < knows {
		return guess
	}
	all := slices.Clone(m.last)
	slices.Sort(all)
	return all[(len(all)-1)*9/10]
}

func between(least, d, most time.Duration) time.Duration { return min(max(least, d), most) }
