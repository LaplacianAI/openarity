package shell

import (
	"context"
	"fmt"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/session"
)

// A question that nobody answered is asked again once they are back (session.Kept), and its agent goes on with a
// yes. It gives way to any other question: its agent does not wait for it.

// There is whether somebody is at the computer, as far as it can tell.
func (p person) There() bool {
	locked, since := p.o.Away()
	return !locked && since < pauses
}

// keeper has what nobody answered (session.Session).
type keeper interface {
	Next() *session.Kept
	Keeps(k *session.Kept) bool
	AsksAgain(ctx context.Context, k *session.Kept) (act.Answer, error)
	GoesOn(ctx context.Context, k *session.Kept) error
}

// looksLater is how often it is looked whether something is kept and can be asked. It is nothing to hurry for.
const looksLater = time.Second

// asksLater asks them what is kept, until ctx ends with the link it is of.
func (s *Shell) asksLater(ctx context.Context, on keeper) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(looksLater):
		}
		if k := on.Next(); k != nil && s.canAsk() {
			s.asksNext(ctx, on, k)
		}
	}
}

// canAsk is whether they are there to answer, and asked nothing else.
func (s *Shell) canAsk() bool {
	if !(person{Shell: s}).There() || !s.mayStand() {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.open == nil && s.talking == nil
}

// mayStand is whether a question that is on show may stay. They may have gone for a moment, and it is there as they come
// back.
func (s *Shell) mayStand() bool {
	locked, _ := s.o.Away()
	return !locked && s.lent() && s.inLine.Load() == 0
}

// asksNext puts one, until they answer it, it has to give way, or it is kept no more.
func (s *Shell) asksNext(ctx context.Context, on keeper, k *session.Kept) {
	asked, over := context.WithCancel(ctx)
	defer over()
	go func() {
		for asked.Err() == nil {
			if !on.Keeps(k) || !s.mayStand() {
				over()
			}
			select {
			case <-asked.Done():
			case <-time.After(looksLater):
			}
		}
	}()
	switch a, err := on.AsksAgain(asked, k); {
	case err != nil: // it is asked once more, if it is kept still
	case a.Yes:
		go func() { s.wentWrong(ctx, on.GoesOn(ctx, k)) }()
	case a.Said != "": // another wish, and it is asked again in a while
		go s.says(ctx, a.Said, a.Aloud, nil)
	}
}

// askedAt is who asked a question first and when, for them to know what it is about.
func askedAt(q act.Question, now time.Time) string {
	if q.Asked.IsZero() {
		return ""
	}
	return fmt.Sprintf("%s asked this %s, and nobody answered. With a yes it goes on.", Clean(q.Agent), day(now, q.Asked.Local()))
}
