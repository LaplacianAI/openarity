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
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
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

// Person is who the agents work for. Several goroutines may ask them at once.
type Person interface {
	// MayUse, Ask and Did are as in act.Person.
	MayUse(ctx context.Context, app act.App) (bool, error)
	Ask(ctx context.Context, q act.Question, changed <-chan act.Question) (act.Answer, error)
	Did(what string)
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
	// NotDone is that not all of an agent's last steps were done, and that it will
	// not hear of it, as its run is over. It may have promised otherwise. why is in
	// the words an agent is told.
	NotDone(agent, why string)
}

// Mind is what the app makes by itself of something they said (understand.Mind).
type Mind interface {
	// About is whether it is about the window in front of them, which it may look at for
	// that.
	About(ctx context.Context, said string, front func(context.Context) (act.Sight, error)) bool
	// Way is how it went when they said this in an app before, or none. Keep notes how
	// it went, and with nothing that was done it forgets that.
	Way(app, said string) []act.Went
	Keep(app, said string, went []act.Went)
}

// Session is one person at one computer. Several goroutines may use it.
type Session struct {
	brain Brain
	id    string // this computer's
	on    act.Computer
	who   Person
	judge act.Judge
	mind  Mind

	hearing sync.Mutex // one event is heard at a time

	mu    sync.Mutex
	turn  *sync.Cond        // something changed that a job may wait for
	leave bool              // whether agents may use this computer
	last  int64             // the last event that was heard, by its number
	aloft map[string]*words // what was said and has not reached anyone yet, by its key
	jobs  map[string]*job   // by the run each is of, until that is over
	hands *job              // the one whose step is done now
	finds bool              // whether a stream finds out where the chat is
	stop  *stop             // that they stopped everything, and what goes on since. None is that all may
	early map[string]early  // what was heard of runs that are not known here, while words are on their way: they may have them

	wall func() time.Time // the clock on the wall, which goes on while a computer sleeps
}

// New is a session at the computer with this id. It does one step at a time
// there, whichever agents work it, and may read a window meanwhile. With no judge
// the person is asked about every button that no rule knows, and with no mind no
// window goes along with what they say. Agents may not use the computer until Allow
// says so.
func New(brain Brain, id string, on act.Computer, who Person, judge act.Judge, mind Mind) *Session {
	s := &Session{
		brain: brain, id: id, on: on, who: who, judge: judge, mind: mind, last: stream.Start,
		aloft: map[string]*words{}, jobs: map[string]*job{},
		wall: func() time.Time { return time.Now().Round(0) },
	}
	s.turn = sync.NewCond(&s.mu)
	if mind == nil {
		s.mind = understand.Mind{Window: understand.Window{Off: true}}
	}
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
	bot    string // whom this computer tells, or whose question they said it to
	first  bool   // whether they said it by themselves, and not in place of a yes
	about  bool   // whether the window in front goes along, as it seems to be about that
	here   bool   // whether they point at it themselves: the work goes on there
	in     string // the app in front as they said it
	app    act.App
	list   screen.List // that window's, if it went along
	hands  *act.Worker // that went ahead, for the run that begins with this
	// done and failed are what the last run did here and was not told of.
	done   []string
	failed string

	before  []*words // what was on its way already as they said it
	more    bool     // whether they said more while this was
	stopped bool     // the person stopped everything before it reached anyone
	lost    bool     // it reached nobody
	runs    []string // that it reached
}

// Heard is something they said to their computer, and not as the answer to a
// question that is open (understand.To). What is quick is done at once, with no
// agent, and the rest is said to them. It gives which it was: to hear nothing any
// more (understand.Mute) is for whoever listens. Agents at work are not waited for:
// it is as if they had used the trackpad, which they may at any moment.
func (s *Session) Heard(ctx context.Context, text string) (understand.Quick, error) {
	quick := understand.Quickly(text)
	switch quick {
	case understand.None:
		return quick, s.Say(ctx, text)
	case understand.Stop:
		return quick, s.Stop(ctx)
	case understand.Back:
		return quick, act.Back(ctx, s.on)
	case understand.Down, understand.Up:
		return quick, act.Scroll(ctx, s.on, quick == understand.Up)
	case understand.Mute, understand.Wait:
	}
	return quick, nil
}

// Say says something to the agents, and returns once each of them that it is for
// is done here, or waits for the person. The window in front goes along where it is
// about that. No agent does another step before it is known whom it is for, and
// those go by it from there.
func (s *Session) Say(ctx context.Context, text string) error {
	w := &words{key: agents.NewKey(), text: text, theirs: text, first: true, here: understand.Here(text)}
	s.lifts(w, nil)
	return s.sends(ctx, w)
}

