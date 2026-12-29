package shell

import (
	"context"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// Way is how much they are asked.
type Way string

const (
	// WayAsk asks once for each app, and each time before something is sent, deleted or paid.
	WayAsk Way = "ask"
	// WayAuto asks for no app, and before a deed only where they did not say so themselves, or where
	// it pays or deletes for good.
	WayAuto Way = "auto"
	// WayFull asks nothing.
	WayFull Way = "full"
)

// fullFor is how long the last of them holds, if they did not choose it for good.
const fullFor = time.Hour

// way is which it is just now, and until when, if it ends by itself.
func (c *choices) way(now time.Time) (Way, time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.Way == WayAuto:
		return WayAuto, time.Time{}
	case c.Way == WayFull && c.Until.IsZero():
		return WayFull, time.Time{}
	case c.Way == WayFull && now.Before(c.Until):
		return WayFull, c.Until
	case c.Way == WayFull: // that is over, and it goes back to what they had before
		if c.Before == WayAuto {
			return WayAuto, time.Time{}
		}
	}
	return WayAsk, time.Time{}
}

func (c *choices) setWay(to Way, until, now time.Time) error {
	before, _ := c.way(now)
	c.mu.Lock()
	defer c.mu.Unlock()
	if before != WayFull {
		c.Before = before
	}
	c.Way, c.Until = to, until
	return c.keep()
}

// asksBy is that they are asked so from now on. Full holds for an hour, or for good.
func (s *Shell) asksBy(way string, forGood bool) {
	to, until, now := Way(way), time.Time{}, time.Now()
	switch to {
	case WayAsk, WayAuto:
	case WayFull:
		if !forGood {
			until = now.Add(fullFor)
		}
	default:
		return
	}
	err := s.choices.setWay(to, until, now)
	s.change(func() { s.now.Asks = s.asksNow() })
	s.kept(err)
	if !until.IsZero() {
		time.AfterFunc(fullFor+time.Second, func() { s.change(func() { s.now.Asks = s.asksNow() }) })
	}
}

// asksNow is how that stands, as it is shown.
func (s *Shell) asksNow() Asks {
	way, until := s.choices.way(time.Now())
	a := Asks{Way: way}
	if !until.IsZero() {
		a.Until = until.UnixMilli()
	}
	return a
}

// lets is whether an app may be used, or seen, without a question: they said so, or are asked for
// none, and did not say no to that one.
func (c *choices) lets(yes, asked bool, now time.Time) bool {
	if asked {
		return yes
	}
	way, _ := c.way(now)
	return way != WayAsk
}

// plainAddress is an address that says nothing about anybody: it has nothing at its end.
func plainAddress(at string) bool { return len(at) <= 80 && !strings.ContainsAny(at, "?=&%@#") }

// goesAhead is whether something is done without a question. Whatever a window says, it is never
// for that: what they said is, and in full access their choice.
func (p person) goesAhead(ctx context.Context, q act.Question) bool {
	switch way, _ := p.choices.way(time.Now()); way {
	case WayFull:
		return true
	case WayAuto:
		switch {
		case q.Grave, len(q.Spot) > 0: // known by an agent's words for it alone
			return false
		case q.Opens && plainAddress(q.Holds):
			return true
		}
		began := time.Now()
		told := p.o.Told != nil && p.o.Told(ctx, q.Said, understand.Deed{Text: q.Text, To: q.To, Holds: q.Holds, Files: q.Files})
		if p.o.Took != nil {
			p.o.Took("whether they said so", time.Since(began))
		}
		return told
	case WayAsk:
	}
	return false
}
