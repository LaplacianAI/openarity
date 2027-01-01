// Package session is a person at their computer with their team's agents. What
// they say goes out, with the window in front of them where it is about that, and
// what an agent asks of the computer is done here, each step as it comes.
package session

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
	spoken "github.com/LaplacianAI/openarity/apps/device/internal/words"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// Brain is where the agents are.
type Brain interface {
	Say(ctx context.Context, w agents.Words, after int64) agents.Heard
	Decide(ctx context.Context, approval string, after int64, yes bool, reason string) agents.Heard
	Listen(ctx context.Context, after int64) agents.Heard
	Answer(ctx context.Context, look string, a agents.Answer) error
	Stop(ctx context.Context, run string) error
	StopBehind(ctx context.Context, run string, n int32) error
}

// Person is who the agents work for. Several goroutines may ask them at once.
type Person interface {
	// MayUse and Ask are as in act.Person. The first is for an agent that wants to
	// work in an app.
	MayUse(ctx context.Context, agent string, app act.App, bare bool) (bool, error)
	// MaySee, Sees, NoPictures, Waits and Aims are as in act.Person too.
	MaySee(ctx context.Context, agent string, app act.App, bare bool) (bool, error)
	Sees(app act.App) bool
	NoPictures()
	Waits(agent string, app act.App, yes bool)
	Aims(m act.Mouse)
	Ask(ctx context.Context, q act.Question, changed <-chan act.Question) (act.Answer, error)
	// Does is what an agent does here from now on, or, with no words, that this is over.
	// Did is what it has done. One step brings both, or the first alone where nothing
	// came of it.
	Does(s Step)
	// Comes is that a run they may have asked nobody for is here, before it is looked whether it may do anything.
	Comes()
	Did(s Step)
	// Uses is whether they let agents work in an app already, and so are not
	// asked.
	Uses(app act.App) bool
	// Hears is given what comes of the chat, in order and each event once: what
	// agents say as they write it, and how each of them is done. What they ask of
	// the computer is not in it. The next event waits until it returns.
	Hears(e agents.Event)
	// Reaches is which runs have something they said, and so answer it, and when they said it
	// aloud: that is no time where they typed it. It comes as soon as that is known. Some of a
	// run may have been heard before.
	Reaches(runs []string, said time.Time)
	// Lost is that something they said in place of a yes reached nobody. Nothing
	// was done.
	Lost(said string, err error)
	// NotDone is that not all of an agent's last steps were done, and that it will
	// not hear of it, as its run is over. It may have promised otherwise. why is in
	// the words an agent is told.
	NotDone(agent, why string)
	// There is whether somebody is at the computer, as far as it can tell.
	There() bool
}

// Step is something an agent does at this computer.
type Step struct {
	Agent, App string
	What       string        // in words for the person: "Presses “Reply”", and "Pressed “Reply”" once it is done
	Took       time.Duration // until it was done, without the time the person took to answer
	Opened     act.Home      // the place that it opened, if it did
	Own        bool          // no agent did it, but this computer by itself (ThisComputer)
	// Said is what they said that it is for, and Turn which of all they said that was. There is none
	// where that is not known, as after they said more to an agent at work.
	Said string
	Turn int
}

// Mind tells whether something they said is about the window in front of them, which it
// may look at for that (understand.Window).
type Mind interface {
	About(ctx context.Context, said string, front func(context.Context) (act.Sight, error)) bool
}

