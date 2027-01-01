package shell

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/session"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// voice changes what is on show of what they say aloud. The lock is held.
func (s *Shell) voice(f func(v *Voice)) {
	if s.now.Voice != nil {
		now := *s.now.Voice // whoever shows the last one has it still
		f(&now)
		s.now.Voice = &now
	}
}

// wish is that it hears them from now on, or is muted. With once they want something else of
// the microphone, which nobody else has meanwhile.
type wish struct {
	on   bool
	once func()
}

// hear is that it is to hear them, or to be muted. It does not wait. A try has the microphone,
// so it is over with either.
func (s *Shell) hear(yes bool) {
	s.mu.Lock()
	left := s.now.Left != ""
	s.mu.Unlock()
	if yes && left {
		return // nobody is there
	}
	s.muted.Store(!yes) // first, or the end of a try has it hear them again
	s.ends()
	select {
	case s.toHear <- wish{on: yes}:
	default: // nothing hears them here, or they pressed it many times
	}
}

// listens hears them whenever they are not muted, until ctx ends.
func (s *Shell) listens(ctx context.Context) {
	if s.o.Microphone == nil || s.o.Ear == nil {
		return
	}
	h := &speech.Hearing{Ear: s.o.Ear, Names: s.names, Voices: s.o.Tells} // it knows how they pause, also after they were muted
	for {
		select {
		case <-ctx.Done():
			return
		case next := <-s.toHear:
			for on := false; next.on || next.once != nil; {
				if next.once == nil {
					on, next = true, s.unmuted(ctx, h)
					continue
				}
				next.once()
				select {
				case next = <-s.toHear: // which they said meanwhile
				default:
					next = wish{on: on && !s.muted.Load()} // a try leaves it as it was
				}
			}
		}
	}
}

// canHear is whether the ear is there.
func (s *Shell) canHear() bool {
	ear, comes := s.o.Ear.(speech.Comes)
	return !comes || ear.There()
}

// earComes is whether it is on its way. It may be for long. Where they may choose who hears
// them there may be none on this computer.
func (s *Shell) earComes() bool {
	return !s.canHear() && (s.o.Who == nil || s.comes(providers.Hears) >= 0)
}

// unmuted hears them until they mute it again, or want something else of the microphone.
func (s *Shell) unmuted(ctx context.Context, h *speech.Hearing) (next wish) {
	if _, _, linked := s.session(); !linked { // nobody is there to be told
		s.note(Entry{Text: "Link this computer to your team first."})
		return wish{}
	}
	if !s.canHear() {
		s.change(func() {
			if s.earComes() {
				s.notes(Entry{Title: "It can’t hear you yet", Text: "What it hears with is not there yet. You can type meanwhile."})
			} else {
				s.lacks(providers.Hears, Entry{Title: "Nobody hears you yet", Text: "Choose who does. You can type meanwhile."})
			}
		})
		return wish{}
	}
	on, mute := context.WithCancel(ctx) // the microphone alone: what they said before that is heard to its end
	s.mu.Lock()
	if s.now.Left != "" { // they quit since they asked to be heard
		s.mu.Unlock()
		mute()
		return wish{}
	}
	s.mute = mute
	s.mu.Unlock()
	opened, ended := make(chan error, 1), make(chan struct{})
	var over chan struct{} // the same, once it was opened
	go func() {
		defer close(ended)
		sound, err := s.o.Microphone.Listen(on) // they may be asked, and take their time
		if opened <- err; err != nil {
			return
		}
		now := &talk{s: s}
		h.Say = func(is speech.Heard) { now.hears(ctx, is) }
		h.Hear(ctx, sound)
	}()
	defer func() {
		mute()
		s.change(func() { s.voice(func(v *Voice) { v.On = false }) })
		<-ended
	}()
	for {
		select {
		case next := <-s.toHear:
			if !next.on || on.Err() != nil { // it was muted meanwhile, as they signed this computer out
				return next
			}
		case err := <-opened:
			if err != nil {
				if on.Err() == nil {
					s.note(deaf(err))
				}
				return wish{}
			}
			s.change(func() { s.voice(func(v *Voice) { v.On = on.Err() == nil }) })
			opened, over = nil, ended // from here on
		case <-over:
			if on.Err() == nil {
				s.change(func() {
					s.voice(func(v *Voice) { v.On = false })
					s.notes(Entry{Title: "It can’t hear you any more", Text: "The microphone is gone."})
				})
			}
			return wish{}
		}
	}
}

