// Package session is a person at their computer with their team's agents. What
// they say goes out, with the window in front of them where it is about that, and
// what an agent asks of the computer is done here, each step as it comes.
package session

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// Brain is where the agents are.
type Brain interface {
	Say(ctx context.Context, w agents.Words, after int64) agents.Heard
	Decide(ctx context.Context, approval string, after int64, yes bool, reason string) agents.Heard
	Listen(ctx context.Context, after int64) agents.Heard
	Answer(ctx context.Context, look string, a agents.Answer) error
	Stop(ctx context.Context, run string) error
}

// Person is who the agents work for.
type Person interface {
	act.Person
	// Uses is whether they let agents work in an app already, and so are not
	// asked.
	Uses(app act.App) bool
	// Hears is given what comes of the chat, in order and each event once: what
	// agents say as they write it, and how each of them is done. What they ask of
	// the computer is not in it. The next event waits until it returns.
	Hears(e agents.Event)
	// Lost is that something they said in place of a yes reached nobody. Nothing
	// was done.
	Lost(said string, err error)
}

// Session is one person at one computer. Several goroutines may use it.
type Session struct {
	brain Brain
	id    string // this computer's
	on    act.Computer
	who   Person
	judge act.Judge

	hearing sync.Mutex // one event is heard at a time

	mu    sync.Mutex
	turn  *sync.Cond        // something changed that a job may wait for
	leave bool              // whether agents may use this computer
	last  int64             // the last event that was heard, by its number
	aloft map[string]*words // what was said and has not reached anyone yet, by its key
	jobs  map[string]*job   // by the run each is of, until that is over
	hands *job              // the one whose step is done now

	wall func() time.Time // the clock on the wall, which goes on while a computer sleeps
}

// New is a session at the computer with this id. It does one step at a time
// there, whichever agents work it, and may read a window meanwhile. With no judge
// the person is asked about every button that no rule knows. Agents may not use
// the computer until Allow says so.
func New(brain Brain, id string, on act.Computer, who Person, judge act.Judge) *Session {
	s := &Session{
		brain: brain, id: id, on: on, who: who, judge: judge, last: stream.Start,
		aloft: map[string]*words{}, jobs: map[string]*job{},
		wall: func() time.Time { return time.Now().Round(0) },
	}
	s.turn = sync.NewCond(&s.mu)
	return s
}

// Allow is the person letting agents use this computer, or taking that back. An
// agent at work does no more steps then, and what it had them asked is off.
func (s *Session) Allow(may bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.leave = may; may {
		return
	}
	for _, j := range s.jobs {
		j.takeBack(noLeave)
	}
}

func (s *Session) allowed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.leave
}

// words are something said, and where the person was as they said it.
type words struct {
	key, text string
	// theirs is what of it the person said, which is what a job goes by. This
	// computer tells an agent what went wrong in words of its own.
	theirs string
	ours   bool
	about  bool // whether it is about the window in front
	app    act.App
	list   screen.List // that window's, if it went along
	// done and failed are what the last run did here and was not told of.
	done   []string
	failed string

	stopped bool     // the person stopped everything before it reached anyone
	runs    []string // that it reached
}

// Say says something to the agents, and returns once each of them that it is for
// is done here, or waits for the person. about is that it seems to be about the
// window in front, which goes along then. No agent does another step before it is
// known whom it is for, and those go by it from there.
func (s *Session) Say(ctx context.Context, text string, about bool) error {
	return s.say(ctx, s.lift(&words{key: agents.NewKey(), text: text, theirs: text, about: about}))
}

// lift is that the person said something, which may be for an agent at work.
func (s *Session) lift(w *words) *words {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.aloft[w.key] = w
	return w
}

func (s *Session) say(ctx context.Context, w *words) error {
	out := agents.Words{Key: w.key, Text: w.text}
	if s.allowed() {
		out.Computer = &agents.Computer{Screen: s.shows(ctx, w)}
	}
	return s.follow(ctx, w, func(after int64) agents.Heard { return s.brain.Say(ctx, out, after) })
}

// showsIn is how long words wait for the window they are about.
const showsIn = time.Second

// shows is the window that goes along with something said, or none. Words never
// wait for the person to let an app be used, nor for an app that hangs, and go out
// also where a window is not to be shown: the agent hears why as it looks.
func (s *Session) shows(ctx context.Context, w *words) string {
	ctx, done := context.WithTimeout(ctx, showsIn)
	defer done()
	if w.app.Name == "" {
		w.app, _ = s.on.Front(ctx) // with none, a step says what is wrong
	}
	if !w.about || !s.who.Uses(w.app) {
		return ""
	}
	sight, err := act.New(s.on, s.who, s.judge, w.app, w.theirs).Look(ctx)
	if err != nil {
		return ""
	}
	w.list = sight.List
	return sight.String()
}

