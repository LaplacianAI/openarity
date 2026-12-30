package session

import (
	"context"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
)

// Stir is something new on the screen while agents work: a window that popped up, an error, or what
// the person did in between.
type Stir struct {
	At   time.Time // when that was seen
	Told func()    // that its agent has it, if set
}

const (
	// settled is how long after a step of an agent's own what changes is still of that.
	settled = 2 * time.Second
	// stirsEach is how often agents are told at most: each time costs them a look.
	stirsEach = 5 * time.Second
	// isNew says nothing of what is there, which somebody else may have written: a look shows it, by
	// all the rules of one.
	isNew = "[From this computer] (Nobody says this. Something new is on their screen while you work. Look before you do the next step there, take it into account, and go on with what they asked. If it changes nothing, do not speak of it.)"
)

// Stirs tells the agent that is at work of something new on the screen, if it matters for what the
// person asked, as matters has it. Nobody is told while no agent works here, of what was done here
// itself, or too often. It returns once that run is done, or it was not said.
func (s *Session) Stirs(ctx context.Context, is Stir, matters func(ctx context.Context, asked string) bool) {
	j, _, asked := s.toTell(is.At, false)
	if j == nil || !matters(ctx, asked) {
		return
	}
	again, bot, _ := s.toTell(is.At, true)
	if again != j { // it is done by now, or did something itself
		return
	}
	if w := (&words{key: agents.NewKey(), text: isNew, ours: true, bot: bot, stir: &is}); s.lifts(w, j) {
		_ = s.sends(ctx, w) // it looks by itself sooner or later
	}
}

// toTell is the one agent that works here and is to be told of something that was seen then, or none,
// and what it was asked. takes has the next one wait, as this one is told now.
func (s *Session) toTell(at time.Time, takes bool) (j *job, bot, asked string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.leave || time.Since(s.stirred) < stirsEach || at.Before(s.stepped.Add(settled)) || len(s.aloft) > 0 {
		return nil, "", ""
	}
	for _, one := range s.jobs {
		switch {
		case one.ended || one.last:
		case one.busy || len(one.asks) > 0 || j != nil: // at it, or two of them: nobody knows whose it is
			return nil, "", ""
		default:
			j = one
		}
	}
	if j == nil || j.bot == "" || j.wish == "" {
		return nil, "", ""
	}
	if takes {
		s.stirred = time.Now()
	}
	return j, j.bot, j.wish
}

// steps notes that something was done here just now.
func (s *Session) steps() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stepped = time.Now()
}
