package session

import (
	"context"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
)

// Homes tells which place something they say opens at once, before any agent does a step.
type Homes interface {
	// For is that place, one that they were at before, and what that is called, or that it opens
	// nothing.
	For(ctx context.Context, said string) (home act.Home, called string, is bool)
	// Went is that it was opened for that, which of all they said that was.
	Went(home act.Home, said string, turn int)
}

// OpensFirst has what they say open such places from now on.
func (s *Session) OpensFirst(h Homes) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.homes = h
}

const (
	// firstIn is how long their words wait for a place that opens. An agent takes longer for its
	// first step, and goes on without it after that.
	firstIn = 3 * time.Second
	// typesFor is for how long they left the keys and the mouse alone: before that they are in the
	// middle of something, and are not taken away from it.
	typesFor = time.Second
)

// ThisComputer is who does a step that no agent does.
const ThisComputer = "This computer"

// opensFirst brings what they ask for to the front, if it is something that this computer knows
// the place of. It only opens it. Nothing is, while an agent works here, or they do, nor for what may
// be an echo.
func (s *Session) opensFirst(ctx context.Context, w *words) {
	s.mu.Lock()
	homes := s.homes
	idle := s.leave && len(s.jobs) == 0
	s.mu.Unlock()
	if homes == nil || !idle || !w.first || w.ours || w.echo || w.bot != "" || w.app.Name != "" {
		return
	}
	ctx, done := context.WithTimeout(ctx, firstIn)
	defer done()
	home, called, is := homes.For(ctx, w.gave())
	if !is || s.atWork(ctx, w) {
		return
	}
	front, _ := s.on.Front(ctx)
	by := &opener{Person: s.who, began: time.Now(), still: func(ctx context.Context) error {
		if !s.allowed() || s.atWork(ctx, w) {
			return act.Held(noLeave)
		}
		return ctx.Err()
	}}
	hands := act.New(s.on, by, nil, front, w.gave())
	s.who.Does(Step{Agent: ThisComputer, Own: true, App: home.App, What: "Opens " + called})
	err := hands.GoesHome(ctx, home)
	s.steps()
	s.who.Does(Step{})
	if err != nil {
		return // the agent does it, as if this had not been tried
	}
	w.app, w.opened = hands.App(), called
	homes.Went(home, w.gave(), w.turn())
}

// ErrStopped is that they stopped something before it was done.
var ErrStopped error = act.Held("they stopped it")

// OpensApp brings an app to the front, or opens it, as they said that and nothing more: no agent
// has to hear of it. None is while an agent works here, whose app that may be.
func (s *Session) OpensApp(ctx context.Context, name, said string) error {
	s.mu.Lock()
	stop, quit := s.order.stop, s.order.quit
	s.mu.Unlock()
	still := func(ctx context.Context) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		switch {
		case s.order.stop != stop || s.order.quit != quit:
			return ErrStopped
		case !s.leave || len(s.jobs) > 0:
			return act.Held(noLeave)
		}
		return ctx.Err()
	}
	if err := still(ctx); err != nil {
		return err
	}
	front, _ := s.on.Front(ctx)
	s.who.Does(Step{Agent: ThisComputer, Own: true, App: name, What: "Opens " + name})
	defer s.who.Does(Step{})
	defer s.steps()
	if err := act.New(s.on, &opener{Person: s.who, began: time.Now(), still: still}, nil, front, said).GoesHome(ctx, act.Home{App: name}); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.alone = alone{app: name, said: said, at: time.Now()}
	return nil
}

// alone is an app that was opened with no agent, for something they said.
type alone struct {
	app, said string
	at        time.Time
}

// aloneFor is how long what they say next may be about that: "no, the other one".
const aloneFor = 2 * time.Minute

// openedAlone tells an agent of it, once, with what they say next.
func (s *Session) openedAlone(w *words) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	last := s.alone
	if w.ours || last.app == "" {
		return ""
	}
	if s.alone = (alone{}); time.Since(last.at) > aloneFor {
		return ""
	}
	return "(Just before, they said “" + last.said + "”, and this computer opened " + last.app + " for it.)\n"
}

// atWork is whether they use their keys or their mouse, though they said this aloud, or an agent
// has begun here meanwhile.
func (s *Session) atWork(ctx context.Context, w *words) bool {
	s.mu.Lock()
	busy := len(s.jobs) > 0 || s.order.ended(w.number)
	s.mu.Unlock()
	if busy || w.said.IsZero() { // whoever typed it is done with that
		return busy
	}
	rests, err := s.on.Rests(ctx)
	return err != nil || rests < typesFor
}

// isOpen goes before the window of a place that was opened for something they said.
func isOpen(called string) string {
	return "(This computer has just opened " + called + ". Go on there, and do not open it again.)\n"
}

// opener is the person where something of theirs is only opened. They are not asked anything.
type opener struct {
	Person
	began time.Time
	still func(context.Context) error // whether it may go on
}

func (o *opener) MayUse(_ context.Context, app act.App, _ bool) (bool, error) {
	return o.Uses(app), nil
}
func (o *opener) MaySee(context.Context, act.App, bool) (bool, error) { return false, nil }
func (o *opener) Still(ctx context.Context) error                     { return o.still(ctx) }
func (o *opener) Waits(act.App, bool)                                 {}
func (o *opener) Did(what string) {
	o.Person.Did(Step{Agent: ThisComputer, Own: true, What: what, Took: time.Since(o.began)})
}