// deaf is why the microphone cannot be used.
func deaf(err error) Entry {
	if errors.Is(err, speech.ErrDeaf) {
		return Entry{Title: "It can’t hear you", Text: "The system does not let it use the microphone.", Do: DoMic}
	}
	return Entry{Title: "It can’t hear you", Text: Clean(err.Error())}
}

// oneName is a name without the signs that end one on a list: to an ear "Dr. Kim" would be two.
func oneName(s string) string {
	return strings.Join(strings.FieldsFunc(Clean(s), func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(".,;?!", r) }), " ")
}

// talk is what they say at the moment, from when they began until they are done.
type talk struct {
	s *Shell
	d Does // what was on show as they began, as a line that they type has it

	itself itself
	stops  bool              // a first look heard a stop as it was read to them
	front  *inFront          // or none, while that is not settled
	mends  []understand.Mend // the names in all of it so far that are written otherwise than they were heard
	rested string            // what they had said as they last paused
	idle   bool              // what they said so far is for no agent
	first  string            // the words that went out already, if any did
	on     *session.Talk     // which are in there
	rest   chan bool         // told whether more goes out, once they are done
	taken  int               // and how often all was taken back by then (Shell.taken)
	app    string            // the app that they had opened by their first words, if they did
	opened chan bool         // and whether it was
	quit   <-chan struct{}   // closed if they quit since they began to talk
}

// heardIn is how long they may have talked before it is known that they do (speech.Hearing.Voices).
// A yes counts for what was on show before that, so it is rather too long than too short.
const heardIn = 250 * time.Millisecond

func (t *talk) hears(ctx context.Context, h speech.Heard) {
	if h.Words == "" && !h.Done {
		t.begins()
		return
	}
	h = t.itself.without(t.s, h)
	if t.itself.maybe {
		if h.Words == "" { // nobody else talked, so far
			return
		}
		t.theirs()
	}
	if h.Words != "" && t.s.reads != nil && t.s.reads.On() {
		t.stops = understand.Quickly(h.Words) == understand.Stop
		t.s.hush() // they say something, so nobody listens
	}
	if h.Done && t.stops && len(strings.Fields(h.Words)) == 1 { // which a second look may take for another word
		h.Words, h.Unsure = "Stop.", false
	}
	var sure []understand.Mend
	t.mends = nil
	if t.d.Ask == 0 { // else it is an answer, and that is what was heard
		h.Words, t.mends = t.spells(h.Words, h.Done || h.Pause)
		h.Sure, sure = t.spells(h.Sure, h.Done || h.Pause)
	}
	switch {
	case h.Done:
		t.done(ctx, h)
	case h.Words != "":
		t.s.change(func() { t.s.voice(func(v *Voice) { v.Words = h.Words }) })
		if h.Pause {
			t.pauses(h.Sure, sure)
			t.rested = h.Sure
		} else {
			t.goesOn(h)
		}
	}
}

// inFront is what the window in front says, and whether that was known in time.
type inFront struct {
	says  string
	known bool
}

// spells is what they said with their names as they write them (Shell.spells). Whether one stands in the
// window in front has to be known for that, so it is as heard until then. goes is that it may go out
// now: only then, and only where there is a name to mend, is that waited for.
func (t *talk) spells(said string, goes bool) (string, []understand.Mend) {
	if _, some := t.s.spells(said, ""); len(some) == 0 {
		return strings.TrimSpace(said), nil
	}
	if t.front == nil {
		within := time.Duration(0)
		if goes {
			within = frontIn
		}
		is := inFront{}
		if is.says, is.known = t.d.ready.Says(within); is.known || goes { // it stays so, as some of it goes out by that
			t.front = &is
		}
	}
	if t.front == nil || !t.front.known {
		return strings.TrimSpace(said), nil
	}
	return t.s.spells(said, t.front.says)
}

