package shell

import (
	"context"
	"slices"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// answersIn is how long after an agent asked something whatever they say is taken as the answer.
const answersIn = 30 * time.Second

// weighs has what they said aloud go out, if it is for an agent. Else it is on show with a way to
// send it all the same. Nobody waits for that, and what they say goes out in the order they said it.
func (s *Shell) weighs(ctx context.Context, d Does) {
	if s.o.Meant == nil || d.Text == "" || d.Ask != 0 || understand.Quickly(d.Text) != understand.None {
		s.does(ctx, d, true)
		return
	}
	known := make(chan struct{})
	s.mu.Lock()
	before, busy, asked, taken := s.weighed, s.underWay(), s.asked(), s.taken
	s.weighed = known
	s.mu.Unlock()
	go func() {
		defer close(known)
		meant := asked || s.o.Meant(ctx, d.Text, busy)
		if before != nil {
			<-before
		}
		s.goes.Lock()
		defer s.goes.Unlock()
		if s.took(taken) {
			return
		}
		if meant {
			s.next(ctx, d)
			return
		}
		s.change(func() {
			s.now.Talk = slices.DeleteFunc(s.now.Talk, func(e Entry) bool { return e.Do == DoSay })
			s.notes(Entry{Title: "Not sent", Text: "“" + Clean(d.Text) + "” did not sound like it was for your agents.", Do: DoSay, Of: d.Text, Mends: d.mends})
		})
	}()
}

// next has what they said aloud go out, and what comes after it is said after it.
func (s *Shell) next(ctx context.Context, d Does) {
	if s.away() {
		return // they quit while it was weighed
	}
	on, team, _ := s.session()
	if on == nil {
		s.does(ctx, d, true)
		return
	}
	s.change(func() { s.begins(d.Text, true, d.mends...) })
	_, sends := on.Begin(d.Text, d.ready, heardAs(d.Text, d.mends))
	go func() { s.wentWrong(team, sends(team)) }()
}

// takesBack has nothing go out that is still being weighed. What went out before this returns is
// with the session, where a stop finds it.
func (s *Shell) takesBack() {
	s.goes.Lock()
	defer s.goes.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.taken++
}

// took is whether that happened since it had happened so often.
func (s *Shell) took(taken int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.taken != taken
}

// underWay is whether there is something they may turn round: what is still being weighed, what
// went out a moment ago, whose agent may not have been heard of yet, or a run, also one that
// waits. The lock is held.
func (s *Shell) underWay() bool {
	if s.weighed != nil {
		select {
		case <-s.weighed:
		default:
			return true
		}
	}
	for _, r := range s.runs {
		if r.on {
			return true
		}
	}
	return time.Since(s.said) < answersIn
}

// asked is whether an agent asked them something a moment ago, whatever was said after it. The
// lock is held.
func (s *Shell) asked() bool {
	for _, at := range s.asks {
		if time.Since(at) < answersIn {
			return true
		}
	}
	return false
}
