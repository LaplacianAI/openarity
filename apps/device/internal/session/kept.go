package session

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
)

// An agent waits minutes for a yes, and they may be away for hours. So a question that nobody answers is kept for
// them, and its agent is told so and ends. Once they say yes it is told to go on, and that yes is for that alone.
// What is kept is in Session.keeps and nowhere else, so whatever ends it ends all of it.

const (
	// awaits is what an agent is told of a question that is kept.
	awaits = "They are not there to say yes, so that was not done yet. They are asked again once they are back, and you are told if they say yes. Do not try it again or another way: tell them what waits for their yes, and end."
	// goOn is what this computer tells it then, and goOnIn where it asked to use an app. What the question was is not
	// in them, as a window may have said it.
	goOn   = "[From this computer] They are back, and said yes to what you asked last, which nobody had answered. Look, and do that step now. Their yes is for that alone."
	goOnIn = "[From this computer] They are back, and let you use the app that you asked for last, which nobody had answered. Look, and go on."
	// untold is what they hear where their yes does not reach its agent, and noTaker where nobody takes it.
	untold  = "Your yes has not reached your agent yet. It is told again for some minutes."
	noTaker = "You said yes, and nobody could go on with it."

	// awayMost is how long a question waits for somebody who is not there. They may be back any moment.
	awayMost = 45 * time.Second
	// goodFor is how long a yes holds for its agent to do that step, and how long it may take to reach it.
	goodFor = 10 * time.Minute
	// keptFor is how long a question is worth asking, and tellsAgain how often a yes is sent that reached nobody.
	keptFor    = 24 * time.Hour
	tellsAgain = 30 * time.Second
	// restsFor is how long it is before they are asked again, where they said something else to it.
	restsFor = 5 * time.Minute
)

// Kept is a question of an agent that nobody answered. There is one of each at most, the newest.
type Kept struct {
	Agent string

	bot     string
	at      time.Time    // when nobody had answered it
	unasked bool         // whether they may have asked nobody for that work, which what comes of their yes is then part of
	deed    act.Question // what a yes is for
	app     string       // or the app that it asked to use, and a yes to that is kept as such
	sees    bool         // whether it asked to see that
	ask     func(ctx context.Context, k *Kept) (act.Answer, error)
	rests   time.Time // until when they are not asked
	yes     time.Time // when they said yes, until its agent knows
	sending bool      // whether its agent is being told of that just now
	gaveWay bool      // whether another took its place meanwhile
}

// same is whether an answer to one of them is one to the other.
func (k *Kept) same(o *Kept) bool {
	return k.deed.Same(o.deed) || k.app != "" && k.app == o.app && k.sees == o.sees
}

// why is what they are told where nothing comes of it.
func (k *Kept) why() string {
	if k.yes.IsZero() {
		return noAnswer
	}
	return noTaker
}

// given is a yes that was said later, for an agent to go by once.
type given struct {
	deed  act.Question
	until time.Time
}

// Bots are whom this computer can tell something, by the name of each agent.
func (s *Session) Bots(of map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bots = of
}

// Next is the oldest question to ask them again, or none. What is too old is over, and they are told.
func (s *Session) Next() (next *Kept) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for bot, k := range s.keeps {
		switch {
		case k.sending, s.wall().Before(k.rests):
		case s.old(k):
			delete(s.keeps, bot)
			go s.who.NotDone(k.Agent, k.why())
		case k.yes.IsZero() && (next == nil || k.at.Before(next.at)):
			next = k
		}
	}
	return next
}

// Keeps is whether a question waits for them still.
func (s *Session) Keeps(k *Kept) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.has(k)
}

// has is Keeps with the lock held.
func (s *Session) has(k *Kept) bool { return s.keeps[k.bot] == k && !s.old(k) }

func (s *Session) old(k *Kept) bool { return s.wall().Sub(k.at) > keptFor }