// begins is that they began to talk, unless it is this computer that is heard.
func (t *talk) begins() {
	s := t.s
	*t = talk{s: s, itself: s.itself()}
	s.mu.Lock()
	t.quit = s.withdrawn
	if s.open != nil {
		last := s.open.shown[len(s.open.shown)-1]
		t.d.Ask, t.d.MS = last.id, max(0, time.Since(last.at)-heardIn).Milliseconds()
	}
	s.mu.Unlock()
	if !t.itself.maybe {
		t.theirs()
	}
}

// theirs is that it is they who talk. They are asked nothing new from here on, and what is
// read out to them stands still until that is over: it may be a door.
func (t *talk) theirs() {
	s := t.s
	t.itself.maybe = false
	s.holds(true)
	if on, team, _ := s.session(); on != nil {
		go s.looksAtApps(team, appsLately)
		t.d.ready = on.Readies(team)
	}
	s.change(func() {
		s.talking = make(chan struct{})
		s.voice(func(v *Voice) { v.Talks = true })
	})
}

// frontIn is how long something they said waits for the window in front to be read, where a name in it
// may be one that stands there.
const frontIn = 300 * time.Millisecond

// goesOn stands where they say more: at the end of the first words, and before the rest.
// An agent knows by that not to ask yet what they want.
const goesOn = "…"

// appsLately is how long what was seen of the installed apps is good for, as they talk.
const appsLately = time.Minute

// surely is whether what they said so far is for an agent, as far as that is known in time. Else the
// whole of it is weighed (weighs).
func (s *Shell) surely(ctx context.Context, said string) (is, known bool) {
	s.mu.Lock()
	busy, asked := s.underWay(), s.asked()
	s.mu.Unlock()
	if s.o.Meant == nil || asked {
		return true, true
	}
	ctx, done := context.WithTimeout(ctx, frontIn)
	defer done()
	is = s.o.Meant(ctx, said, busy)
	return is, ctx.Err() == nil
}

// pauses has an agent begin on what they said so far, where that is enough to begin on. mends
// are the names in it that were heard otherwise.
func (t *talk) pauses(said string, mends []understand.Mend) {
	s := t.s                           // as the next talk may have begun by the time that this went out
	if quitSince(t.quit) || s.away() { // it was heard as they quit
		return
	}
	on, team, _ := s.session()
	if t.on != nil || t.d.Ask != 0 || on == nil || !understand.Begins(said) {
		return
	}
	if app := s.appIn(said); app != "" { // which takes no agent, unless they say more
		if t.app == "" {
			t.app, t.opened = app, make(chan bool, 1)
			s.change(func() { s.begins(said, true, mends...) })
			go func(opened chan<- bool) { opened <- s.opensApp(team, on, app, said) }(t.opened)
		}
		return
	}
	t.starts(said, mends)
}

// goesOn has an agent begin on what they said up to a pause, or on much that they said without one,
// once it is known that they say more. Who is done by then has all of it go out as one.
func (t *talk) goesOn(h speech.Heard) {
	on, team, _ := t.s.session()
	if t.on != nil || t.app != "" || t.idle || t.stops || t.d.Ask != 0 || on == nil {
		return
	}
	first, paused := t.rested, true
	if more, same := understand.Rest(first, h.Words); !same || more == "" || !understand.GoesOn(first, true) {
		first, paused = h.Sure, false
	}
	if more, same := understand.Rest(first, h.Words); !same || more == "" || !understand.GoesOn(first, paused) {
		return
	}
	is, known := t.s.surely(team, first)
	if t.idle = known && !is; known && is {
		t.starts(first, standing(first, t.mends))
	}
}

// starts has the first words go out, and the rest once they are done.
func (t *talk) starts(said string, mends []understand.Mend) {
	s := t.s
	on, team, _ := s.session()
	if on == nil || quitSince(t.quit) || s.away() {
		return
	}
	var sends func(context.Context) error
	t.first, t.rest = words.Plain(said)+goesOn, make(chan bool, 1)
	mends = standing(t.first, mends)
	t.on, sends = on.Begin(t.first, t.d.ready, heardAs(t.first, mends))
	t.on.GoesOn()
	s.change(func() { s.begins(t.first, true, mends...); t.taken = s.taken })
	go func(rest <-chan bool) {
		err := sends(team)
		if more := <-rest; more && errors.As(err, new(*session.UnsaidError)) {
			return // all of it went out then
		}
		s.wentWrong(team, err)
	}(t.rest)
}