// Session is one person at one computer. Several goroutines may use it.
type Session struct {
	brain Brain
	id    string // this computer's
	on    act.Computer
	who   Person
	judge act.Judge
	mind  Mind
	homes Homes // or none
	alone alone // what was opened last with no agent
	past  Past  // or none
	news  News  // or none
	// stepped is when an agent did something here last, and stirred when one was told of something
	// new (Stirs).
	stepped, stirred time.Time
	times            func(what string, took time.Duration)

	hearing sync.Mutex // one event is heard at a time

	mu     sync.Mutex
	turn   *sync.Cond        // something changed that a job may wait for
	leave  bool              // whether agents may use this computer
	taken  int               // how often that was taken back
	last   int64             // the last event that was heard, by its number
	aloft  map[string]*words // what was said and has not reached anyone yet, by its key
	halves map[string]*words // the first words, by their key, of what they still say
	many   int               // how much was said so far
	lines  []line            // what they said, the last linesMost, for any of it to be taken back
	jobs   map[string]*job   // by the run each is of, until that is over
	hands  *job              // the one whose step is done now
	knows  *act.Worker       // the first there was, which all share what they know of the screen with
	named  []string          // what whoever listens was told last (Names)
	finds  bool              // whether a stream finds out where the chat is
	early  map[string]early  // what was heard of runs that are not known here, while words are on their way: they may have them
	order  *order            // what came after what
	// Of each bot: what of it waits for their yes, and the yes that it goes by. bots are by the names of agents.
	keeps map[string]*Kept
	given map[string]given
	bots  map[string]string
	why   string // what an agent is told of the last words that got lost

	wall func() time.Time // the clock on the wall, which goes on while a computer sleeps
}