// early is what was heard of a run before it was known that it has their words.
type early struct {
	read []string // the messages it read: they may be one
	over bool
}

// lifts is that something was said, and whom it is for is not known yet. What is said
// for a job, nil for none, is not, where that was stopped since. The job is still there
// as it is, so that a stop finds one of the two.
func (s *Session) lifts(w *words, j *job) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if j != nil && j.ended {
		return false
	}
	for _, b := range s.aloft {
		b.more = true
		w.before = append(w.before, b)
	}
	s.aloft[w.key] = w
	return true
}

// sends has what was lifted reach its agents, and follows what comes of it.
func (s *Session) sends(ctx context.Context, w *words) error {
	out := agents.Words{Key: w.key, Text: w.text}
	if out.Notice = w.ours; w.ours {
		out.BotID = w.bot
	} else {
		out.With = w.bot
	}
	if window := s.shows(ctx, w); s.allowed() {
		out.Computer = &agents.Computer{Screen: window}
	}
	return s.follow(ctx, w, func(after int64) agents.Heard { return s.brain.Say(ctx, out, after) })
}

const (
	// showsIn is how long words wait for the window they are about, and aheadIn how
	// much of that is for a way that is known.
	showsIn = time.Second
	aheadIn = 600 * time.Millisecond
)

// shows is the window that goes along with something said, or none, and what was done
// ahead of it. Words never wait for the person to let an app be used, nor for an app
// that hangs, and go out also where a window is not to be shown: the agent hears why
// as it looks.
func (s *Session) shows(ctx context.Context, w *words) string {
	if !s.allowed() {
		return ""
	}
	ctx, done := context.WithTimeout(ctx, showsIn)
	defer done()
	if w.app.Name == "" {
		w.app, _ = s.on.Front(ctx) // with none, a step says what is wrong
	}
	if w.in = w.app.Name; !w.first || s.worksIn(w.app) {
		return ""
	}
	did := s.ahead(ctx, w)
	looks := w.hands
	if looks == nil {
		looks = act.New(s.on, onlooker{s.who}, s.judge, w.app, w.theirs)
		if !s.mind.About(ctx, w.theirs, looks.Glance) {
			return ""
		}
	}
	sight, err := looks.Look(ctx)
	if w.app = looks.App(); err != nil {
		return did
	}
	w.about, w.list = true, sight.List
	return did + sight.String()
}

// ahead goes the way that this went the last time, before any agent has what they
// said. It goes on from there then, with one look less, and is told what was done. The
// way is forgotten as it is gone, and known again once all of it ended well: what they
// stop, or put right, may be just that.
func (s *Session) ahead(ctx context.Context, w *words) string {
	way := s.mind.Way(w.in, w.theirs)
	if len(way) == 0 || !s.idle() {
		return ""
	}
	ctx, done := context.WithTimeout(ctx, aheadIn)
	defer done()
	hands := act.New(s.on, goer{onlooker{s.who}, s, w}, s.judge, w.app, w.theirs)
	did, _ := hands.Again(ctx, way) // why it went no further shows in the window
	if len(did) == 0 {
		return ""
	}
	s.mind.Keep(w.in, w.theirs, nil)
	w.hands = hands
	return "Done already, as it went the last time:\n- " + strings.Join(did, "\n- ") + "\n"
}

// idle is whether no agent does anything here, and nothing else that they said is on
// its way.
func (s *Session) idle() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.jobs) == 0 && len(s.aloft) == 1
}

// worksIn is whether an agent is at work in an app. It sees that window by itself,
// and what they say then is for the work that goes on.
func (s *Session) worksIn(app act.App) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.jobs {
		if j.app == app && app.Name != "" && !j.ended {
			return true
		}
	}
	return false
}

