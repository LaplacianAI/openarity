// Package shell is the app as its person meets it, the same on every system: what is on
// show, and what they do to it. Whatever draws it decides nothing: a window of its
// system, over a pipe (Serve), or a terminal.
package shell

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/hub"
	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/reel"
	"github.com/LaplacianAI/openarity/apps/device/internal/session"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
	"github.com/LaplacianAI/openarity/apps/device/internal/watch"
)

// System is what the app needs of the system it runs on, beside its hands.
type System interface {
	// Name is what its owner calls this computer.
	Name(ctx context.Context) string
	// Platform is the system, as the brain names it: "macos".
	Platform() string
	// Browse opens an address in the person's browser.
	Browse(ctx context.Context, address string) error
	// Locale is which language and region it is set to: "en_IN".
	Locale(ctx context.Context) string
	// Away is whether the computer is locked, and how long nobody touched it.
	Away() (locked bool, since time.Duration)
	// Allowed is whether the system lets this app read and work other apps, and Allow
	// shows the person where to say so.
	Allowed() bool
	Allow(ctx context.Context) error
	// AllowPictures shows them where to let this app take pictures of windows.
	AllowPictures(ctx context.Context) error
}

// Options are what a shell is made of.
type Options struct {
	System
	Hands act.Computer
	// Own is whether an app is the one they talk to this by. What they are at is the one
	// they came from.
	Own func(act.App) bool
	// Me is what this computer calls them, for whoever hears them to spell it right. There may be none.
	Me string
	// Judge and Mind are as a session has them. There may be none.
	Judge act.Judge
	Mind  session.Mind
	// Meant is whether what was heard is for an agent, one of which may be busy; none has all of
	// it go out.
	Meant func(ctx context.Context, said string, busy bool) bool
	// Begins is at which of all places that they were at something begins that they say, by its
	// number, which is then opened at once, if at one. agents are whom they can turn to. With none of
	// it an agent opens it.
	Begins func(ctx context.Context, said string, all []understand.Place, agents []string) (at int, is bool)
	// Models are those that all of this asks on this computer. There may be none.
	Models []Model
	// Who is who hears them and makes the small decisions, where they may choose that. Ear,
	// Judge and Mind go by it then.
	Who *providers.Set
	// Microphone and Ear are how they are heard. With one of them missing they type.
	Microphone speech.Microphone
	Ear        speech.Ear
	// Tells tells a voice from another sound (speech.Hearing.Voices), or is none.
	Tells func() speech.Tells
	// Voice and Speaker are how answers are read out. With one of them missing they are not.
	// Voices is what people call the voices of the system: "Voices of macOS".
	Voice   speech.Voice
	Speaker speech.Speaker
	Voices  string
	// Shelf is where models stand that they get themselves; none where they cannot. Others are
	// some that they are told of.
	Shelf  Shelf
	Others []Other
	// Called is what people call such a computer: "Mac".
	Called string
	// Folder is where this app keeps what they chose, and Version its own.
	Folder, Version string
	// Reel keeps the last while of the screen, or is none. Which is the one of some windows that
	// they mean, by its number.
	Reel  *reel.Reel
	Which func(ctx context.Context, said string, all []string) (at int, is bool)
	// Told is whether they said themselves that something is to be done, or none, and then they are
	// asked.
	Told func(ctx context.Context, said string, d understand.Deed) bool
	// Matters is whether something new on the screen matters for what an agent does, or none.
	Matters func(ctx context.Context, asked, was, is string) bool
	// Wanted is whether what came and what went at a place is what they wait for, or none: then all of it is.
	Wanted func(ctx context.Context, wants, place string, came, went []string) bool
	// Took is told how long the parts of an answer take, or is none (session.Session.Times).
	Took func(what string, took time.Duration)
	// Quiet is that it begins as if they had quit it, and looks for what they wait for alone.
	Quiet bool
	// Show is given all that is on show each time some of it changed, one at a time and
	// in order. It must not wait for the shell.
	Show func(Shows)
}