// New is a session at the computer with this id. It does one step at a time
// there, whichever agents work it, and may read a window meanwhile. With no judge
// the person is asked about every button that no rule knows. With no mind a window
// goes along only with what they say aloud, as it was read while they talked
// (Readies). Agents may not use the computer until Allow says so.
func New(brain Brain, id string, on act.Computer, who Person, judge act.Judge, mind Mind) *Session {
	s := &Session{
		brain: brain, id: id, on: on, who: who, judge: judge, mind: mind, last: stream.Start,
		aloft: map[string]*words{}, halves: map[string]*words{}, jobs: map[string]*job{}, order: newOrder(),
		keeps: map[string]*Kept{}, given: map[string]given{},
		wall: func() time.Time { return time.Now().Round(0) },
	}
	s.turn = sync.NewCond(&s.mu)
	if mind == nil {
		s.mind = understand.Window{Off: true}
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
	s.taken++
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
	theirs  string
	heard   string    // the same as it was heard, where a name in it is written otherwise (HeardAs)
	said    time.Time // when they said it aloud, or none where they typed it
	ours    bool
	unasked bool   // of ours: whether it has work go on that no words of theirs led to
	yesTo   *Kept  // of ours: the question that it tells their yes to
	bot     string // whom this computer tells, or whose question they said it to
	instead bool   // whether it stands for what was heard otherwise (Meant)
	wrong   string // and what that was
	first   bool   // whether they said it by themselves, and not in place of a yes
	about   bool   // whether the window in front goes along, as it seems to be about that
	here    bool   // whether they point at it themselves: the work goes on there
	app     act.App
	list    screen.List // that window's, if it went along
	saw     *act.Worker // and who took its picture, if one did
	echo    bool        // whether it only names what stands in the window (act.Said)
	// uttered is what of theirs this is, or, where this computer says it, what it is for. Every run
	// that works at it holds the same.
	uttered []*act.Said
	ready   *Ready // the window read as they began to say it, or none
	opened  string // what of theirs this computer opened for it, as they call it
	stir    *Stir  // that something is new on the screen, where this computer says that
	// done and failed are what the last run did here and was not told of.
	done   []string
	failed string

	on     *words   // the first words of the same, which are out already
	more   bool     // of first words: that the rest came
	number int      // of the time they were said in
	nth    int      // which of all that was said
	lost   bool     // it reached nobody
	runs   []string // that it reached
}

// turn is which of all they said this is. The rest of something has that of its first words.
func (w *words) turn() int {
	if w.on != nil {
		return w.on.nth
	}
	return w.nth
}

// Heard is something they said to their computer, and not as the answer to a
// question that is open (understand.To). What is quick is done at once, with no
// agent, and the rest is said to them. It gives which it was: to hear nothing any
// more (understand.Mute) is for whoever listens. Agents at work are not waited for:
// it is as if they had used the trackpad, which they may at any moment. aloud is that they did
// not type it.
func (s *Session) Heard(ctx context.Context, text string, aloud bool, with ...With) (understand.Quick, error) {
	quick := understand.Quickly(text)
	switch quick {
	case understand.None:
		return quick, s.says(ctx, text, agents.NewKey(), act.App{}, aloud, with...)
	case understand.Stop:
		return quick, s.Stop(ctx)
	case understand.Back:
		defer s.steps()
		return quick, act.Back(ctx, s.on)
	case understand.Down, understand.Up:
		defer s.steps()
		return quick, act.Scroll(ctx, s.on, quick == understand.Up)
	case understand.Mute, understand.Wait:
	}
	return quick, nil
}

// With is what goes along with something they said: the window that Readies gave as they began, or
// HeardAs.
type With interface{ goesWith(w *words) }

// HeardAs is that a line was heard as this, and a name in it is written as they write it. An agent is
// told it as it reads. What they gave leave for is what was heard, and no more: it may have been
// somebody else whose name sounds alike. So it stays with the line, however often that is sent.
type HeardAs string

func (h HeardAs) goesWith(w *words) { w.heard = string(h) }
func (r *Ready) goesWith(w *words)  { w.ready = r }

// along is something said, with what goes along with it.
func (w *words) along(with []With) *words {
	for _, is := range with {
		if is != nil {
			is.goesWith(w)
		}
	}
	return w
}

// gave is what they gave leave for by it.
func (w *words) gave() string { return cmp.Or(w.heard, w.theirs) }

// saidIf is when they say something, which is now, or none where they do not say it aloud.
func saidIf(aloud bool) time.Time {
	if aloud {
		return time.Now()
	}
	return time.Time{}
}

// Say says something to the agents, and returns once each of them that it is for
// is done here, or waits for the person. The window in front goes along where it is
// about that. No agent does another step before it is known whom it is for, and
// those go by it from there.
func (s *Session) Say(ctx context.Context, text string) error {
	return s.says(ctx, text, agents.NewKey(), act.App{}, false)
}

// says is Say under a key, and in an app: the one in front, where it is none.
func (s *Session) says(ctx context.Context, text, key string, in act.App, aloud bool, with ...With) error {
	w := (&words{key: key, text: text, theirs: text, said: saidIf(aloud), first: true, here: understand.Here(text), app: in, echo: aloud && s.echoes(text)}).along(with)
	s.lifts(w, nil)
	return s.goesOut(ctx, w)
}

// heardWrong tells an agent which line it was told was never said.
const heardWrong = "That was heard wrong: %s. I said: %s"

// linesMost is how far back a line can still be taken back.
const linesMost = 32

// line is something they said, and what stands for it.
type line struct {
	theirs  string
	uttered []*act.Said
}

// TakeBack is that they never said what was heard: it counts for nothing any more, and what they
// are asked for a run that heard it is withdrawn.
func (s *Session) TakeBack(heard string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	had := map[*job][]*act.Said{} // of what each asked with, that which still stood
	for _, j := range s.jobs {
		had[j] = slices.DeleteFunc(slices.Clone(j.asksFor), (*act.Said).TakenBack)
	}
	for _, l := range s.lines { // each that reads so: one too many only asks them more
		if l.theirs == heard {
			for _, one := range l.uttered {
				one.TakeBack()
			}
		}
	}
	for _, j := range s.jobs {
		if slices.ContainsFunc(had[j], (*act.Said).TakenBack) {
			j.takeBack(heardOtherwise)
		}
	}
}

// Meant is that they said something, and not what it was heard as, which is taken back.
func (s *Session) Meant(ctx context.Context, text, heard string, with ...With) error {
	s.TakeBack(heard)
	return s.instead(ctx, text, heard, agents.NewKey(), act.App{}, with...)
}

func (s *Session) instead(ctx context.Context, text, heard, key string, in act.App, with ...With) error {
	w := (&words{key: key, text: fmt.Sprintf(heardWrong, screen.Quote(heard, lineMost), text), theirs: text, app: in, first: true, here: understand.Here(text), instead: true, wrong: heard}).along(with)
	s.lifts(w, nil)
	return s.goesOut(ctx, w)
}

func (s *Session) goesOut(ctx context.Context, w *words) error {
	err := s.sends(ctx, w)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil && w.lost {
		return &UnsaidError{Text: w.theirs, heard: HeardAs(w.heard), key: w.key, in: w.app, wrong: w.wrong, err: err}
	}
	return err
}

// Talk is something they say aloud, whose first words go out while they still talk.
type Talk struct {
	s     *Session
	first *words
}

// Begin says the first words of something. What it gives sends them, and returns as Say
// does. What they say from now on comes after that, whenever it is called.
func (s *Session) Begin(first string, with ...With) (*Talk, func(context.Context) error) {
	w := (&words{key: agents.NewKey(), text: first, theirs: first, said: time.Now(), first: true, here: understand.Here(first), echo: s.echoes(first)}).along(with)
	s.lifts(w, nil)
	return &Talk{s, w}, func(ctx context.Context) error { return s.goesOut(ctx, w) }
}

// End says the rest of it, now that the whole is known, and returns as Say does. The first
// words may have reached nobody. Then all of it goes out, as the rest alone makes no sense.
func (t *Talk) End(ctx context.Context, rest, whole string, with ...With) error {
	w := (&words{key: agents.NewKey(), text: rest, theirs: whole, said: time.Now(), here: understand.Here(rest), on: t.first, echo: t.s.echoes(whole)}).along(with)
	t.s.lifts(w, nil)
	t.s.mu.Lock()
	t.first.more = true
	t.s.mu.Unlock()
	t.Over()
	return t.s.goesOut(ctx, w)
}

// GoesOn is that they still talk: whoever works on the first words looks again only once that is over.
func (t *Talk) GoesOn() {
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	t.s.halves[t.first.key] = t.first
}

// Over is that they are done, and nothing more goes out than the first words, or that the rest is on
// its way. Whoever works on these looks again only then.
func (t *Talk) Over() {
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	delete(t.s.halves, t.first.key)
	t.s.turn.Broadcast()
}

// UnsaidError is that something they said is not known to have reached anyone.
type UnsaidError struct {
	Text  string
	heard HeardAs
	key   string
	in    act.App // where they were as they said it
	// wrong is the misheard line that it puts right, if it does.
	wrong string
	err   error
}

// Unsaid is that for something that was said to no session, as there was none yet.
func Unsaid(text string, heard HeardAs, why error) *UnsaidError {
	return &UnsaidError{Text: text, heard: heard, key: agents.NewKey(), err: why}
}

func (e *UnsaidError) Error() string { return e.err.Error() }
func (e *UnsaidError) Unwrap() error { return e.err }

// Again says what reached nobody once more, of the app they said it in. Where it did
// reach someone after all, it is not said twice.
func (s *Session) Again(ctx context.Context, e *UnsaidError) error {
	if e.wrong != "" {
		return s.instead(ctx, e.Text, e.wrong, e.key, e.in, e.heard)
	}
	return s.says(ctx, e.Text, e.key, e.in, false, e.heard)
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
	s.raises(w)
	return true
}

// raises is lifts with the lock held.
func (s *Session) raises(w *words) {
	s.many++
	w.number, w.nth = s.order.now, s.many
	if w.uttered == nil && w.theirs != "" {
		var first *act.Said
		if w.on != nil && len(w.on.uttered) > 0 {
			first = w.on.uttered[0]
		}
		w.uttered = []*act.Said{act.NewSaid(w.gave(), w.echo, first)}
	}
	if !w.ours {
		s.lines = append(s.lines, line{w.theirs, w.uttered})
		s.lines = s.lines[max(0, len(s.lines)-linesMost):]
	}
	s.aloft[w.key] = w
}

// sends has what was lifted reach its agents, and follows what comes of it.
func (s *Session) sends(ctx context.Context, w *words) error {
	out := agents.Words{Key: w.key, Text: w.text, Unasked: w.unasked}
	if out.Notice = w.ours; w.ours {
		out.BotID = w.bot
	} else {
		out.With = w.bot
	}
	if w.on != nil { // whoever has the first words sees the window by itself
		s.arrives(ctx, w.on)
		s.queues(ctx, w)
		s.mu.Lock()
		if w.on.lost {
			w.text, w.first, w.ready = w.theirs, true, w.on.ready
		}
		s.mu.Unlock()
		out.Text = w.text
	}
	began := time.Now()
	s.opensFirst(ctx, w)
	s.took("a place to open", began)
	began = time.Now()
	window, picture := s.shows(ctx, w)
	out.OnlyAtWork = w.stir != nil
	s.took("its window goes along", began)
	if s.allowed() {
		window = s.openedAlone(w) + window
		window, picture = s.remembers(ctx, w, window, picture)
		out.Computer = &agents.Computer{Screen: window, Picture: picture}
	}
	if w.on == nil {
		s.queues(ctx, w)
	}
	return s.follow(ctx, w, func(after int64) agents.Heard { return s.brain.Say(ctx, out, after) })
}

// arrives waits until something they said is with somebody, or lost, however long that
// takes: the rest of it makes no sense before that.
func (s *Session) arrives(ctx context.Context, w *words) {
	defer context.AfterFunc(ctx, s.stir)()
	s.mu.Lock()
	defer s.mu.Unlock()
	for ctx.Err() == nil && s.aloft[w.key] == w {
		s.turn.Wait()
	}
}

// queuesIn is how long something they said waits for what they said before it.
const queuesIn = 3 * time.Second

// queues waits until what they said before this is with somebody, or lost. Whoever still
// talks has their first words on their way already, and those may wait for the window they
// are about: the rest would overtake them.
func (s *Session) queues(ctx context.Context, w *words) {
	ctx, done := context.WithTimeout(ctx, queuesIn)
	defer done()
	defer context.AfterFunc(ctx, s.stir)()
	s.mu.Lock()
	defer s.mu.Unlock()
	before := func() bool {
		for _, is := range s.aloft {
			if !is.ours && is.nth < w.nth {
				return true
			}
		}
		return false
	}
	for !w.ours && ctx.Err() == nil && before() {
		s.turn.Wait()
	}
}

// Names are what stands in the window in front, so many at most, for whoever listens to
// them to spell it right. Where agents may not read that there are none.
func (s *Session) Names(ctx context.Context, most int) []string {
	if !s.allowed() {
		return nil
	}
	app, err := s.on.Front(ctx)
	if err != nil {
		return nil
	}
	names, _ := act.New(s.on, onlooker{s.who}, s.judge, app, "").Names(ctx, most)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.named = names
	return names
}

// Tells is all the names that whoever listens is told: the window's, and those of others.
func (s *Session) Tells(names []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.named = slices.Clone(names)
}

// echoes is whether something they said is no more than names that whoever listens was told.
func (s *Session) echoes(said string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	some := false
	for part := range strings.FieldsFuncSeq(said, func(r rune) bool { return strings.ContainsRune(".,;?!\n", r) }) {
		if part = spelled(part); part == "" {
			continue
		}
		if some = slices.ContainsFunc(s.named, func(n string) bool { return spelled(n) == part }); !some {
			return false
		}
	}
	return some
}

// spelled is a text by its words alone.
func spelled(s string) string { return strings.Join(spoken.Of(s), " ") }

// shown is a window as an agent is told it, and its picture, if there is one.
func shown(sight act.Sight) (window string, picture []byte) {
	if sight.Picture != nil {
		var err error
		if picture, err = sight.Picture.JPEG(); err != nil {
			sight.Picture, sight.NoPicture = nil, "No picture: "+err.Error()+"."
		}
	}
	return sight.String(), picture
}

// showsIn is how long words wait for the window they are about: for the one that was read as they
// began, and again where that has to be read anew.
const showsIn = time.Second

// unshown goes along in place of the window that something said is about. With nothing there
// an agent takes it that it cannot see, and says so.
const unshown = "(It was not sent along. Call look first: it shows you the window, or says why you may not see it.)\n"

// shows is the window that goes along with something said, or none. Words never
// wait for the person to let an app be used, nor for an app that hangs, and go out
// also where a window is not to be shown: the agent hears why as it looks.
func (s *Session) shows(ctx context.Context, w *words) (window string, picture []byte) {
	if !s.allowed() {
		return "", nil
	}
	if w.app.Name == "" {
		front, done := context.WithTimeout(ctx, showsIn)
		w.app, _ = s.on.Front(front) // with none, a step says what is wrong
		done()
	}
	if !w.first || s.worksIn(w.app) {
		return "", nil
	}
	if w.opened == "" && (w.here || !s.works()) { // else it may be for that work, and is weighed as ever
		wait, done := context.WithTimeout(ctx, showsIn)
		sight, by := s.takesReady(wait, w.ready, w.app, w.theirs)
		done()
		if by != nil {
			w.about, w.list, w.saw = true, sight.List, by
			return shown(sight)
		}
	}
	// Reading it now has its own time: waiting for the one above may have used all of it.
	ctx, done := context.WithTimeout(ctx, showsIn)
	defer done()
	looks := act.New(s.on, onlooker{s.who}, s.judge, w.app, w.theirs)
	if w.opened != "" {
		defer func() { window = isOpen(w.opened) + window }()
	} else if !s.mind.About(ctx, w.theirs, looks.Glance) {
		return "", nil
	}
	sight, err := looks.Look(ctx, false)
	if err != nil {
		return unshown, nil
	}
	w.about, w.list, w.saw = true, sight.List, looks
	return shown(sight)
}

// works is whether an agent is at work here, in whichever app.
func (s *Session) works() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.jobs {
		if !j.ended {
			return true
		}
	}
	return false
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
	s.order.answered[approval] = s.order.now
	s.mu.Unlock()
	err := s.follow(ctx, nil, func(after int64) agents.Heard { return s.brain.Decide(ctx, approval, after, yes, reason) })
	if no := new(agents.RefusedError); errors.As(err, &no) { // so what comes of it is not by them
		s.mu.Lock()
		delete(s.order.answered, approval)
		s.mu.Unlock()
	}
	return err
}

