package shell

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/session"
)

// A question that nobody answered is asked again once they are back (session.Kept), and its agent goes on with a
// yes. It gives way to any other question: its agent does not wait for it.

// There is whether somebody is at the computer, as far as it can tell.
func (p person) There() bool {
	locked, since := p.o.Away()
	return !locked && since < pauses
}

// Keeps has a question wait for them, one of each agent.
func (p person) Keeps(k session.Kept) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.now.Left == LeftOver {
		return false
	}
	p.later = append(slices.DeleteFunc(p.later, func(was later) bool { return was.Agent == k.Agent }), later{k, time.Now().Round(0)})
	return true
}

type later struct {
	session.Kept
	at time.Time
}

// tellsIt is what is told what came of one (session.Session).
type tellsIt interface {
	GoesOn(ctx context.Context, k session.Kept) error
	Drops(k session.Kept)
}

// asksLater asks them what is kept, until ctx ends with the link it is of.
func (s *Shell) asksLater(ctx context.Context, on tellsIt) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case <-time.After(looksLater):
		}
		if k, is := s.nextLater(); is {
			s.asksNext(ctx, on, k)
		}
	}
}

// looksLater is how often it is looked whether something is kept and can be asked. It is nothing to hurry for.
const looksLater = time.Second

// nextLater is what is asked now: the oldest, where they can answer and are asked nothing else.
func (s *Shell) nextLater() (later, bool) {
	if locked, _ := s.o.Away(); locked || !s.lent() || s.inLine.Load() > 0 {
		return later{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.later) == 0 || s.open != nil || s.talking != nil {
		return later{}, false
	}
	return s.later[0], true
}

// asksNext puts one, until they answer it, it has to give way, or nobody wants that any more.
func (s *Shell) asksNext(ctx context.Context, on tellsIt, k later) {
	is := func(l later) bool { return l.Agent == k.Agent && l.at.Equal(k.at) }
	if time.Now().Round(0).Sub(k.at) > stale {
		s.forgetsLater(is)
		on.Drops(k.Kept)
		return
	}
	asked, over := context.WithCancel(ctx)
	defer over()
	go func() {
		for asked.Err() == nil {
			locked, _ := s.o.Away()
			s.mu.Lock()
			gone := !slices.ContainsFunc(s.later, is)
			s.mu.Unlock()
			if gone || locked || !s.lent() || s.inLine.Load() > 0 {
				over()
			}
			select {
			case <-asked.Done():
			case <-time.After(looksLater):
			}
		}
	}()
	a, err := k.Ask(asked)
	if err != nil { // it is asked once more, if it is kept still
		return
	}
	s.forgetsLater(is)
	switch {
	case a.Yes:
		go func() { s.wentWrong(ctx, on.GoesOn(ctx, k.Kept)) }()
		return
	case a.Said != "": // another wish, which is neither
		go s.says(ctx, a.Said, a.Aloud, nil)
	}
	on.Drops(k.Kept)
}

// forgetsLater keeps no more what f says.
func (s *Shell) forgetsLater(f func(later) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.later = slices.DeleteFunc(s.later, f)
}

func anyOf(later) bool { return true }

// askedAt is when a question was asked first, for them to know what it is about.
func askedAt(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	return fmt.Sprintf("Asked %s, while nobody answered. With a yes your agent goes on.", day(now, at.Local()))
}
