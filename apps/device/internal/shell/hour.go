package shell

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/reel"
	"github.com/LaplacianAI/openarity/apps/device/internal/session"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// usually is how much of the screen is kept before they chose, in minutes.
const usually = 10

// pastMost is how many pictures the model is asked about: each takes it time.
const pastMost = 4

// keeps is how much of the screen is kept, in minutes.
func (c *choices) keeps() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Keeps == nil {
		return usually
	}
	return *c.Keeps
}

// tellsKeeps is whether they are still to be told that it is.
func (c *choices) tellsKeeps() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.Keeps == nil
}

// toldKeeps is that they were: they put it away.
func (c *choices) toldKeeps() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.Keeps != nil {
		return nil
	}
	minutes := usually
	c.Keeps = &minutes
	return c.keep()
}

func (c *choices) setKeeps(minutes int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Keeps = &minutes
	return c.keep()
}

func (c *choices) moments() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.Moments
}

func (c *choices) setMoments(yes bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if yes && !c.Moments {
		c.momentsOn = time.Now()
	}
	c.Moments = yes
	return c.keep()
}

// momentsFrom is since when an agent is told of that which wants to know it since then: not of what was there
// before they switched it on.
func (c *choices) momentsFrom(since time.Time) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if since.Before(c.momentsOn) {
		return c.momentsOn
	}
	return since
}

// watches keeps the last while of the screen until ctx ends: while they are not muted, and of apps
// that agents may see alone.
func (s *Shell) watches(ctx context.Context) {
	if s.o.Reel == nil {
		return
	}
	if err := s.o.Reel.Keeps(time.Duration(s.choices.keeps()) * time.Minute); err != nil {
		s.notKept(err)
	}
	w := reel.Watch{Reel: s.o.Reel, On: s.on, Failed: s.notKept, Began: s.tellsOfHour, Sees: s.maySee, While: s.listening, Quick: s.quickly, Tells: s.choices.moments}
	var telling sync.WaitGroup
	defer telling.Wait()
	if s.o.Matters != nil {
		w.New = func(is reel.Shot, was string) { telling.Go(func() { s.stirs(is, was) }) }
	}
	w.Run(ctx)
	_ = s.o.Reel.Forget() // nobody could read it any more
}

