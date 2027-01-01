package shell

import (
	"context"
	"errors"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/session"
)

// They quit the app, and what they wait for here is looked for all the same. What stays is that alone: no window
// and no microphone, nothing of their screen, and no agent at work. Once something comes of it the app is back,
// muted, so that no agent works here unseen.

// Left is that they quit the app, and what comes of that.
type Left string

const (
	LeftQuiet Left = "quiet" // it goes on with nothing on show
	LeftOver  Left = "over"  // there is nothing to go on for, so the app is to end
)

// stopsIn is how long it waits for the server to hear that agents are to stop. Here they do at once.
const stopsIn = time.Second

func (c *choices) endsWithApp() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.EndsWithApp
}

func (c *choices) setEndsWithApp(yes bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.EndsWithApp = yes
	return c.keep()
}

// theyQuit is that they quit the app: all ends but what they wait for. It is quiet from the first moment on, so that
// nothing opens the microphone, works here or asks them while the rest ends.
func (s *Shell) theyQuit(ctx context.Context) {
	var on *session.Session
	var runs []string
	s.change(func() {
		s.leaving++
		s.turnsTo(LeftQuiet)
		s.withdraws()
		s.mute()
		s.voice(func(v *Voice) { *v = Voice{Comes: v.Comes} })
		clear(s.asks)
		s.over(func(leave) bool { return true })
		s.said, s.unsaid = time.Time{}, nil
		s.now.Talk, s.now.Kept, s.now.Right = []Entry{}, "", nil
		on, runs = s.s, s.goingOn()
	})
	s.quiet()
	s.takesBack()
	s.forgetsLater(anyOf)
	s.hear(false)
	var failed chan error
	if on != nil {
		failed = make(chan error, 1)
		told := make(chan struct{})
		go func() { defer close(told); failed <- on.Quit(ctx, runs...) }() // what it does here ends before anything is asked
		select {
		case <-told:
		case <-time.After(stopsIn):
		}
	}
	s.change(func() {
		s.leaving--
		if s.now.Left != LeftQuiet {
			return // they are back already
		}
		s.now.Talk = []Entry{}
		if !s.stays() {
			s.turnsTo(LeftOver)
		}
	})
	if s.o.Reel != nil {
		if err := s.o.Reel.Forget(); err != nil {
			s.note(Entry{Title: "Not all of it is forgotten", Text: sentence(Clean(err.Error())) + "."})
		}
	}
	if failed != nil {
		go func() {
			if err := <-failed; err != nil && ctx.Err() == nil {
				s.note(Entry{Title: "Not all of it was stopped", Text: sentence(Clean(err.Error())) + "."})
			}
		}()
	}
}

// errQuit is that a question was taken back, as they quit.
var errQuit = errors.New("they quit the app")

// withdraws takes back every question, also those that wait for their turn. The lock is held.
func (s *Shell) withdraws() {
	close(s.withdrawn)
	s.withdrawn = make(chan struct{})
	s.open, s.now.Ask = nil, nil
}

// asking gives what is closed once they quit, and an error while they do.
func (s *Shell) asking() (<-chan struct{}, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.leaving > 0 {
		return nil, errQuit
	}
	return s.withdrawn, nil
}

// gone is whether they quit since quit was given. Nil is never closed.
func gone(quit <-chan struct{}) bool {
	select {
	case <-quit:
		return true
	default:
		return false
	}
}

// away is whether they quit, and are not back.
func (s *Shell) away() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now.Left != ""
}

// isBack is that they opened the app again, or that something is to be seen there. The lock is held.
func (s *Shell) isBack() {
	if s.now.Left == LeftQuiet {
		s.turnsTo("")
	}
}

// turnsTo is how it stands with that from now on. The lock is held.
func (s *Shell) turnsTo(l Left) {
	if s.now.Left != l {
		s.now.Left = l
		close(s.turned)
		s.turned = make(chan struct{})
		s.allows() // no agent works here unseen
	}
}

// stays is whether something goes on here once they quit. The lock is held.
func (s *Shell) stays() bool {
	return s.now.Linked != nil && s.now.May && s.now.Allowed && !s.choices.endsWithApp() && s.alone.any()
}

// outlasts ends it where nothing is left to go on for: it was all found, switched off or deleted elsewhere, or
// this computer was signed out. The lock is held.
func (s *Shell) outlasts() {
	if s.leaving > 0 {
		return // what goes on is ended first (theyQuit)
	}
	if gone := s.now.Linked == nil && !s.early; s.now.Left == LeftQuiet && (gone || s.alone.known() && !s.stays()) {
		s.turnsTo(LeftOver)
	}
}

// helpsOn gives a context for a model to run in, which ends as they quit, and is an error where ctx does. What
// decides runs on, as it is asked about what they wait for. Any other is waited with until they are back: it
// takes much of the memory, and nobody talks.
func (s *Shell) helpsOn(ctx context.Context, job providers.Job) (on context.Context, done func(), err error) {
	if job == providers.Decides {
		return ctx, func() {}, ctx.Err()
	}
	for ctx.Err() == nil {
		s.mu.Lock()
		left, turned := s.now.Left != "", s.turned
		s.mu.Unlock()
		if !left {
			on, done := context.WithCancel(ctx)
			go func() {
				select {
				case <-turned:
					done()
				case <-on.Done():
				}
			}()
			return on, done, nil
		}
		select {
		case <-ctx.Done():
		case <-turned:
		}
	}
	return ctx, func() {}, ctx.Err()
}
