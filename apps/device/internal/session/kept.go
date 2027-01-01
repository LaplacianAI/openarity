package session

import (
	"context"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
)

// An agent waits minutes for a yes, and they may be away for hours. So a question that nobody answers is kept for
// them, and its agent is told so and ends. Once they say yes it is told to go on, and that yes is for that alone.

const (
	// awaits is what an agent is told of a question that is kept.
	awaits = "They are not there to say yes, so that was not done yet. They are asked again once they are back, and you are told if they say yes. Do not try it again or another way: tell them what waits for their yes, and end."
	// goOn is what this computer tells it then. What the question was is not in it, as a window may have said it.
	goOn = "[From this computer] They are back, and said yes to what you asked last, which nobody had answered. Look, and do that step now. Their yes is for that alone."
	// awayMost is how long a question waits for somebody who is not there. They may be back any moment.
	awayMost = 45 * time.Second
	// goodFor is how long a yes holds for its agent to do that step.
	goodFor = 10 * time.Minute
)

// Kept is a question of an agent that nobody answered. Ask puts it again. An error is that nobody answered.
type Kept struct {
	Agent string
	Ask   func(ctx context.Context) (act.Answer, error)

	bot     string
	unasked bool          // whether they may have asked nobody for that work, which what comes of their yes is then part of
	deed    *act.Question // what a yes is for; none for leave to use an app, which is kept as such
}

// given is a yes that was said later, for an agent to go by once.
type given struct {
	deed  *act.Question
	until time.Time
}

// Bots are whom this computer can tell something, by the name of each agent.
func (s *Session) Bots(of map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bots = of
}

// GoesOn has an agent go on with what they said yes to.
func (s *Session) GoesOn(ctx context.Context, k Kept) error {
	s.mu.Lock()
	delete(s.keeps, k.bot)
	if k.deed != nil {
		s.given[k.bot] = given{k.deed, s.wall().Add(goodFor)}
	}
	s.mu.Unlock()
	w := &words{key: agents.NewKey(), text: goOn, ours: true, unasked: k.unasked, bot: k.bot}
	if !s.lifts(w, nil) {
		return nil
	}
	return s.sends(ctx, w)
}

// Drops is that a question is kept no more: they said no, or it is too old.
func (s *Session) Drops(k Kept) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.keeps, k.bot)
}

// goesBy is whether they said yes to just that, since it was asked. It is good for once.
func (s *Session) goesBy(bot string, q act.Question) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, is := s.given[bot]
	if !is || !q.Same(*g.deed) {
		return false
	}
	delete(s.given, bot)
	return !s.wall().After(g.until)
}

// waitsFor is whether that is kept already, for an agent that tries it again.
func (s *Session) waitsFor(bot string, q act.Question) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	was := s.keeps[bot]
	return was != nil && q.Same(*was)
}

// keeps keeps a question that nobody answered. What comes of it is told to its agent, so there has to be a way.
func (j *job) keeps(q *act.Question, ask func(ctx context.Context) (act.Answer, error)) error {
	bot := j.s.botOf(j)
	if bot == "" || !j.s.who.Keeps(Kept{Agent: j.agent, Ask: ask, bot: bot, unasked: j.forNobody(), deed: q}) {
		return act.Held(noAnswer)
	}
	j.s.mu.Lock()
	defer j.s.mu.Unlock()
	if delete(j.s.keeps, bot); q != nil { // one at a time: it is told of what it asked last
		j.s.keeps[bot] = q
	}
	return act.Held(awaits)
}
