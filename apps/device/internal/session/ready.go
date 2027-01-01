package session

import (
	"context"
	"sync"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
)

// Ready is the window in front, read before it is known what they say: most of what people ask is
// about what they look at, and an agent that has to ask for it waits twice. It belongs to what they
// began to say then: who sends those words hands it on with them, and no other words get it.
type Ready struct {
	at    time.Time
	taken int                // how often leave had been taken back by then
	stop  context.CancelFunc // of the reading
	front chan struct{}      // closed once app is known
	read  chan struct{}      // closed once says is known
	over  chan struct{}      // closed once it is read and has its picture, or is not to be

	app  act.App // set by the time front is closed
	says string  // set by the time read is closed

	// These are set by the time over is closed.
	sight act.Sight
	by    *act.Worker // who read it, or none
}

const (
	// readiesIn is how long that may take. A large window takes a second or two.
	readiesIn = 5 * time.Second
	// readyFor is how old it may be as it goes along. After that it is read anew.
	readyFor = 6 * time.Second
	// picturedIn is how much longer words wait for a window that is read, for its picture: to read it
	// anew takes longer.
	picturedIn = 800 * time.Millisecond
)

// Readies reads the window in front, as they begin to say something. It is one of an app that
// agents may use, or none: they are asked nothing. It returns at once, with what Heard or Begin
// is to be given along with those words, or nil where agents may not use this computer.
func (s *Session) Readies(ctx context.Context) *Ready {
	s.mu.Lock()
	leave, taken := s.leave, s.taken
	s.mu.Unlock()
	if !leave {
		return nil
	}
	ctx, done := context.WithTimeout(ctx, readiesIn)
	r := &Ready{at: time.Now(), taken: taken, stop: done, front: make(chan struct{}), read: make(chan struct{}), over: make(chan struct{})}
	go func() {
		defer close(r.over)
		defer done()
		read := sync.OnceFunc(func() { close(r.read) })
		defer read() // also where nothing was
		app, err := s.on.Front(ctx)
		r.app = app
		close(r.front)
		if err != nil || s.worksIn(app) {
			return
		}
		by := act.New(s.on, onlooker{s.who}, s.judge, app, "")
		sight, err := by.LookThen(ctx, false, func(is act.Sight) {
			r.says = is.String()
			read()
		})
		s.took("window ready", r.at)
		if err == nil {
			r.sight, r.by = sight, by
		}
	}()
	return r
}

// Says is what the window says that was read, and whether that is known by now. It says nothing where
// it was not to be read.
func (r *Ready) Says(within time.Duration) (says string, known bool) {
	if r == nil {
		return "", true
	}
	select {
	case <-r.read: // else one that is read may be taken for one that is not
	default:
		select {
		case <-r.read:
		case <-time.After(within):
			return "", false
		}
	}
	return r.says, true
}

// pictured waits a moment more, where the picture alone is missing, and is whether it is over by then.
func (r *Ready) pictured() bool {
	select {
	case <-r.read:
	default:
		return false
	}
	select {
	case <-r.over:
		return true
	case <-time.After(picturedIn):
		return false
	}
}

// takesReady is the window that was read as they began to say this: they said it in app. It waits
// for one of that app until ctx ends, and not at all for one of another. There may be none.
func (s *Session) takesReady(ctx context.Context, r *Ready, app act.App, said string) (act.Sight, *act.Worker) {
	if r == nil {
		return act.Sight{}, nil
	}
	s.mu.Lock()
	taken := s.taken
	s.mu.Unlock()
	select {
	case <-r.front:
	case <-ctx.Done():
		r.stop()
		return act.Sight{}, nil
	}
	if r.taken != taken || r.app != app || time.Since(r.at) > readyFor {
		r.stop()
		return act.Sight{}, nil
	}
	select {
	case <-r.over:
	case <-ctx.Done():
		if !r.pictured() {
			r.stop()
			return act.Sight{}, nil
		}
	}
	if r.by == nil || !s.who.Uses(app) { // or no more, by the time it was read
		return act.Sight{}, nil
	}
	sight := r.sight.For(said)
	if sight.Picture != nil && !s.who.Sees(app) { // taken back since it was read
		sight.Picture = nil
	}
	return sight, r.by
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