// Shell is the app of one person at one computer. Several goroutines may use it.
type Shell struct {
	o       Options
	on      *besides
	choices *choices

	turn    chan struct{} // who may ask them: one at a time
	times   *watch.Times  // what begins here at a time
	looking *watch.Looks  // for what they wait for
	alone   aloneAs       // what is known of both
	turned  chan struct{} // closed as now.Left changes, and another one then

	waitsSince time.Time    // since when an agent waits for them to leave the computer to it, under mu
	inLine     atomic.Int32 // how many wait for their turn to ask them something

	withdrawn chan struct{} // closed as they quit, and another one then, under mu
	leaving   int           // how many quits are not done yet, under mu

	setter   *agents.Client
	toLink   chan string  // the server they want this computer linked to
	toUnlink chan bool    // that it is to be signed out, and whether that holds where the server cannot be told
	toHear   chan wish    // that it is to hear them, or to be muted, in the order they said so
	muted    atomic.Bool  // what they said of that last
	toPick   chan picking // what they want of who does the smaller jobs

	mu     sync.Mutex
	now    Shows
	early  bool // it is not known yet whether this computer is linked, so nothing is shown
	ids    int
	begun  map[string]int   // the entry of each message that agents write, by its id
	runs   map[string]going // how each run stands that was heard of
	open   *asked           // the question that waits for them, if one does
	leaves []leave          // what they are asked leave for in the team
	s      *session.Session
	team   context.Context // ends with the link that s is of: so does what they say there, and no sooner
	unsaid *session.UnsaidError
	off    bool // whether they were told that agents may not use this computer

	mute     func()            // the microphone, at once
	asks     map[int]time.Time // when an agent asked them something, by its entry
	said     time.Time         // when something they said went out last
	weighed  chan struct{}     // closed once it is known of all they said whether it goes out
	goes     sync.Mutex        // held as something that was weighed goes out, before mu: a stop comes before that or after
	taken    int               // how often what was still being weighed was taken back
	talking  chan struct{}     // closed once they are done with what they say at the moment
	called   []string          // whom they can turn to, by name
	outlives int               // the note that stays on show as they say the next thing, by its number
	apps     []string          // the apps that are installed, as was seen when it was looked
	looked   time.Time
	leading  sync.Mutex // held while it is learned where something led, before mu
	went     ledTo
	spoke    time.Time // when they said what nobody has answered yet, or none

	coming []coming // how each of o.Models comes
	picks  picks

	unknown  string   // why the last name they added is none
	righting righting // the line they put right just now

	reads  *speech.Speaking    // answers out, where that can be
	outs   map[string]*readOut // the runs that go on, as far as they are read out
	enough time.Time           // what they said before that is answered on the screen alone
}

// going is whether a run goes on, and else it is over, whether it does a part of the work
// of another, and since which event it waits: for them, or for those that do its parts.
type going struct {
	on, part bool
	waits    int64
}

// New is an app that is not running yet.
func New(o Options) *Shell {
	c := loadChoices(o.Folder)
	if o.Own == nil {
		o.Own = func(act.App) bool { return false }
	}
	s := &Shell{
		early: true, // else one that is linked is taken for one that is not, and they are asked to link it
		alone: nothingAlone(), turned: make(chan struct{}), withdrawn: make(chan struct{}), o: o, on: &besides{Computer: o.Hands, own: o.Own}, choices: c,
		turn: make(chan struct{}, 1), toLink: make(chan string), toUnlink: make(chan bool), toHear: make(chan wish, 9), toPick: make(chan picking, 99),
		begun: map[string]int{}, asks: map[int]time.Time{}, runs: map[string]going{}, outs: map[string]*readOut{},
		mute: func() {}, coming: make([]coming, len(o.Models)), picks: picks{kept: map[string]string{}, has: map[string][]offer.Model{}, asks: map[string]func(){}, whys: map[providers.Job]string{}, found: map[string]hub.File{}, mine: map[string]coming{}, stops: map[string]func(){}},
		ids: int(time.Now().UnixMilli()), // past those of an app that ran before this one, whose window may stay
	}
	s.now.May, s.now.Apps, s.now.Homes, s.now.Allowed, s.now.Talk = !c.Off, c.apps(), s.homesNow(), o.Allowed(), []Entry{}
	s.now.Hour, s.now.Asks = s.hourNow(), s.asksNow()
	if o.Quiet {
		s.now.Left = LeftQuiet
	}
	if o.Microphone != nil && o.Ear != nil {
		s.now.Voice = &Voice{Comes: s.earComes()} // nobody is heard before they want that
	}
	if o.Voice != nil && o.Speaker != nil {
		s.reads = &speech.Speaking{Voice: o.Voice, Speaker: o.Speaker, Speaks: s.theySpeak, Failed: s.unread}
	}
	if o.Who != nil {
		o.Who.Told = func(job providers.Job, _ string, err error) { s.instead(job, err) }
		s.offers()
	}
	s.showsWay() // which may end by itself
	return s
}

