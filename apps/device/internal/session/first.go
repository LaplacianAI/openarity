package session

import (
	"context"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
)

// Homes tells what of theirs something they say opens at once, before any agent does a step.
type Homes interface {
	// For is where their mail is, say, and what they call that ("mail"), or that it opens nothing.
	For(ctx context.Context, said string) (home act.Home, called string, is bool)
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
// the place of. It only opens it. Nothing is, while an agent works here, or they do.
func (s *Session) opensFirst(ctx context.Context, w *words) {
	s.mu.Lock()
	homes := s.homes
	idle := s.leave && len(s.jobs) == 0
	s.mu.Unlock()
	if homes == nil || !idle || !w.first || w.ours || w.bot != "" || w.app.Name != "" {
		return
	}
	ctx, done := context.WithTimeout(ctx, firstIn)
	defer done()
	home, called, is := homes.For(ctx, w.theirs)
	if !is || s.atWork(ctx, w) {
		return
	}
	front, _ := s.on.Front(ctx)
	by := &opener{Person: s.who, began: time.Now()}
	hands := act.New(s.on, by, nil, front, w.theirs)
	s.who.Does(Step{Agent: ThisComputer, Own: true, App: home.App, What: "Opens your " + called})
	err := hands.GoesHome(ctx, home)
	s.who.Does(Step{})
	if err != nil {
		return // the agent does it, as if this had not been tried
	}
	w.app, w.opened = hands.App(), called
}

// OpensApp brings an app to the front, or opens it, as they said that and nothing more: no agent
// has to hear of it. None is while an agent works here, whose app that may be.
func (s *Session) OpensApp(ctx context.Context, name, said string) error {
	s.mu.Lock()
	idle := s.leave && len(s.jobs) == 0
	s.mu.Unlock()
	if !idle {
		return act.Held(noLeave)
	}
	front, _ := s.on.Front(ctx)
	s.who.Does(Step{Agent: ThisComputer, Own: true, App: name, What: "Opens " + name})
	defer s.who.Does(Step{})
	return act.New(s.on, &opener{Person: s.who, began: time.Now()}, nil, front, said).GoesHome(ctx, act.Home{App: name})
}

// atWork is whether they use their keys or their mouse, though they said this aloud, or an agent
// has begun here meanwhile.
func (s *Session) atWork(ctx context.Context, w *words) bool {
	s.mu.Lock()
	busy := len(s.jobs) > 0 || w.number < s.order.stop
	s.mu.Unlock()
	if busy || w.said.IsZero() { // whoever typed it is done with that
		return busy
	}
	rests, err := s.on.Rests(ctx)
	return err != nil || rests < typesFor
}

// isOpen goes before the window of a place that was opened for something they said.
func isOpen(called string) string {
	return "(This computer has just opened their " + called + ". Go on there, and do not open it again.)\n"
}

// opener is the person where something of theirs is only opened. They are not asked anything.
type opener struct {
	Person
	began time.Time
}

func (o *opener) MayUse(_ context.Context, app act.App, _ bool) (bool, error) {
	return o.Uses(app), nil
}
func (o *opener) MaySee(context.Context, act.App, bool) (bool, error) { return false, nil }
func (o *opener) Still(ctx context.Context) error                     { return ctx.Err() }
func (o *opener) Waits(act.App, bool)                                 {}
func (o *opener) Did(what string) {
	o.Person.Did(Step{Agent: ThisComputer, Own: true, What: what, Took: time.Since(o.began)})
}