// AsksAgain puts a question once more. An error is that nobody answered, and it is kept. So it is where they say
// something else: that is no no, and they may have said it before they saw the question. An answer to what is kept no
// more, as they stopped everything a moment ago, is no yes.
func (s *Session) AsksAgain(ctx context.Context, k *Kept) (act.Answer, error) {
	ctx, other := Asking(ctx)
	a, err := k.ask(ctx, k)
	if err != nil {
		return act.Answer{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case !s.has(k):
		a.Yes = false
	case a.Said != "", other():
		k.rests = s.wall().Add(restsFor)
	case a.Yes:
		k.yes = s.wall()
	default:
		delete(s.keeps, k.bot)
	}
	return a, nil
}

type otherKey struct{}

// Asking gives a context to ask something in, and whether they said something else to it (Other).
func Asking(ctx context.Context) (asks context.Context, other func() bool) {
	var is atomic.Bool
	return context.WithValue(ctx, otherKey{}, &is), is.Load
}

// Other is that they said something else to a question that ctx is of, and it was neither a yes nor a no. It is for
// one whose answer cannot tell (act.Person.MayUse, MaySee).
func Other(ctx context.Context) {
	if is, ok := ctx.Value(otherKey{}).(*atomic.Bool); ok {
		is.Store(true)
	}
}

// GoesOn has an agent go on with what they said yes to. It is told once more where that does not reach it. After a
// while the yes is too old for that, and they are asked again.
func (s *Session) GoesOn(ctx context.Context, k *Kept) error {
	key := agents.NewKey() // the same each time: it may have reached it after all
	for first := true; ; first = false {
		lost, err := s.tellsOn(ctx, k, key)
		if !lost {
			return err
		}
		if first {
			s.who.NotDone(k.Agent, untold)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(tellsAgain):
		}
	}
}

// tellsOn tells it once. lost is that it may not have heard of it, and is to be told again. Until it is known to have,
// the question is kept: they may answer the same live meanwhile, or a run that did hear of it go by the yes, and then
// nobody is told again.
func (s *Session) tellsOn(ctx context.Context, k *Kept, key string) (lost bool, err error) {
	w := &words{key: key, text: goOn, ours: true, unasked: k.unasked, bot: k.bot, yesTo: k}
	s.mu.Lock()
	switch {
	case !s.has(k) || k.yes.IsZero():
		s.mu.Unlock()
		return false, nil
	case s.wall().Sub(k.yes) > goodFor:
		k.yes = time.Time{}
		s.takesYes(k)
		s.mu.Unlock()
		return false, nil
	case k.app != "":
		w.text = goOnIn
	default:
		s.given[k.bot] = given{k.deed, s.wall().Add(goodFor)}
	}
	k.sending = true
	s.raises(w) // with the same lock, so that a stop finds one of the two
	s.mu.Unlock()

	err = s.sends(ctx, w)
	s.mu.Lock()
	defer s.mu.Unlock()
	k.sending = false
	switch {
	case !w.lost:
		return false, err
	case s.keeps[k.bot] != k:
		if k.gaveWay && !s.order.ended(w.number) {
			go s.who.NotDone(k.Agent, k.why())
		}
		return false, nil
	case err == nil: // it was heard, and nobody takes it
		s.drops(k)
		s.takesYes(k)
		go s.who.NotDone(k.Agent, noTaker)
		return false, nil
	}
	return true, nil
}

// drops is that a question is kept no more, where no other took its place. The lock is held.
func (s *Session) drops(k *Kept) {
	if s.keeps[k.bot] == k {
		delete(s.keeps, k.bot)
	}
}

// takesYes is that nothing goes by a yes to it any more. The lock is held.
func (s *Session) takesYes(k *Kept) {
	if g, is := s.given[k.bot]; is && g.deed.Same(k.deed) {
		delete(s.given, k.bot)
	}
}

// goesBy is whether they said yes to just that, since it was asked. It is good for once.
func (s *Session) goesBy(bot string, q act.Question) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, is := s.given[bot]
	if !is || !q.Same(g.deed) {
		return false
	}
	delete(s.given, bot)
	if s.wall().After(g.until) {
		return false
	}
	if k := s.keeps[bot]; k != nil && q.Same(k.deed) { // it heard of the yes, whatever became of the answer
		delete(s.keeps, bot)
	}
	return true
}

// waitsFor is whether that is kept already, for an agent that tries it again.
func (s *Session) waitsFor(bot string, q act.Question) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.keeps[bot]
	return k != nil && q.Same(k.deed)
}

// settled is that they answered its agent just now, so what is kept of the same is over, and a yes that it has yet to
// go by: it would be done twice.
func (s *Session) settled(bot string, by ...Kept) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, is := s.given[bot]
	for _, a := range by {
		if k := s.keeps[bot]; k != nil && k.same(&a) {
			delete(s.keeps, bot)
		}
		if is && g.deed.Same(a.deed) {
			delete(s.given, bot)
		}
	}
}

// keeps keeps a question that nobody answered, in place of the one before it. What comes of it is told to its agent,
// so there has to be a way.
func (j *job) keeps(bot string, k *Kept) error {
	s := j.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if bot == "" || j.ended {
		return act.Held(noAnswer)
	}
	k.Agent, k.bot, k.unasked, k.at = j.agent, bot, j.unasked, s.wall()
	if was := s.keeps[bot]; was != nil && !was.same(k) {
		if was.gaveWay = true; !was.sending { // else it is known soon what becomes of it
			go s.who.NotDone(was.Agent, was.why())
		}
		s.takesYes(was)
	}
	s.keeps[bot] = k
	return act.Held(awaits)
}