// change changes what is on show, and shows it.
func (s *Shell) change(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
	s.outlasts()
	now := s.now
	if now.Alone != nil {
		is := *now.Alone
		is.After, is.Stays = !s.choices.endsWithApp(), s.stays()
		now.Alone = &is
	}
	now.Talk = slices.Clone(now.Talk) // the rest is made anew each time
	if !s.early {
		s.o.Show(now)
	}
}

// Run is the app until ctx ends. It links this computer once they want that, and lets
// their team's agents work here as they are asked to.
func (s *Shell) Run(ctx context.Context) error {
	ctx, quit := context.WithCancel(ctx)
	var beside sync.WaitGroup
	defer beside.Wait() // engines end with this app, and tidy up, and what they chose is kept
	defer quit()
	go s.on.follow(ctx)
	go s.watch(ctx)
	go s.listens(ctx)
	beside.Go(func() { s.watches(ctx) })
	beside.Go(func() { s.chooses(ctx) })
	come := sync.OnceFunc(func() { beside.Go(func() { s.helps(ctx) }) })
	for ctx.Err() == nil { // nothing is shown before it is known whether it is linked
		l, err := keys.Load()
		if errors.Is(err, keys.ErrNone) {
			s.link(ctx)
			continue
		}
		if err != nil {
			return err
		}
		come()                                                      // nothing comes to a computer that is linked to nobody
		if err := s.talks(ctx, l); err != nil && ctx.Err() == nil { // they end it, which is no error
			return err
		}
	}
	return nil
}

// allowedEvery is how often it is looked whether the system lets agents work other apps.
// It tells nobody when that changes.
const allowedEvery = time.Second

// watch notes when the system lets this app work others, or no more, and when what it
// hears them with is there.
func (s *Shell) watch(ctx context.Context) {
	for t := time.NewTicker(allowedEvery); ; {
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		s.mu.Lock()
		was, voice := s.now.Allowed, s.now.Voice
		s.mu.Unlock()
		if now := s.o.Allowed(); now != was {
			s.change(func() { s.now.Allowed = now; s.lets() })
		}
		if voice != nil && voice.Comes != s.earComes() {
			s.change(func() { s.voice(func(v *Voice) { v.Comes = !v.Comes }) })
		}
	}
}

// lets has agents use this computer where the system and the person let them. The lock is
// held.
func (s *Shell) lets() {
	s.off = false
	s.allows()
}

// allows tells the session whether agents may use this computer just now: not while the app is not on show. What is
// looked for is looked for then all the same (lent). The lock is held.
func (s *Shell) allows() {
	if s.s != nil {
		s.s.Allow(s.now.May && s.now.Allowed && s.now.Left == "")
	}
}

