package session

import (
	"context"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
)

// Stir is something new on the screen while agents work: a window that popped up, an error, or what
// the person did in between.
type Stir struct {
	App, Title string
	Screen     string // the window, as an agent reads it
	Picture    []byte // and as it looks, a JPEG, or none
}

const (
	// settled is how long after a step of an agent's own what changes is still of that.
	settled = 2 * time.Second
	// stirsEach is how often agents are told at most: each time costs them a picture.
	stirsEach = 5 * time.Second
	stirred   = "[From this computer] (Nobody says this. Something new is on their screen while you work, and it is shown here. Take it into account, and go on with what they asked. If it changes nothing, do not speak of it.)"
)

// Stirs tells the agent that is at work of something new on the screen, if it matters for what the
// person asked, as matters has it. Nobody is told while no agent works here, of what an agent did
// itself, or too often. It returns once that was said, and is whether it was.
func (s *Session) Stirs(ctx context.Context, is Stir, matters func(ctx context.Context, asked string) bool) bool {
	j, bot := s.atWorkHere()
	if j == nil || !matters(ctx, j.from.theirs) {
		return false
	}
	if again, _ := s.atWorkHere(); again != j { // it is done by now, or did something itself
		return false
	}
	s.mu.Lock()
	s.stirred = time.Now()
	s.mu.Unlock()
	w := &words{key: agents.NewKey(), text: stirred, ours: true, bot: bot, new: &is}
	if !s.lifts(w, j) {
		return false
	}
	return s.sends(ctx, w) == nil && !w.lost
}

// atWorkHere is the one agent that works here and is to be told, or none.
func (s *Session) atWorkHere() (at *job, bot string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.leave || time.Since(s.stirred) < stirsEach || time.Since(s.stepped) < settled || len(s.aloft) > 0 {
		return nil, ""
	}
	for _, j := range s.jobs {
		switch {
		case j.ended || j.last || j.bot == "" || j.from.ours:
		case j.busy || len(j.asks) > 0 || at != nil: // at it, or two of them: nobody knows whose it is
			return nil, ""
		default:
			at = j
		}
	}
	if at == nil {
		return nil, ""
	}
	return at, at.bot
}