// Decide answers what an agent asked leave for, and does what it asks of this
// computer next.
func (s *Session) Decide(ctx context.Context, approval string, yes bool, reason string) error {
	return s.follow(ctx, nil, func(after int64) agents.Heard { return s.brain.Decide(ctx, approval, after, yes, reason) })
}

// Listen hears what comes with nothing said here, until ctx ends or the computer
// is signed out.
func (s *Session) Listen(ctx context.Context) error {
	return s.follow(ctx, nil, func(after int64) agents.Heard { return s.brain.Listen(ctx, after) })
}

// Stop ends all that agents do here, at once, and asks each of them to end.
func (s *Session) Stop(ctx context.Context) error {
	var all []error
	for _, run := range s.ends() {
		all = append(all, s.brain.Stop(ctx, run))
	}
	return errors.Join(all...)
}

// ends ends all that goes on here, and gives the runs that it was of.
func (s *Session) ends() (runs []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for run, j := range s.jobs {
		runs = append(runs, run)
		j.end()
	}
	for _, w := range s.aloft {
		w.stopped = true
	}
	return runs
}

// follow hears what comes of w, nil where nothing was said, and waits until what
// was asked of this computer meanwhile is done. Every stream begins after what was
// heard so far, on whichever stream that was: so an event that is new on one has
// nothing before it that is still to come on another, and each is taken once, in
// order.
func (s *Session) follow(ctx context.Context, w *words, open func(after int64) agents.Heard) error {
	did := &doing{}
	s.mu.Lock()
	after := s.last
	s.mu.Unlock()
	for e, err := range open(after) {
		if err != nil {
			if out := new(agents.SignedOutError); errors.As(err, &out) {
				s.ends() // the brain ended its runs already
			}
			did.fails(err)
			break
		}
		s.hear(ctx, e, w, did)
	}
	s.lost(ctx, w, did)
	err := did.wait()
	s.rests(ctx, w)
	return err
}

// rests waits until the runs that w reached have nothing left to do here. Another
// stream may have brought them that.
func (s *Session) rests(ctx context.Context, w *words) {
	if w == nil {
		return
	}
	defer context.AfterFunc(ctx, s.stir)()
	s.mu.Lock()
	defer s.mu.Unlock()
	atWork := func(run string) bool {
		j := s.jobs[run]
		return j != nil && (j.busy || len(j.asks) > 0)
	}
	for ctx.Err() == nil && slices.ContainsFunc(w.runs, atWork) {
		s.turn.Wait()
	}
}

// doing is what came of one stream and goes on here.
type doing struct {
	all sync.WaitGroup
	mu  sync.Mutex
	err error
}

func (d *doing) fails(err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.err = errors.Join(d.err, err)
}

func (d *doing) goes(f func() error) { d.all.Go(func() { d.fails(f()) }) }

func (d *doing) wait() error {
	d.all.Wait()
	return d.err
}

func (s *Session) hear(ctx context.Context, e agents.Event, w *words, did *doing) {
	s.hearing.Lock()
	defer s.hearing.Unlock()
	if s.takes(ctx, e, w, did) {
		s.who.Hears(e)
	}
}

// takes does what an event asks of this computer. It is whether the person hears
// of it.
func (s *Session) takes(ctx context.Context, e agents.Event, w *words, did *doing) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case e.Own && s.last != stream.Start: // no part of the chat
	case !e.Own && e.Seq <= s.last:
		return false // heard on another stream
	default:
		s.last = e.Seq
	}
	defer s.wake(ctx, did)

	j := s.jobs[e.RunID]
	switch is := e.Event.(type) {
	case stream.Custom:
		if a, ok := agents.AskedIn(e); ok {
			if a.DeviceID != s.id {
				return false
			}
			if j == nil {
				// One that nobody here asked: it was handed the work.
				from := words{}
				if w != nil {
					from = words{theirs: w.theirs, ours: w.ours, app: w.app}
				}
				j = s.begin(e.RunID, e.Agent, from)
			}
			j.asked(a, e)
			return false
		}
		if e.Own && is.Name == agents.Delivered && w != nil {
			s.reached(ctx, w, agents.ReachOf(is), did)
		}
	case stream.MessageConsumed:
		if j != nil {
			j.give(ask{do: func(context.Context) { j.reads(is.MessageIDs) }})
		}
	case stream.RunFinished:
		switch {
		case j == nil:
		case j.ended || is.Status != stream.StatusSucceeded:
			j.end()
			delete(s.jobs, e.RunID)
		default: // what it wrote last may still be under way
			j.give(ask{do: j.over})
		}
	}
	return true
}

func (s *Session) begin(run, agent string, from words) *job {
	j := &job{s: s, run: run, agent: agent, from: from, list: from.list, done: from.done, failed: from.failed}
	s.jobs[run] = j
	return j
}