// Listen hears what comes with nothing said here, until ctx ends or the computer
// is signed out.
func (s *Session) Listen(ctx context.Context) error {
	return s.follow(ctx, nil, func(after int64) agents.Heard { return s.brain.Listen(ctx, after) })
}

// Stop ends all that agents do here, at once, and asks each of them to end. So it does
// with these runs, which are at work in the chat and may have nothing to do here.
func (s *Session) Stop(ctx context.Context, runs ...string) error {
	return s.stopsAll(ctx, s.ends(func([]string) { s.order.stops() }), runs)
}

// Quit ends the same as Stop, as the app is quit. That is no stop of theirs: what begins later by itself, at its
// time or for something that was found, is not held for it. Only these runs are, as the brain may not hear of it in time.
func (s *Session) Quit(ctx context.Context, runs ...string) error {
	return s.stopsAll(ctx, s.ends(func(here []string) { s.order.quits(slices.Concat(here, runs)) }), runs)
}

// stopsAll asks for each run to end.
func (s *Session) stopsAll(ctx context.Context, here, runs []string) error {
	var all []error
	for _, run := range append(here, slices.DeleteFunc(runs, func(run string) bool { return slices.Contains(here, run) })...) {
		all = append(all, s.brain.Stop(ctx, run))
	}
	return errors.Join(all...)
}