// done is that they said all of it.
func (t *talk) done(ctx context.Context, h speech.Heard) {
	s, whole := t.s, strings.TrimSpace(h.Words)
	if whole != "" && s.aloud() { // before the answer to that is there
		s.o.Microphone.LeaveOut()
	}
	if whole != "" {
		s.kept(s.choices.cameUp(whole, t.mends...))
	}
	s.change(func() {
		if s.talking != nil {
			close(s.talking)
			s.talking = nil
		}
		s.voice(func(v *Voice) { v.Talks, v.Words = false, "" })
		s.offers() // with how long that took
	})
	rest, before := whole, "I said: " // which takes back what was heard of it first
	if t.on != nil {
		if more, same := understand.Rest(t.first, whole); same {
			rest, before = more, goesOn
		}
	}
	if rest != "" || h.Failed != nil { // what was written to what they said before is outdated
		s.hush()
	}
	s.holds(false)
	if quitSince(t.quit) || s.away() { // nothing of it goes out any more
		if t.on != nil {
			t.on.Over()
			t.rest <- false
		}
		return
	}
	quick := understand.Quickly(rest)
	goes := t.on != nil && h.Failed == nil && rest != "" && quick != understand.Stop && quick != understand.Mute && !s.took(t.taken)
	if t.on != nil {
		defer func() { t.rest <- goes }()
		if !goes { // once all that comes of it is done: a stop, or that the rest was not heard
			defer t.on.Over()
		}
	}
	switch {
	case h.Failed != nil && ctx.Err() == nil:
		text := "Say it again."
		if whole != "" {
			text = "It heard “" + understand.Heard(whole, t.mends) + "”, and then it lost you. " + text
		}
		s.note(Entry{Title: "Not all of that was heard", Text: text})
		if t.on != nil { // half a sentence is nothing to go by
			s.stops(ctx)
		}
	case t.on == nil && t.app != "" && act.AppOf([]string{t.app}, understand.App(whole)) != "":
		go func(opened <-chan bool, d Does) {
			if !<-opened { // an agent may know another way
				s.does(ctx, d, true)
			}
		}(t.opened, Does{Do: DoSay, Text: whole, ready: t.d.ready, mends: t.mends})
	case t.on == nil:
		if t.d.Do, t.d.Text, t.d.mends = DoSay, whole, t.mends; h.Unsure && s.doubts(whole, t.d) || s.overheard(whole, t.d) {
			return
		}
		s.weighs(ctx, t.d)
	case goes:
		s.change(func() { s.saidOn(t.first, whole, t.mends) })
		on, heard := t.on, heardAs(whole, t.mends) // t is of what they say next by the time that it is sent
		if _, team, _ := s.session(); team != nil {
			go func() { s.wentWrong(team, on.End(team, before+rest, whole, heard)) }()
		}
	case quick == understand.Stop && t.on != nil:
		s.stops(ctx) // before anybody goes on with the first words
	case quick == understand.Stop:
		go s.stops(ctx)
	case quick == understand.Mute:
		s.hear(false)
	}
}

// saidOn has what they said on show as a whole, where its first words were. The lock is held.
func (s *Shell) saidOn(first, whole string, mends []understand.Mend) {
	for i, e := range s.now.Talk {
		if e.Kind == Said && e.Text == first {
			s.now.Talk[i].Text, s.now.Talk[i].Mends = whole, standing(whole, mends)
			return
		}
	}
}

// silent waits until they are done with what they say. Nobody asks them anything meanwhile,
// and so nothing is sent or deleted either, or done in an app they were not asked about.
func (s *Shell) silent(ctx context.Context) error {
	for {
		s.mu.Lock()
		over := s.talking
		s.mu.Unlock()
		if over == nil {
			return ctx.Err()
		}
		select {
		case <-over:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