// quickly is whether the screen is looked at often: while something moves there or an agent is at work, if
// agents are told what comes and goes.
func (s *Shell) quickly(moves bool) bool {
	if !s.choices.moments() {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return moves || s.busy()
}

// moments is what came and went on their screen (session.News).
type moments struct{ *Shell }

var _ session.News = moments{}

// momentsMost is how many an agent is told of with a look.
const momentsMost = 8

// mayTell is whether agents may know what came and went in an app, as things stand.
func (m moments) mayTell(app act.App) bool {
	return m.choices.moments() && m.listening() && m.maySee(app)
}

func (m moments) Since(app act.App, began, since time.Time) (lines []string, said bool) {
	if !m.mayTell(app) {
		return nil, false
	}
	all := m.o.Reel.Moments(app.Name, m.choices.momentsFrom(began), m.choices.momentsFrom(since))
	some := reel.Telling(all, momentsMost)
	for _, is := range some {
		lines, said = append(lines, is.String()), said || len(is.Came)+len(is.Went) > 0
	}
	switch more := len(all) - len(some); {
	case more == 1:
		lines = append(lines, "and one change more")
	case more > 1:
		lines = append(lines, fmt.Sprintf("and %d changes more", more))
	}
	return lines, said
}

// thenSide is how wide and high a picture of before is at most: a model takes it for a third of a large one.
const thenSide = 784

func (m moments) Then(app act.App, since time.Time, asked agents.Asked) []agents.Moment {
	some := m.o.Reel.Then(app.Name, m.choices.momentsFrom(since), asked.At, asked.From, asked.To, agents.MomentsMost)
	out := make([]agents.Moment, len(some))
	began := time.Now()
	var all sync.WaitGroup // an agent waits for them, and each takes its time
	for i, is := range some {
		all.Go(func() {
			picture, err := m.o.Reel.Picture(is.ID)
			if err == nil {
				picture, err = act.Smaller(picture, thenSide, agents.MomentMost)
			}
			switch {
			case err == nil:
				out[i] = agents.Moment{At: is.Clock(), Picture: picture}
			case !errors.Is(err, reel.ErrGone) && m.o.Took != nil: // else it is too old by now
				m.o.Took("a picture of before that was not read", time.Since(began))
			}
		})
	}
	all.Wait()
	if !m.mayTell(app) { // or no more, by now
		return nil
	}
	if out = slices.DeleteFunc(out, func(m agents.Moment) bool { return m.Picture == nil }); len(out) > 0 {
		what := "a picture"
		if len(out) > 1 {
			what = fmt.Sprintf("%d pictures", len(out))
		}
		m.change(func() {
			m.enter(Entry{Kind: Step, Who: m.named("This computer"), In: Clean(app.Name), Text: "Took " + what + " of before for your agent", MS: time.Since(began).Milliseconds()})
		})
	}
	return out
}

// tellsOfHour tells them that this is kept, as they did not ask for it, until they put that away.
func (s *Shell) tellsOfHour() {
	s.change(func() {
		if s.choices.tellsKeeps() && !slices.ContainsFunc(s.now.Talk, onceNote) {
			s.notes(Entry{Title: "What is on your screen is kept", Text: "The last ten minutes, of the apps that agents may see. It is kept on this computer, so that you can ask about it. The settings have less, more, or none of it.", Do: DoTold})
		}
	})
}

func onceNote(e Entry) bool { return e.Do == DoTold }

// putsAway takes down what they are told once, and keeps that they were.
func (s *Shell) putsAway() {
	s.change(func() { s.now.Talk = slices.DeleteFunc(s.now.Talk, onceNote) })
	s.kept(s.choices.toldKeeps())
}

func (s *Shell) notKept(err error) {
	s.note(Entry{Title: "What was on your screen is not kept", Text: sentence(Clean(err.Error())) + "."})
}

// hourNow is how that stands, as it is shown. The lock is held.
func (s *Shell) hourNow() *Hour {
	if s.o.Reel == nil {
		return nil
	}
	return &Hour{Minutes: s.choices.keeps(), Moments: s.choices.moments()}
}

// keepsFor is how much of it they want kept, in minutes. forgets has all of it gone, and it goes on.
func (s *Shell) keepsFor(text string) {
	minutes, err := strconv.Atoi(text)
	if err != nil || minutes < 0 || minutes > 60 || s.o.Reel == nil {
		return
	}
	kept := s.choices.setKeeps(minutes)
	err = s.o.Reel.Keeps(time.Duration(minutes) * time.Minute)
	s.change(func() {
		s.now.Hour = s.hourNow()
		s.now.Talk = slices.DeleteFunc(s.now.Talk, onceNote) // they chose, so they know
	})
	s.kept(kept)
	if err != nil {
		s.notKept(err)
	}
}

func (s *Shell) forgetsHour() {
	if s.o.Reel == nil {
		return
	}
	if err := s.o.Reel.Forget(); err != nil {
		s.note(Entry{Title: "Not all of it is forgotten", Text: sentence(Clean(err.Error())) + "."})
		return
	}
	s.note(Entry{Text: "What was on your screen is forgotten."})
}

// past is what was on their screen before (session.Past).
type past struct{ *Shell }

var _ session.Past = past{}

func (p past) Of(ctx context.Context, said string) (what string, picture []byte, is bool) {
	now := time.Now()
	at, is := understand.Past(said, now)
	if !is || p.o.Reel == nil {
		return "", nil, false
	}
	who := person{p.Shell, ctx}
	may := func(s reel.Shot) bool { app := act.App{Name: s.App}; return who.Uses(app) && who.Sees(app) }
	some := slices.DeleteFunc(p.o.Reel.Around(understand.Seen(said), at, math.MaxInt), func(s reel.Shot) bool { return !may(s) })
	some = some[:min(len(some), pastMost)]
	if len(some) == 0 {
		return "", nil, false
	}
	told := make([]string, len(some))
	for i, s := range some {
		told[i] = fmt.Sprintf("%s: %s, %s. In it: %s", Clean(s.App), Clean(s.Title), since(now.Sub(s.Until)), cutTo(Clean(s.Says), 200))
	}
	i, is := p.o.Which(ctx, said, told)
	if !is || !may(some[i]) { // or no more, by the time it was told
		return "", nil, false
	}
	picture, err := p.o.Reel.Picture(some[i].ID)
	if err != nil { // it is too old by now
		return "", nil, false
	}
	return fmt.Sprintf("%s, in %s, as it was %s", Clean(some[i].Title), Clean(some[i].App), since(now.Sub(some[i].Until))), picture, true
}

// since is how long ago something was, in words.
func since(d time.Duration) string {
	switch {
	case d < 90*time.Second:
		return fmt.Sprintf("%d seconds ago", int(d.Seconds()))
	case d < 90*time.Minute:
		return fmt.Sprintf("%d minutes ago", int(d.Round(time.Minute).Minutes()))
	}
	return fmt.Sprintf("%d hours ago", int(d.Round(time.Hour).Hours()))
}

func cutTo(s string, most int) string {
	if r := []rune(s); len(r) > most {
		return string(r[:most]) + "…"
	}
	return s
}

// maySee is whether agents may use an app and see it, as things stand.
func (s *Shell) maySee(app act.App) bool {
	p := person{Shell: s}
	return p.Uses(app) && p.Sees(app)
}

// listening is whether it hears them, for agents that may work here.
func (s *Shell) listening() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now.Voice != nil && s.now.Voice.On && s.now.Linked != nil && s.now.May && s.now.Allowed
}

// stirs tells an agent at work of something new on the screen, if that matters for it. It ends with
// the link that it is of.
func (s *Shell) stirs(is reel.Shot, was string) {
	on, team, _ := s.session()
	if on == nil {
		return
	}
	now := is.App + ": " + is.Title + ". " + is.Says
	on.Stirs(team, session.Stir{At: is.At, Told: func() {
		s.change(func() {
			s.enter(Entry{Kind: Step, Who: s.named("This computer"), Text: "Told your agent that something is new on the screen", MS: time.Since(is.At).Milliseconds()})
		})
	}}, func(ctx context.Context, asked string) bool {
		return s.o.Matters(ctx, asked, cutTo(was, 600), cutTo(now, 600)) && s.listening() && s.maySee(act.App{Name: is.App})
	})
}
