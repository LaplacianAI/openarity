package session

import (
	"context"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
)

// readied is the window in front, read before it is known what they say: most of what people ask is
// about what they look at, and an agent that has to ask for it waits twice.
type readied struct {
	at   time.Time
	over chan struct{} // closed once it is read, or is not to be

	// These are set by then.
	app   act.App
	sight act.Sight
	by    *act.Worker // who read it, or none
}

const (
	// readiesIn is how long that may take. A large window takes a second or two.
	readiesIn = 5 * time.Second
	// readyFor is how old it may be as it goes along. After that it is read anew.
	readyFor = 6 * time.Second
)

// Readies reads the window in front, as they begin to say something. It is one of an app that
// agents may use, or none: they are asked nothing. It returns at once.
func (s *Session) Readies(ctx context.Context) {
	r := &readied{at: time.Now(), over: make(chan struct{})}
	s.mu.Lock()
	if !s.leave {
		s.mu.Unlock()
		return
	}
	s.ready = r
	s.mu.Unlock()
	go func() {
		defer close(r.over)
		ctx, done := context.WithTimeout(ctx, readiesIn)
		defer done()
		app, err := s.on.Front(ctx)
		if err != nil || s.worksIn(app) {
			return
		}
		by := act.New(s.on, onlooker{s.who}, s.judge, app, "")
		sight, err := by.Look(ctx, false)
		s.took("window ready", r.at)
		if err == nil {
			r.app, r.sight, r.by = app, sight, by
		}
	}()
}

// takesReady is the window that was read as they began to say this, once: they said it in app. It
// waits for that until ctx ends. There may be none.
func (s *Session) takesReady(ctx context.Context, app act.App, said string) (act.Sight, *act.Worker) {
	s.mu.Lock()
	r := s.ready
	s.ready = nil
	s.mu.Unlock()
	if r == nil {
		return act.Sight{}, nil
	}
	select {
	case <-r.over:
	case <-ctx.Done():
		return act.Sight{}, nil
	}
	if r.by == nil || r.app != app || time.Since(r.at) > readyFor || !s.who.Uses(app) {
		return act.Sight{}, nil
	}
	return r.sight.For(said), r.by
}

// Times is told how long the parts of an answer take, by a name of each: nothing of what was said
// or seen.
func (s *Session) Times(told func(what string, took time.Duration)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.times = told
}

func (s *Session) took(what string, since time.Time) {
	s.mu.Lock()
	told := s.times
	s.mu.Unlock()
	if told != nil {
		told(what, time.Since(since))
	}
}