// talks is the app while this computer is linked: until they sign it out, somebody else
// did, or ctx ends.
func (s *Shell) talks(ctx context.Context, l keys.Link) error {
	ctx, over := context.WithCancel(ctx)
	defer over()
	c := agents.New(l.Server, l.Key)
	c.Lost = func(error) { s.change(func() { s.now.Lost = true }) }
	c.Back = func() { s.change(func() { s.now.Lost = false }) }
	s.choices.goFor(l.Server + " " + l.Team)
	s.change(func() {
		s.early, s.now.Linked, s.now.Apps = false, &Linked{Server: l.Server, Team: l.Team}, s.choices.apps()
		s.now.Homes, s.went, s.now.Asks = s.homesNow(), ledTo{}, s.asksNow()
	})
	var err error
	done := make(chan struct{})
	go func() { defer close(done); err = s.hearsAll(ctx, c, l) }()
	for {
		select {
		case <-ctx.Done():
			return nil //nolint:nilerr // they end it, which is no error
		case <-done:
			over() // and with it what they said over this link
			return s.signedOut(l, err)
		case force := <-s.toUnlink:
			// The server may take a while to be told, and nothing goes out meanwhile.
			s.takesBack()
			if err := c.SignOut(ctx); err != nil && !force { // a key that is only forgotten here still opens the chat
				s.note(Entry{Text: Clean(l.Team) + " was not told, so this computer is still linked: " + Clean(err.Error()), Do: DoForget})
				continue
			}
			over()
			<-done // so that nothing more comes of it once it is forgotten
			return s.forgets("")
		}
	}
}

// hearsAll is the session of a linked computer, until its key opens nothing any more or
// ctx ends.
func (s *Shell) hearsAll(ctx context.Context, c *agents.Client, l keys.Link) error {
	self, err := s.self(ctx, c)
	if err != nil {
		return err
	}
	on := session.New(c, self.ID, s.on, person{s, ctx}, s.o.Judge, s.o.Mind)
	if s.o.Begins != nil {
		on.OpensFirst(homes{s})
	}
	on.Times(s.o.Took)
	if s.o.Reel != nil && s.o.Which != nil {
		on.Remembers(past{s})
	}
	if s.o.Reel != nil {
		on.Hears(moments{s})
	}
	s.change(func() {
		s.now.Linked = &Linked{Server: l.Server, Team: Clean(self.Team.Name), Person: Clean(self.Person), Answers: WhoAnswers(self.Bots)}
		s.now.Lost, s.s, s.team, s.called = false, on, ctx, nil
		for _, b := range self.Bots {
			s.called = append(s.called, Clean(cmp.Or(b.Word, b.Agent)))
		}
		s.lets()
	})
	bots := map[string]string{}
	for _, b := range self.Bots {
		bots[b.Agent] = b.ID
	}
	on.Bots(bots)
	go s.looksAtApps(ctx, 0)
	go s.asksLater(ctx, on)
	times, looking := watch.New(c, atTime{s}), watch.NewLooks(c, s.looksAt())
	s.change(func() { s.times, s.looking, s.setter, s.alone = times, looking, c, nothingAlone() })
	go func() { _ = times.Run(ctx) }() // signed out, these end as the rest does
	go func() { _ = looking.Run(ctx) }()
	return on.Listen(ctx)
}

