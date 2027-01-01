package shell

import (
	"context"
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
	return c.wayAt(now)
}

// wayAt is way. The lock is held. The time is the one on the wall: the other clock of a computer
// stands still while that sleeps.
func (c *choices) wayAt(now time.Time) (Way, time.Time) {
	switch {
	case c.Way == WayAuto:
		return WayAuto, time.Time{}
	case c.Way == WayFull && c.Until.IsZero():
		return WayFull, time.Time{}
	case c.Way == WayFull && now.Round(0).Before(c.Until):
		return WayFull, c.Until
	case c.Way == WayFull: // that is over, and it goes back to what they had before
		if c.Before == WayAuto {
			return WayAuto, time.Time{}
		}
	}
	return WayAsk, time.Time{}
}

func (c *choices) setWay(to Way, until, now time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if before, _ := c.wayAt(now); before != WayFull {
		c.Before = before
	}
	c.Way, c.Until = to, until.Round(0)
	return c.keep()
}

// asksAgain is that they are asked as at first: how much was chosen for one team's agents alone.
func (c *choices) asksAgain() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Way, c.Until, c.Before = "", time.Time{}, ""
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
	s.showsWay()
	s.kept(err)
}

// showsWayEvery is how often it is looked whether full access is over: a timer stands still while
// the computer sleeps.
const showsWayEvery = 20 * time.Second

// showsWay has it on show how they are asked now, and once that ends by itself.
func (s *Shell) showsWay() {
	now := s.asksNow()
	s.mu.Lock()
	same := s.now.Asks == now
	s.mu.Unlock()
	if !same {
		s.change(func() { s.now.Asks = now })
	}
	if now.Until != 0 {
		time.AfterFunc(min(time.Until(time.UnixMilli(now.Until))+100*time.Millisecond, showsWayEvery), s.showsWay)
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

// lets is whether an app may be used, or seen, and whether that is settled: they said so, or are
// asked for none.
func (c *choices) lets(yes, asked bool, now time.Time) (may, settled bool) {
	if asked {
		return yes, true
	}
	way, _ := c.way(now)
	return way != WayAsk, way != WayAsk
}

// goesAhead is whether something is done without a question. Whatever a window says, it is never
// for that: what they said is, and in full access their choice. Of work that began at a time they said nothing.
func (p person) goesAhead(ctx context.Context, q act.Question) bool {
	if q.Unasked || !q.Asked.IsZero() { // they may not even be there, or chose that since it was asked
		return false
	}
	switch way, _ := p.choices.way(time.Now()); way {
	case WayFull:
		return true
	case WayAuto:
		switch {
		case q.Grave, len(q.Spot) > 0: // known by an agent's words for it alone
			return false
		case q.Sends && len(q.Whom) == 0: // nobody can tell who gets it
			return false
		case q.Opens: // it is not one they named, and any address may carry something out
			return false
		}
		began := time.Now()
		told := p.o.Told != nil && p.o.Told(ctx, q.Said, understand.Deed{Text: q.Text, To: q.Whom, Holds: q.Holds, Files: q.Files, Set: q.Set})
		if p.o.Took != nil {
			p.o.Took("whether they said so", time.Since(began))
		}
		return told
	case WayAsk:
	}
	return false
}