// reached is that something said is with those it is for. An agent at work here
// goes by it before anything else is done.
func (s *Session) reached(ctx context.Context, w *words, to agents.Reach, did *doing) {
	delete(s.aloft, w.key)
	mine, whose, unclear := map[string]agents.Taken{}, map[string]bool{}, false
	for _, t := range to.To {
		whose[t.Agent] = t.RunID != ""
		switch {
		case t.RunID == "":
			unclear = unclear || t.Unanswered == ""
			continue
		case t.Steered:
			mine[t.RunID] = t
		case s.jobs[t.RunID] == nil:
			s.begin(t.RunID, t.Agent, *w)
		}
		w.runs = append(w.runs, t.RunID)
		if j := s.jobs[t.RunID]; w.stopped && j != nil {
			j.end()
			did.goes(func() error { return s.brain.Stop(ctx, t.RunID) })
		}
	}
	for run, j := range s.jobs {
		switch t := mine[run]; {
		case t.Answers:
			j.first(func(ctx context.Context) { j.answered(ctx, w) })
		case t.Steered:
			j.interrupt(func(ctx context.Context) { j.hears(ctx, w, to.MessageID) })
		case unclear: // it may be for this one
			j.interrupt(func(context.Context) { j.fails(theySpoke) })
		default:
			again := whose[j.agent]
			j.first(func(context.Context) { j.passed(w, again) })
		}
	}
}

// lost is that what was said reached nobody, if it did not. Whoever is at work
// here stops for it all the same, as it may have been a no.
func (s *Session) lost(ctx context.Context, w *words, did *doing) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w == nil || s.aloft[w.key] == nil {
		return
	}
	delete(s.aloft, w.key)
	for _, j := range s.jobs {
		j.interrupt(func(context.Context) {
			j.fails("They said " + screen.Quote(w.theirs, lineMost/2) + " meanwhile, which did not reach you.")
		})
	}
	s.wake(ctx, did)
}

// wake has every job go on that has something to do.
func (s *Session) wake(ctx context.Context, did *doing) {
	for _, j := range s.jobs {
		if len(j.asks) == 0 || j.busy {
			continue
		}
		at, halt := context.WithCancel(ctx)
		j.busy, j.halt = true, halt
		did.goes(func() error {
			defer halt()
			j.say = func(w *words) {
				did.goes(func() error {
					if err := s.say(ctx, w); err != nil && !w.ours {
						s.who.Lost(w.theirs, err)
					}
					return nil
				})
			}
			j.work(at)
			return nil
		})
	}
	s.turn.Broadcast()
}

// stir has every job look again whether it may go on.
func (s *Session) stir() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.turn.Broadcast()
}

// asks is that the person is asked something for a job, which retract takes back,
// or no longer is, where that is nil. It is taken back at once where it comes too
// late: they spoke since the step began, or took their leave back.
func (s *Session) asks(j *job, retract context.CancelCauseFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch j.retract = retract; {
	case j.spoke:
		j.takeBack(theySpoke)
	case !s.leave:
		j.takeBack(noLeave)
	}
}

func (s *Session) forget(j *job) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.jobs, j.run)
}

// next is what a job does now, once it may: nothing while something said is on
// its way to who knows whom, and a step once all that came before it in the chat
// are done, whichever job they are of. With nothing left the job rests.
func (s *Session) next(ctx context.Context, j *job) (func(context.Context), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hands == j {
		s.hands = nil
		s.turn.Broadcast()
	}
	for {
		if len(j.asks) == 0 || ctx.Err() != nil {
			if ctx.Err() != nil && !j.ended {
				delete(s.jobs, j.run)
			}
			j.asks, j.looks, j.busy = nil, nil, false
			s.turn.Broadcast()
			return nil, false
		}
		if a := j.asks[0]; len(s.aloft) == 0 && (a.step == 0 || s.free(a.step)) {
			j.asks, j.spoke = j.asks[1:], false
			if a.step > 0 {
				s.hands = j
			}
			return a.do, true
		}
		s.turn.Wait()
	}
}

// free is whether a step may be done now.
func (s *Session) free(step int64) bool {
	if s.hands != nil {
		return false
	}
	for _, j := range s.jobs {
		if slices.ContainsFunc(j.asks, func(a ask) bool { return a.step > 0 && a.step < step }) {
			return false
		}
	}
	return true
}

// What the brain takes of an answer to a look. A window is never as much as it
// takes.
const (
	doneMost = 200     // steps
	lineMost = 2 << 10 // bytes of what is said of one, or of what went wrong
)

// cut is s as the brain takes it: n bytes of it at most, and no NUL.
func cut(s string, n int) string {
	if s = strings.ReplaceAll(s, "\x00", ""); len(s) <= n {
		return s
	}
	n -= len("…")
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