// self asks the server about this computer until it answers.
func (s *Shell) self(ctx context.Context, c *agents.Client) (agents.Self, error) {
	for wait := time.Second; ; wait = min(2*wait, 15*time.Second) {
		self, err := c.Self(ctx)
		out, no := new(agents.SignedOutError), new(agents.RefusedError)
		if err == nil || ctx.Err() != nil || errors.As(err, &out) || errors.As(err, &no) && no.Status/100 == 4 {
			return self, err
		}
		s.change(func() { s.now.Lost = true })
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

// signedOut is what comes of a session that ended by itself.
func (s *Shell) signedOut(l keys.Link, err error) error {
	out := new(agents.SignedOutError)
	if !errors.As(err, &out) {
		return err
	}
	return s.forgets(Ended("This computer", l, out))
}

// forgets is that this computer is linked to nobody any more, and why where they did not
// ask for that.
func (s *Shell) forgets(why string) error {
	if err := keys.Forget(); err != nil {
		return err
	}
	s.quiet()
	s.takesBack()
	s.kept(s.choices.asksAgain())
	s.change(func() {
		s.s, s.team, s.unsaid, s.called, s.times, s.looking, s.setter, s.alone = nil, nil, nil, nil, nil, nil, nil, nothingAlone()
		s.mute()
		s.endsNow()
		s.voice(func(v *Voice) { v.On = false })
		s.over(func(leave) bool { return true })
		s.now = Shows{Why: s.named(why), Voice: s.now.Voice, Coming: s.now.Coming, Models: s.now.Models, Allowed: s.now.Allowed, May: s.now.May, Apps: s.now.Apps, Homes: s.now.Homes, Hour: s.now.Hour, Asks: s.asksNow(), Left: s.now.Left, Talk: []Entry{}}
		clear(s.runs)
		clear(s.begun)
		clear(s.asks)
		clear(s.outs)
	})
	if s.o.Reel != nil { // it was seen for whom it was linked to
		if err := s.o.Reel.Forget(); err != nil {
			s.note(Entry{Title: "Not all of it is forgotten", Text: sentence(Clean(err.Error())) + "."})
		}
	}
	return nil
}

// Ended is why a computer is linked no more, in words for its person, who calls it as
// called says.
func Ended(called string, l keys.Link, out *agents.SignedOutError) string {
	when := ""
	if !out.At.IsZero() {
		when = " " + day(time.Now(), out.At.Local())
	}
	if out.By != "" {
		when += " by " + Clean(out.By)
	}
	return called + " was signed out of " + Clean(l.Team) + when + "."
}

// day is when something was, as a person says it: "today at 14:05".
func day(now, then time.Time) string {
	if now.Format(time.DateOnly) == then.Format(time.DateOnly) {
		return "today at " + then.Format("15:04")
	}
	return "on " + then.Format("2 January at 15:04")
}

// session is the one that goes on, if one does, and the context it goes on in. Where
// there is none though this computer is linked, its team was not reached yet.
func (s *Shell) session() (on *session.Session, team context.Context, linked bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.s, s.team, s.now.Linked != nil
}

// Do is something they did. It returns at once: what comes of it is shown.
func (s *Shell) Do(ctx context.Context, d Does) {
	if d.Do == DoSay { // by their keyboard, so they read what comes of it
		s.quiet()
	}
	s.does(ctx, d, false)
}

// does is Do, and aloud that they said it.
func (s *Shell) does(ctx context.Context, d Does, aloud bool) {
	switch d.Do {
	case DoSay:
		if text := strings.TrimSpace(d.Text); text != "" && !s.away() && !s.tooSoon(text, d) && !s.answers(text, d, aloud) {
			if !aloud {
				d.mends = s.mended(text)
			}
			go s.says(ctx, text, aloud, d.mends, d.ready)
		}
	case DoAnswer:
		s.presses(d)
	case DoAgain:
		go s.again()
	case DoStop:
		if d.Text != "" {
			go s.stopsBehind(d.Text)
		} else {
			go s.stops(ctx)
		}
	case DoLink:
		go sent(ctx, s.toLink, d.Text)
	case DoUnlink, DoForget:
		go sent(ctx, s.toUnlink, d.Do == DoForget)
	case DoAllow:
		go s.shows(ctx, s.o.Allow)
	case DoMay:
		s.may(d.Yes)
	case DoApp:
		s.lends(d.Text, d.Yes)
	case DoSees:
		s.showsIt(d.Text, d.Yes)
	case DoHome:
		go s.settlesHome(d.By, d.Text)
	case DoAsks:
		s.asksBy(d.Text, d.Yes)
	case DoKeeps:
		go s.keepsFor(d.Text)
	case DoMoments:
		s.kept(s.choices.setMoments(d.Yes))
		s.change(func() { s.now.Hour = s.hourNow() })
	case DoWatches, DoBegins:
		s.mu.Lock()
		c, ctx := s.setter, s.team
		s.mu.Unlock()
		if c == nil {
			return
		}
		change := c.Watches
		if d.Do == DoBegins {
			change = c.Begins
		}
		go s.sets(ctx, change, d.By, d.Yes)
	case DoAfter:
		s.kept(s.choices.setEndsWithApp(!d.Yes))
		s.change(func() {})
	case DoLeave:
		go s.theyQuit(ctx)
	case DoBack:
		s.change(s.isBack)
	case DoTold:
		go s.putsAway()
	case DoForgets:
		go s.forgetsHour()
	case DoPictures:
		s.change(func() {
			s.now.Talk = slices.DeleteFunc(s.now.Talk, func(e Entry) bool { return e.Do == DoPictures })
		})
		go s.shows(ctx, s.o.AllowPictures)
	case DoHear:
		s.hear(d.Yes)
	case DoPick, DoTry, DoHas, DoKey, DoWhere, DoSpeak, DoNames, DoRead, DoLook, DoGet, DoDrop:
		s.picked(ctx, d)
	case DoKnow:
		s.know(d)
	case DoSpell:
		s.kept(s.choices.setAsHeard(!d.Yes))
		s.change(s.offers)
	case DoRight:
		s.rights(ctx, d)
	case DoHush:
		s.quiet()
	case DoMic:
		go s.shows(ctx, func(ctx context.Context) error { return s.o.Microphone.Allow(ctx) })
	}
}

// shows has the system show them something, and tells them where it does not.
func (s *Shell) shows(ctx context.Context, what func(context.Context) error) {
	if err := what(ctx); err != nil {
		s.note(Entry{Text: Clean(err.Error())})
	}
}

// sent gives something to whoever waits for it, and to nobody where nobody does.
func sent[T any](ctx context.Context, to chan<- T, v T) {
	select {
	case to <- v:
	case <-ctx.Done():
	case <-time.After(time.Second):
	}
}

var errUnreached = errors.New("your team was not reached yet")

// says is something they said, until all of it is done here.
func (s *Shell) says(ctx context.Context, text string, aloud bool, mends []understand.Mend, with ...session.With) {
	quick := understand.Quickly(text)
	switch on, team, linked := s.session(); {
	case !linked:
		s.note(Entry{Text: "Link this computer to your team first."})
	case quick == understand.Stop:
		s.stops(ctx)
	case quick == understand.Mute:
		s.hear(false)
	case on == nil && quick == understand.None:
		s.wentWrong(ctx, session.Unsaid(text, heardAs(text, mends), errUnreached))
	case on != nil:
		if quick == understand.None {
			s.change(func() { s.begins(text, aloud, mends...) })
		}
		if app := s.appIn(text); app != "" && s.opensApp(team, on, app, text) {
			return
		}
		_, err := on.Heard(team, text, aloud, append(with, heardAs(text, mends))...)
		s.wentWrong(team, err)
	}
}

// begins is that they said something new: what was on show before it is over, but for a
// step that goes on and what they have yet to put away. aloud is that it was heard, and so may be
// wrong, and mends are the names in it that were heard otherwise. The lock is held.
func (s *Shell) begins(text string, aloud bool, mends ...understand.Mend) {
	s.now.Talk = slices.DeleteFunc(s.now.Talk, func(e Entry) bool { return e.Kind != Now && e.Do != DoPick && !onceNote(e) && e.ID != s.outlives })
	s.outlives = 0
	s.now.Kept, s.unsaid, s.said, s.now.Right = "", nil, time.Now(), nil
	clear(s.begun)
	clear(s.asks)
	s.went.after++
	s.enter(Entry{Kind: Said, Text: text, Aloud: aloud, Mends: standing(text, mends)})
	s.spoke = time.Now()
	if !s.off && (!s.now.May || !s.now.Allowed) {
		s.off = true
		s.notes(offNote(s.now.Allowed))
	}
}

// answered is that somebody began to answer them, by a word or a step. The lock is held.
func (s *Shell) answered(what string) {
	if s.o.Took != nil && !s.spoke.IsZero() {
		s.o.Took(what, time.Since(s.spoke))
	}
	s.spoke = time.Time{}
}

// offNote is said once, as agents may not use this computer and they speak to them.
func offNote(allowed bool) Entry {
	if allowed {
		return Entry{Title: "Agents can’t use this computer", Text: "It is switched off. They still answer what they can.", Do: DoMay}
	}
	return Entry{Title: "Agents can’t use this computer yet", Text: "The system does not let them. They still answer what they can.", Do: DoAllow}
}

// wentWrong tells them why something they said was not done. What reached nobody is
// kept, for them to have it said again.
func (s *Shell) wentWrong(ctx context.Context, err error) {
	if unsaid := new(session.UnsaidError); errors.As(err, &unsaid) && ctx.Err() == nil {
		s.change(func() { s.now.Kept, s.unsaid = unsaid.Text, unsaid })
		return
	}
	if err != nil && ctx.Err() == nil {
		s.note(Entry{Text: Clean(err.Error())})
	}
}

func (s *Shell) again() {
	s.mu.Lock()
	unsaid, on, team := s.unsaid, s.s, s.team
	if on != nil { // else it is kept still
		s.unsaid = nil
	}
	s.mu.Unlock()
	if unsaid == nil || on == nil {
		return
	}
	s.change(func() { s.now.Kept = "" })
	s.wentWrong(team, on.Again(team, unsaid))
}

// stops ends all that is on show as going on: what agents do here, and what they do in
// the chat by themselves.
func (s *Shell) stops(ctx context.Context) {
	s.quiet()
	s.takesBack()
	s.mu.Lock()
	s.said = time.Time{} // there is nothing to turn round any more, or to answer
	clear(s.asks)
	on, runs := s.s, s.goingOn()
	s.mu.Unlock()
	if on != nil {
		s.wentWrong(ctx, on.Stop(ctx, runs...))
	}
}

// goingOn are the runs that are at work in the chat. The lock is held.
func (s *Shell) goingOn() (runs []string) {
	for id, r := range s.runs {
		if r.on && !r.part { // a part ends with the whole
			runs = append(runs, id)
		}
	}
	return runs
}

// may is that agents may use this computer, or no more.
func (s *Shell) may(yes bool) {
	err := s.choices.setOff(!yes)
	s.change(func() {
		s.now.May = yes
		s.now.Talk = slices.DeleteFunc(s.now.Talk, func(e Entry) bool { return e.Do == DoMay && yes })
		s.lets()
	})
	s.kept(err)
}

// lends is that agents may use an app, or may not.
func (s *Shell) lends(app string, yes bool) {
	if app = Clean(app); app == "" {
		return
	}
	err := s.choices.set(app, yes)
	if !yes && s.o.Reel != nil {
		s.o.Reel.Stale()
	}
	s.change(func() {
		s.now.Apps = s.choices.apps()
		s.now.Talk = slices.DeleteFunc(s.now.Talk, func(e Entry) bool { return e.Do == DoApp && e.Of == app && yes })
	})
	s.kept(err)
}

// kept tells them where a choice of theirs could not be kept: it holds until the app ends.
func (s *Shell) kept(err error) {
	if err != nil {
		s.note(Entry{Text: "That holds only until this app ends: " + Clean(err.Error())})
	}
}

// note is something this app tells them by itself.
func (s *Shell) note(e Entry) { s.change(func() { s.notes(e) }) }

// notes is note with the lock held.
func (s *Shell) notes(e Entry) {
	e.Kind, e.Title, e.Text = Note, s.named(e.Title), s.named(e.Text)
	s.enter(e)
}

// named is a text of this app with what people call such a computer in it.
func (s *Shell) named(text string) string {
	if s.o.Called == "" {
		return text
	}
	return strings.ReplaceAll(text, "his computer", "his "+s.o.Called)
}

// talkMost is how much is on show of what was said and done since they spoke last.
const talkMost = 50

// enter adds something to what is on show. The lock is held.
func (s *Shell) enter(e Entry) int {
	s.ids++
	e.ID = s.ids
	s.now.Talk = append(s.now.Talk, e)
	if n := len(s.now.Talk); n > talkMost {
		from := 0
		if onceNote(s.now.Talk[0]) { // it stays until they put it away
			from = 1
		}
		s.now.Talk = slices.Delete(s.now.Talk, from, from+n-talkMost)
	}
	return e.ID
}

// busy is whether an agent is at work. The lock is held.
func (s *Shell) busy() bool {
	for r := range maps.Values(s.runs) {
		if r.on && r.waits == 0 {
			return true
		}
	}
	return false
}
