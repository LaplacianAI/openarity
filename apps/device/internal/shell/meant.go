package shell

import (
	"context"
	"slices"
	"strings"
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
	before, busy, asked := s.weighed, s.busy(), s.asked()
	s.weighed = known
	s.mu.Unlock()
	go func() {
		defer close(known)
		meant := asked || s.o.Meant(ctx, d.Text, busy)
		if before != nil {
			<-before
		}
		if meant {
			s.next(ctx, d)
			return
		}
		s.change(func() {
			s.now.Talk = slices.DeleteFunc(s.now.Talk, func(e Entry) bool { return e.Do == DoSay })
			s.notes(Entry{Title: "Not sent", Text: "“" + Clean(d.Text) + "” did not sound like it was for your agents.", Do: DoSay, Of: d.Text})
		})
	}()
}

// next has what they said aloud go out, and what comes after it is said after it.
func (s *Shell) next(ctx context.Context, d Does) {
	on, team, _ := s.session()
	if on == nil {
		s.does(ctx, d, true)
		return
	}
	if s.tooSoon(d.Text, d) || s.answers(d.Text, d, true) {
		return
	}
	s.change(func() { s.begins(d.Text) })
	_, sends := on.Begin(d.Text, d.ready)
	go func() { s.wentWrong(team, sends(team)) }()
}

// asked is whether an agent asked them something a moment ago. The lock is held.
func (s *Shell) asked() bool {
	for _, e := range slices.Backward(s.now.Talk) {
		if e.Kind == Agent {
			return strings.HasSuffix(strings.TrimSpace(e.Text), "?") && time.Since(s.wrote) < answersIn
		}
	}
	return false
}