// Decide answers what an agent asked leave for, and does what it asks of this
// computer next.
func (s *Session) Decide(ctx context.Context, approval string, yes bool, reason string) error {
	s.mu.Lock()
	s.stop.decides(approval)
	s.mu.Unlock()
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

// ends ends all that goes on here, and gives the runs that still go on elsewhere.
func (s *Session) ends() (runs []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for run, j := range s.jobs {
		if s.quits(j) {
			runs = append(runs, run)
		}
	}
	for _, w := range s.aloft {
		w.stopped = true
	}
	s.stop = newStop()
	s.turn.Broadcast()
	return runs
}

// quits ends a job, and is whether its run still goes on elsewhere.
func (s *Session) quits(j *job) bool {
	if j.end(); j.last {
		delete(s.jobs, j.run)
	}
	return !j.last
}

// follow hears what comes of w, nil where nothing was said, and waits until what
// was asked of this computer meanwhile is done. Every stream begins after what was
// heard so far, on whichever stream that was: so an event that is new on one has
// nothing before it that is still to come on another, and each is taken once, in
// order.
func (s *Session) follow(ctx context.Context, w *words, open func(after int64) agents.Heard) error {
	did := &doing{}
	for e, err := range open(s.where(ctx)) {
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
	s.mu.Lock()
	s.finds = false
	s.wake(ctx, did)
	s.mu.Unlock()
	err := did.wait()
	s.rests(ctx, w)
	return err
}

// findsIn is how long a stream waits for another to find out where the chat is.
const findsIn = 2 * time.Second

// where is up to where the chat was heard, and so where a stream begins. The first
// of all finds that out: two that began at a guess would each miss what the other
// takes for heard.
func (s *Session) where(ctx context.Context) int64 {
	ctx, done := context.WithTimeout(ctx, findsIn)
	defer done()
	defer context.AfterFunc(ctx, s.stir)()
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.last == stream.Start && s.finds && ctx.Err() == nil {
		s.turn.Wait()
	}
	s.finds = s.last == stream.Start
	return s.last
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
	case stream.RunStarted:
		s.stop.begins(e.RunID, is.ParentRunID)
	case stream.ApprovalDecided: // which comes before anything its run does by that
		s.decided(is, e)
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
				s.settles(ctx, did)
			}
			j.asked(a, e)
			return false
		}
		if e.Own && is.Name == agents.Delivered && w != nil {
			s.reached(ctx, w, agents.ReachOf(is), did)
		}
	case stream.MessageConsumed:
		if j == nil {
			s.hearsOf(e.RunID, early{read: is.MessageIDs})
			break
		}
		j.give(ask{do: func(context.Context) { j.reads(is.MessageIDs) }})
	case stream.RunFinished:
		switch {
		case j == nil:
			s.hearsOf(e.RunID, early{over: true})
		case j.ended || is.Status != stream.StatusSucceeded:
			j.end()
			delete(s.jobs, e.RunID)
		default: // what it wrote last may still be under way
			j.last = true
			j.give(ask{do: j.over})
		}
	}
	return true
}

// hearsOf notes what is heard of a run that is not known here, while words are on
// their way that it may have.
func (s *Session) hearsOf(run string, now early) {
	if len(s.aloft) == 0 {
		return
	}
	if s.early == nil {
		s.early = map[string]early{}
	}
	before := s.early[run]
	s.early[run] = early{append(before.read, now.read...), before.over || now.over}
}

func (s *Session) begin(run, agent string, from words) *job {
	j := &job{s: s, run: run, agent: agent, app: from.app}
	j.begins(&from)
	s.jobs[run] = j
	return j
}

// stopIn is how long a run is asked to end: also as what they said is given up, and
// so nobody waits for that long.
const stopIn = 5 * time.Second

// stops ends a job, and asks its run to end.
func (s *Session) stops(ctx context.Context, j *job, did *doing) {
	if !s.quits(j) {
		return
	}
	did.goes(func() error {
		ctx, done := context.WithTimeout(context.WithoutCancel(ctx), stopIn)
		defer done()
		return s.brain.Stop(ctx, j.run)
	})
}

// settles stops what asks for something here and may not since they stopped everything.
// While something they say is on its way that is not known, and no step is done.
func (s *Session) settles(ctx context.Context, did *doing) {
	if len(s.aloft) > 0 {
		return
	}
	s.early = nil
	for run, j := range s.jobs {
		if s.stop.holds(run) && !j.ended {
			s.stops(ctx, j, did)
			did.goes(func() error { s.who.NotDone(j.agent, halted); return nil })
		}
	}
}

// decided is that a request was answered, and its run goes on. Where they did that
// here since a stop, it goes by something new. So does the one that a part asked for,
// whichever that is.
func (s *Session) decided(is stream.ApprovalDecided, e agents.Event) {
	switch {
	case s.stop == nil, !s.stop.decided[is.ApprovalID], is.Decision != "approved" && is.Decision != "denied":
	case e.Part:
		s.stop = nil
	default:
		s.stop.reaches(e.RunID)
	}
}