// StopBehind ends one thing that goes on behind a run, by its number there. The run goes on,
// and so does all that is done here.
func (s *Session) StopBehind(ctx context.Context, run string, n int32) error {
	return s.brain.StopBehind(ctx, run, n)
}

// ends ends all that goes on here, and gives the runs that still go on elsewhere.
func (s *Session) ends(mark func(runs []string)) (runs []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for run, j := range s.jobs {
		if s.quits(j) {
			runs = append(runs, run)
		}
	}
	mark(runs)
	clear(s.keeps) // what waits for their yes is over as well
	clear(s.given)
	s.turn.Broadcast()
	return runs
}

// quits ends a job, and is whether its run still goes on elsewhere.
func (s *Session) quits(j *job) bool {
	if j.end(); j.last {
		s.forgets(j.run)
	}
	return !j.last
}

// forgets is that nothing more comes of a run here.
func (s *Session) forgets(run string) {
	delete(s.jobs, run)
	s.order.over(run)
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
				s.ends(func([]string) { s.order.stops() }) // the brain ended its runs already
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
		if is, custom := e.Event.(stream.Custom); custom && e.Own && is.Name == agents.Delivered && w != nil {
			if w.stir != nil {
				return // that nobody was at work any more by then is no news for them
			}
			if !w.ours {
				s.who.Reaches(w.runs, w.said)
			}
		}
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
		if is.ParentRunID == "" { // a part is given no computer
			s.order.begins(e.RunID)
		}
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
				if w != nil && !a.ForNobody() {
					from = words{theirs: w.theirs, ours: w.ours, app: w.app, nth: w.turn(), uttered: w.uttered}
				}
				j = s.begin(e.RunID, e.Agent, from)
				s.settles(ctx, did)
			}
			j.unasked = a.ForNobody()
			if j.ended {
				s.refuses(ctx, j, a, did)
			} else {
				j.asked(a, e)
			}
			return false
		}
		if e.Own && is.Name == agents.Delivered && w != nil {
			s.reached(ctx, w, agents.ReachOf(is), did)
		}
	case stream.MessageConsumed:
		s.order.takes(e.RunID, is.MessageIDs)
		if j == nil {
			s.hearsOf(e.RunID, early{read: is.MessageIDs})
			break
		}
		j.give(ask{do: func(context.Context) { j.reads(is.MessageIDs) }})
	case stream.RunFinished:
		switch {
		case j == nil:
			s.hearsOf(e.RunID, early{over: true})
			s.forgets(e.RunID)
		case j.ended || is.Status != stream.StatusSucceeded:
			if j.skipped && is.Status == stream.StatusSucceeded {
				did.goes(func() error { s.who.NotDone(j.agent, halted); return nil })
			}
			j.end()
			s.forgets(e.RunID)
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
	now := time.Now()
	j := &job{s: s, run: run, agent: agent, app: from.app, looked: now, began: now}
	j.begins(&from)
	j.wishes(&from)
	j.first(func(context.Context) { j.learns() })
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

// refuses is that a run asks for something though what it did here was stopped, as the
// brain may not have heard of that. Nothing is done. Its agent is told so as it looks,
// and goes on from there where something new is with it.
func (s *Session) refuses(ctx context.Context, j *job, a agents.Asked, did *doing) {
	held := s.order.holds(j.run)
	if j.skipped = !held; a.Look == "" {
		return
	}
	did.goes(func() error {
		if s.brain.Answer(ctx, a.Look, agents.Answer{Run: j.run, Problem: halted}) != nil || held {
			return nil // it is told with its next look
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.jobs[j.run] == j { // what it asks for next begins anew
			delete(s.jobs, j.run)
		}
		return nil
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
		if !j.ended && s.order.holds(run) {
			s.stops(ctx, j, did)
			if s.order.stopped(run) {
				did.goes(func() error { s.who.NotDone(j.agent, halted); return nil })
			}
		}
	}
}

// decided is that a request was answered, and its run goes on, or the one that it does a
// part for. Where they did that here, that one goes by it.
func (s *Session) decided(is stream.ApprovalDecided, e agents.Event) {
	if is.Decision == "approved" || is.Decision == "denied" {
		s.order.reaches(e.Whole, s.order.answered[is.ApprovalID])
	}
	delete(s.order.answered, is.ApprovalID)
}

// reached is that something said is with those it is for. An agent at work here
// goes by it before anything else is done.
func (s *Session) reached(ctx context.Context, w *words, to agents.Reach, did *doing) {
	delete(s.aloft, w.key)
	stopped := s.order.ended(w.number) // everything, before it reached anyone
	s.order.said[to.MessageID] = w.number
	mine, whose, unclear := map[string]agents.Taken{}, map[string]bool{}, false
	for _, t := range to.To {
		if whose[t.Agent] = t.RunID != ""; t.RunID == "" {
			unclear = unclear || t.Unanswered == ""
			continue
		}
		w.runs = append(w.runs, t.RunID)
		s.order.reaches(t.RunID, w.number)
		if s.early[t.RunID].over { // before it was known that it has them
			continue
		}
		j := s.jobs[t.RunID]
		switch {
		case j == nil && !t.Steered:
			j = s.begin(t.RunID, t.Agent, *w)
		case j == nil: // at work since before this program was, or since words that are on their way still
			j = s.begin(t.RunID, t.Agent, words{})
			fallthrough
		default: // or its first step came before this, on another stream
			mine[t.RunID] = t
		}
		if j.bot = t.BotID; stopped {
			s.stops(ctx, j, did)
		}
	}
	if !w.ours && (unclear || len(w.runs) > 0) {
		s.order.with = max(s.order.with, w.number)
	}
	if !w.ours && unclear {
		s.order.any = max(s.order.any, w.number)
	}
	// Nobody takes a notice where its agent has no model, say, or no budget left.
	if w.lost = w.ours && !unclear && len(w.runs) == 0; w.yesTo != nil && !w.lost {
		s.drops(w.yesTo)
	}
	for run, j := range s.jobs {
		message := to.MessageID
		if slices.Contains(s.early[run].read, message) {
			message = ""
		}
		switch t := mine[run]; {
		case t.Answers:
			j.first(func(ctx context.Context) { j.answered(ctx, w) })
		case t.Steered && w.stir != nil: // nothing waits for it to be read
		case t.Steered && w.ours: // they said nothing, and are asked what they are asked
			j.first(func(ctx context.Context) { j.hears(ctx, w, message) })
		case t.Steered:
			j.interrupt(func(ctx context.Context) { j.hears(ctx, w, message) })
		case t.RunID != "":
			j.app = w.app
			j.wishes(w)
			j.news = slices.Insert(j.news, 0, func(context.Context) { j.begins(w) }) // whatever else is known by now came after it
		case unclear && !w.ours: // it may be for this one
			j.interrupt(func(context.Context) { j.fails(theySpoke) })
		default:
			again := whose[j.agent]
			j.first(func(context.Context) { j.passed(w, again) })
		}
	}
	if w.stir != nil && w.stir.Told != nil && len(w.runs) > 0 {
		did.goes(func() error { w.stir.Told(); return nil })
	}
	s.settles(ctx, did)
}

// lost is that what was said reached nobody, if it did not. Whoever is at work here
// stops for it all the same, as it may have been a no, and so does whoever comes later
// and goes by something from before this was known.
func (s *Session) lost(ctx context.Context, w *words, did *doing) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if w == nil || s.aloft[w.key] == nil {
		return
	}
	delete(s.aloft, w.key)
	s.settles(ctx, did)
	if w.lost = true; w.ours || s.order.ended(w.number) { // or they gave it up themselves
		return
	}
	why := "They said " + screen.Quote(w.theirs, lineMost/2) + " meanwhile, which did not reach you."
	s.why = why
	s.order.loses()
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
	j.asksFor = nil
	if retract != nil && j.w != nil { // the job's own goroutine asks
		j.asksFor = j.w.Said()
	}
	switch j.retract = retract; {
	case j.spoke:
		j.takeBack(theySpoke)
	case !s.leave:
		j.takeBack(noLeave)
	}
}

// missed is what a run has yet to be told of the last words that got lost, or nothing.
func (s *Session) missed(run string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.order.misses(run) {
		return ""
	}
	return s.why
}

func (s *Session) botOf(j *job) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cmp.Or(j.bot, s.bots[j.agent])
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
				s.forgets(j.run)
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