// reached is that something said is with those it is for. An agent at work here
// goes by it before anything else is done.
func (s *Session) reached(ctx context.Context, w *words, to agents.Reach, did *doing) {
	delete(s.aloft, w.key)
	mine, whose, unclear := map[string]agents.Taken{}, map[string]bool{}, false
	for _, t := range to.To {
		if whose[t.Agent] = t.RunID != ""; t.RunID == "" {
			unclear = unclear || t.Unanswered == ""
			continue
		}
		if w.runs = append(w.runs, t.RunID); !w.stopped {
			s.stop.reaches(t.RunID)
		}
		if s.early[t.RunID].over { // before it was known that it has them
			continue
		}
		j := s.jobs[t.RunID]
		switch {
		case j == nil && !t.Steered:
			j = s.begin(t.RunID, t.Agent, *w)
			w.hands = nil // they are for one
		case j == nil: // at work since before this program was, or since words that are on their way still
			j = s.begin(t.RunID, t.Agent, words{})
			fallthrough
		default: // or its first step came before this, on another stream
			mine[t.RunID] = t
		}
		if j.bot = t.BotID; w.stopped {
			s.stops(ctx, j, did)
		}
	}
	switch {
	case w.stopped, w.ours, s.stop == nil:
	case unclear: // and any may be the one it is with
		s.stop = nil
	case len(w.runs) > 0:
		s.stop.anew = true
	}
	// Nobody takes a notice where its agent has no model, say, or no budget left.
	w.lost = w.ours && !unclear && len(w.runs) == 0
	for run, j := range s.jobs {
		message := to.MessageID
		if slices.Contains(s.early[run].read, message) {
			message = ""
		}
		switch t := mine[run]; {
		case t.Answers:
			j.first(func(ctx context.Context) { j.answered(ctx, w) })
		case t.Steered && w.ours: // they said nothing, and are asked what they are asked
			j.first(func(ctx context.Context) { j.hears(ctx, w, message) })
		case t.Steered:
			j.interrupt(func(ctx context.Context) { j.hears(ctx, w, message) })
		case t.RunID != "":
			from := *w
			j.app, w.hands = w.app, nil
			j.news = slices.Insert(j.news, 0, func(context.Context) { j.begins(&from) }) // whatever else is known by now came after it
		case unclear && !w.ours: // it may be for this one
			j.interrupt(func(context.Context) { j.fails(theySpoke) })
		default:
			again := whose[j.agent]
			j.first(func(context.Context) { j.passed(w, again) })
		}
	}
	s.settles(ctx, did)
}

// lost is that what was said reached nobody, if it did not. Whoever is at work here
// stops for it all the same, as it may have been a no, and so does whoever gets what
// they said before that.
func (s *Session) lost(ctx context.Context, w *words, did *doing) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w == nil || s.aloft[w.key] == nil {
		return
	}
	delete(s.aloft, w.key)
	s.settles(ctx, did)
	if w.lost = true; w.ours {
		return
	}
	why := "They said " + screen.Quote(w.theirs, lineMost/2) + " meanwhile, which did not reach you."
	for _, b := range w.before {
		if s.aloft[b.key] != nil {
			b.failed = strings.TrimSpace(b.failed + " " + why)
		}
	}
	for _, j := range s.jobs {
		j.interrupt(func(context.Context) { j.fails(why) })
	}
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
				if !s.lifts(w, j) {
					return
				}
				did.goes(func() error {
					err := s.sends(ctx, w)
					switch {
					case !w.lost:
						return err
					case w.ours:
						s.who.NotDone(j.agent, w.failed)
					default:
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

func (s *Session) botOf(j *job) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return j.bot
}

// sleeps gives how long this computer slept since.
func (s *Session) sleeps() func() time.Duration {
	began, on := time.Now(), s.wall() // the first of them stands still as it does
	return func() time.Duration { return s.wall().Sub(on) - time.Since(began) }
}

// next is what a job does now, once it may: nothing while something said is on
// its way to who knows whom, and a step once all that came before it in the chat
// are done, whichever job they are of. With nothing left the job rests. Where what
// brought all this is over, a step fails by that, and the rest still has to be
// noted, or told.
func (s *Session) next(ctx context.Context, j *job) (func(context.Context), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if j.w != nil {
		j.app = j.w.App()
	}
	if s.hands == j {
		s.hands = nil
		s.turn.Broadcast()
	}
	for {
		over := ctx.Err() != nil
		switch {
		case len(j.asks) == 0:
			if j.last { // and over with this
				delete(s.jobs, j.run)
			}
			j.looks, j.busy = nil, false
			s.turn.Broadcast()
			return nil, false
		case !over && len(s.aloft) > 0:
		case len(j.news) > 0:
			do := j.news[0]
			j.news, j.spoke = j.news[1:], false
			return do, true
		case over || j.asks[0].step == 0 || s.free(j.asks[0].step):
			a := j.asks[0]
			if j.asks = j.asks[1:]; a.step > 0 && !over { // else it does nothing, and another may have them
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
