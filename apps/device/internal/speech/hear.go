package speech

import (
	"context"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// Hearing is their voice on its way to words.
type Hearing struct {
	Ear Ear
	// Names gives the words on the screen in front of them, as they begin to talk. It may
	// take a while: what is heard until then goes without. There may be none.
	Names func(ctx context.Context) []string
	// Voices tells a voice from another sound, from a new one's start on. Without it whatever is
	// louder than the room is taken for one.
	Voices func() Tells
	// Say is given what they say, one after the other. The next pass over the sound waits
	// until it returns.
	Say func(Heard)

	pauses   measured // of theirs, between words
	passes   measured // of the ear, over some sound
	patience int      // how often in a row, about, one took longer than it might
}

const (
	kept  = second / 3 / frame * frame // from before they are heard to talk, so that no first sound is lost
	woken = second/frame*frame + kept  // and until it is known whether that is a voice
	tail  = second * 8 / 100           // a pass has to go so far past their last word to have all of it
	least = second / 2                 // what is worth a pass
	step  = second * 16 / 100          // a pass for so much more of them
	talks = second * 45 / 1000         // so much silence is none: a pass that begins in it would only delay the one after their last word

	// cuts is after how much sound a pause ends a part, which is not gone over again. An
	// ear takes half a minute at most, so where they make no pause it ends at longest.
	cuts    = 15 * second
	longest = 25 * second
	looks   = 5 * second // at how much of its end it is looked for a quiet place then
)

// Hear hears them until sound ends, as they mute, or ctx does. While nobody talks nothing
// of it is kept but a moment, and no ear is given any. Whoever says something and mutes
// it right after that said it: it is heard to its end. In the middle of a word they gave it
// up, and that is over with no words, as with ctx. Once it returns nothing more is said (Say).
func (h *Hearing) Hear(ctx context.Context, sound <-chan []byte) {
	var r room
	var rest, before []byte
	var tells Tells // while something is loud, and is no voice yet
	above := float64(aboveRoom)
	if h.Voices != nil && h.Voices() != nil {
		above = besides
	}
	var now *talk
	last := make(chan struct{}) // closed once all of the one before is said
	close(last)
	defer func() {
		if now != nil {
			now.drop()
		}
		<-last
	}()
	for {
		var piece []byte
		var more bool
		select {
		case <-ctx.Done():
			return
		case piece, more = <-sound:
			if !more {
				if now != nil && now.muted() {
					now = nil
				}
				return
			}
		}
		for rest = append(rest, piece...); len(rest) >= frame; rest = rest[frame:] {
			f := rest[:frame]
			if now != nil {
				if now.hears(f) {
					if now.noise { // or the same would be taken for a voice again
						r.lately = now.lately[max(0, len(now.lately)-lately):]
					}
					now = nil
				}
				continue
			}
			before = append(before, f...)
			loud := r.hears(f, above)
			switch {
			case tells != nil:
				before = before[max(0, len(before)-woken):]
				if loud = tells(f); !loud && r.loud == 0 { // it is over, and nobody said a word
					tells = nil
				}
			default:
				before = before[max(0, len(before)-kept):]
				if loud && h.Voices != nil {
					if tells = h.Voices(); tells != nil {
						loud = tells(before)
					}
				}
			}
			if loud {
				now = h.begins(ctx, before, r.floor, last)
				now.tells = tells
				last, r.loud, before, tells = now.over, 0, nil, nil
			}
		}
	}
}

// talk is one time that they talk, from its first word on.
type talk struct {
	h      *Hearing
	ctx    context.Context //nolint:containedctx // ends with the talk
	drop   context.CancelFunc
	floor  float64       // how loud the room is
	tells  Tells         // whether that is a voice, or none
	lately []float64     // how loud each frame of the last seconds was
	noise  bool          // the room is louder than it was as they began
	news   chan struct{} // something came
	over   chan struct{} // closed once all of it is said

	mu     sync.Mutex
	sound  []byte // of the part they are at
	spoke  int    // where in it they were heard last
	silent int    // how much came since
	peak   float64
	done   bool
	ends   time.Time // when no pass goes on any more, once they are done
	names  []string
	upto   int    // how much of the part was gone over
	none   int    // and how much of it an ear heard no word in
	words  string // and what was heard in it
	unsure bool   // it may be something else
	again  bool   // and is to be gone over with more care
	parts  string // what was heard in those before
	rested int    // where they were heard last before a pause after which they went on
	going  *going // the pass over the network, while there is one
}

// going is a pass that goes over the network, up to where they were heard last. It takes so
// long that another one may be needed before it is over.
type going struct {
	spoke int
	drop  func()
	gone  bool // nobody waits for it any more
}

func (h *Hearing) begins(ctx context.Context, before []byte, floor float64, after <-chan struct{}) *talk {
	t := &talk{h: h, floor: floor, news: make(chan struct{}, 1), over: make(chan struct{}), sound: append([]byte(nil), before...), spoke: len(before)}
	t.ctx, t.drop = context.WithCancel(ctx)
	if h.Names != nil {
		go func() {
			names := h.Names(t.ctx)
			t.mu.Lock()
			defer t.mu.Unlock()
			t.names = names
		}()
	}
	go t.listens(after)
	return t
}

// hears adds what came, and is whether they are done.
func (t *talk) hears(f []byte) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sound = append(t.sound, f...)
	v := loudness(f)
	t.peak = max(v, t.peak*fades)
	if t.lately = append(t.lately, v); len(t.lately) > steady {
		t.lately = t.lately[1:]
		if low, high := spread(t.lately); high < changes*low {
			t.floor, t.noise = low, true
		}
	}
	talks, above := true, 2.
	if t.tells != nil {
		talks, above = t.tells(f), besides
	}
	if talks && v > max(voice/2, t.peak*quieter, above*t.floor) {
		gap := lasts(t.silent)
		if gap >= paused { // they went on: so this is how they talk
			t.h.pauses.add(gap)
		}
		if gap >= rests {
			t.rested = t.spoke
		}
		t.drops(gap < rests && t.going != nil && t.going.spoke == t.spoke) // it was no pause
		t.spoke, t.silent = len(t.sound), 0
	} else {
		t.silent += len(f)
		t.drops(lasts(t.silent) >= rests && t.going != nil && t.going.spoke != t.spoke) // they said more
	}
	if nobody := t.none > wordless; nobody || lasts(t.silent) >= t.waits() {
		t.noise = t.noise || nobody
		t.isDone()
	}
	select {
	case t.news <- struct{}{}:
	default:
	}
	return t.done
}

// drops gives up the pass that goes on, if so: the next one has all of it, and does not wait.
// The lock is held.
func (t *talk) drops(so bool) {
	if so && !t.going.gone {
		t.going.gone = true
		t.going.drop()
	}
}

// isDone is that nothing more comes. The lock is held.
func (t *talk) isDone() { t.done, t.ends = true, time.Now().Add(stuck) }

// muted is whether they were silent as nothing more came, and so are done.
func (t *talk) muted() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.silent < tail {
		return false
	}
	t.isDone()
	select {
	case t.news <- struct{}{}:
	default:
	}
	return true
}

const (
	// quieter is how much quieter than their loudest a voice may get and still be one. A
	// bang fades, a frame after the other, or they would be too quiet beside it for ever.
	quieter = .08
	fades   = .99
	paused  = 100 * time.Millisecond
	// rests is how long a pause is after which what they said before it stands by itself, also
	// where they went on by the time it is known.
	rests = 250 * time.Millisecond

	// A voice is now loud and now soft: over so many frames three times as loud as at its
	// softest, and in an empty hall twice. What changes less is the room, as once a fan is on:
	// hiss and hum do hardly, and rumble does twice. So is what no word was heard in for so
	// long, as music.
	steady   = 3 * 50
	changes  = 2 // times
	wordless = 5 * second

	// soonest is how long a silence is at least before they are done, and it grows by so much of a
	// hundred of the time they talk beyond what a short request takes, up to longer. After what is
	// not said to its end it is unsaid. On speech that others recorded half a second cut every other
	// request, and one that grows cut none.
	soonest = 500 * time.Millisecond
	short   = 3 * time.Second
	thinks  = 40
	longer  = 1500 * time.Millisecond
	unsaid  = 2500 * time.Millisecond

	// stuck is how long a pass may take whatever is known of the ear, and all of those that
	// begin once they are done. Nobody is asked anything until then.
	stuck = 10 * time.Second
)

var (
	// goesOn ends what is not said to its end, and whole is all there is to say.
	goesOn = regexp.MustCompile(`(?i)\b(?:and|or|but|to|the|a|an|that|this|with|for|from|by|of|in|into|on|onto|at|as|than|is|are|my|your|if|because|so|then|like|called|named|tell|say|um|uh)$`)
	// breaksOff is how an ear marks that they stopped on the way.
	breaksOff = regexp.MustCompile(`(?:[,;:\x{2026}\x{2013}\x{2014}-]|\.\.\.)$`)
	whole     = regexp.MustCompile(`(?i)^(?:yes|no|stop|cancel|send it|scroll (?:up|down)|go back|undo (?:it|that|this)|(?:zoom|log|sign) in|(?:turn|switch) (?:it|this|that) on|(?:do|open|close|delete|copy|try|read) (?:that|this)|mute)$`)
)

// waits is how long a silence means that they are done. It goes by how they pause, and by
// what they said. The lock is held.
func (t *talk) waits() time.Duration {
	wait := between(soonest, t.h.pauses.most(420*time.Millisecond)*14/10, 1100*time.Millisecond)
	if talked := lasts(t.spoke); talked > short || t.parts != "" { // who says much stops to think
		wait = between(wait, soonest+(talked-short)*thinks/100, longer)
	}
	if t.upto < t.spoke+tail {
		return wait // it is not known yet what they said last
	}
	switch said := words.Plain(t.words); {
	case t.parts == "" && whole.MatchString(said): // "undo that" too, though it ends as what goes on does
		return between(300*time.Millisecond, wait*2/3, 700*time.Millisecond)
	case goesOn.MatchString(said), breaksOff.MatchString(strings.TrimSpace(t.words)):
		return unsaid
	}
	return wait
}

// pass is some sound to go over.
type pass struct {
	sound []byte
	names []string
	spoke int
	pause bool // all of what they said is in it, and then nothing
	again bool // it was gone over already, and the ear was not sure
	cut   int  // the part ends with it, after so much
}

// next waits until there is something to go over. It gives nothing once all of it is.
func (t *talk) next() (p pass, more bool) {
	for {
		t.mu.Lock()
		n := len(t.sound)
		p = pass{sound: t.sound[:n:n], names: t.names, spoke: t.spoke}
		p.pause = t.spoke > 0 && n >= t.spoke+tail
		switch {
		case p.pause && t.upto < t.spoke+tail:
			more = true
			if n > cuts {
				p.cut = n
			}
		case p.pause && t.again:
			p.again, more = true, true
		case t.done:
			t.mu.Unlock()
			return p, false
		case n > longest:
			p.cut = quietest(t.sound)
			p.sound, more = p.sound[:p.cut], true
		default:
			more = !t.h.far() && t.spoke > 0 && n >= least && n-t.upto >= step && n-t.spoke < talks
		}
		t.mu.Unlock()
		if more {
			return p, t.ctx.Err() == nil
		}
		select {
		case <-t.news:
		case <-t.ctx.Done():
			return p, false
		}
	}
}

// quietest is a place near the end of some sound where nobody is in the middle of a word,
// if there is one.
func quietest(sound []byte) int {
	const wide = 5 // frames
	at, least := len(sound), 2.0
	for i := (len(sound) - looks) / frame * frame; i+wide*frame <= len(sound); i += frame {
		if v := loudness(sound[i : i+wide*frame]); v < least {
			at, least = i+wide/2*frame, v
		}
	}
	return at
}

// listens goes over what they say, again and again, until they are done.
func (t *talk) listens(after <-chan struct{}) {
	defer close(t.over)
	defer t.drop()
	<-after
	t.h.Say(Heard{})
	var failed error
	for tries := 0; ; {
		p, more := t.next()
		if !more {
			break
		}
		began := time.Now()
		ctx, end := context.WithDeadline(t.ctx, t.until(p))
		goes := &going{spoke: p.spoke, drop: end}
		if p.pause && p.cut == 0 && t.h.far() {
			t.mu.Lock()
			t.going = goes
			t.mu.Unlock()
		}
		said, unsure, err := t.h.Ear.Words(ctx, p.sound, How{Names: p.names, Careful: p.again})
		late := ctx.Err() != nil
		end()
		if t.ctx.Err() != nil {
			break
		}
		t.mu.Lock()
		t.going = nil
		t.mu.Unlock()
		if goes.gone && err != nil {
			continue
		}
		t.h.took(p, time.Since(began), late, err)
		if failed = err; err == nil {
			if !p.again {
				t.h.passes.add(time.Since(began))
			}
			t.heard(p, said, unsure)
			tries = 0
			continue
		}
		if tries++; p.again { // the first look stands, and what it was unsure of
			failed, tries = nil, 0
		}
		t.mu.Lock()
		t.names = nil // some ears say what they are told over and over, and never end
		t.again = false
		if !p.pause || tries > 1 {
			t.upto = len(p.sound) // the next pass has this in it. After the last one, what was heard before stands
		}
		if tries > 1 && p.cut > 0 { // nor can the part end here, and it only gets longer
			t.isDone()
		}
		t.mu.Unlock()
	}
	end := Heard{Done: true}
	if t.ctx.Err() == nil {
		t.mu.Lock()
		end.Words, end.Unsure = joined(t.parts, t.words), t.unsure
		t.mu.Unlock()
		end.Sure, end.Failed = end.Words, failed
	}
	t.h.Say(end)
}

// Far is an ear that is somewhere else. It is asked at pauses alone: each pass would go over
// the network, and has to be paid for.
type Far interface{ Far() bool }

func (h *Hearing) far() bool {
	ear, is := h.Ear.(Far)
	return is && ear.Far()
}

// stepsIn is how much longer one may take that is somewhere else. Within that another one
// steps in where it does not answer.
const stepsIn = 3 * time.Second

// late is when a pass has to be stuck: long after the slowest of late were done. With care
// one takes two or three times as long. An ear may be slower than anyone knew, as while
// this computer draws something large. So each that was late gives the next more time.
func (h *Hearing) late(p pass) time.Duration { return min(h.usual(p)<<h.patience, stuck) }

// usual is late where none was of late. One that is somewhere else may have another step in.
func (h *Hearing) usual(p pass) time.Duration {
	most := between(time.Second, 4*h.passes.most(400*time.Millisecond), 5*time.Second) + lasts(len(p.sound))/5
	if h.far() {
		most += stepsIn
	}
	return most
}

// until is late, as a time.
func (t *talk) until(p pass) time.Time {
	at := time.Now().Add(t.h.late(p))
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done && t.ends.Before(at) {
		return t.ends
	}
	return at
}

// patient is how many times it may double.
const patient = 3

// took is how long a pass was at it, and whether it was given up. One in the usual time has
// the next one wait no longer than that.
func (h *Hearing) took(p pass, d time.Duration, late bool, err error) {
	switch {
	case late:
		h.patience = min(h.patience+1, patient)
	case err == nil && d <= h.usual(p):
		h.patience = 0
	}
}

// heard is what a pass found.
func (t *talk) heard(p pass, said string, unsure bool) {
	t.mu.Lock()
	h := Heard{Words: joined(t.parts, said), Sure: joined(t.parts, agreed(t.words, said)), Pause: p.pause && (t.spoke == p.spoke || t.rested == p.spoke), Unsure: unsure}
	t.unsure, t.again = unsure, unsure && p.pause && !p.again && p.cut == 0 && !t.h.far()
	switch {
	case t.again: // two that heard the same wrong are no surer
		h.Sure = t.parts
	case p.pause || p.cut > 0:
		h.Sure = h.Words
	}
	t.upto, t.none, t.words = len(p.sound), 0, said
	if words.Plain(said) == "" {
		t.none = len(p.sound)
	}
	if p.cut > 0 {
		t.parts, t.words = h.Words, ""
		t.sound = append([]byte(nil), t.sound[p.cut:]...)
		t.spoke, t.upto, t.none, t.rested = max(0, t.spoke-p.cut), 0, 0, 0
	}
	t.mu.Unlock()
	if h.Words != "" {
		t.h.Say(h)
	}
}

func joined(a, b string) string { return strings.TrimSpace(a + " " + b) }

// agreed is the words at the start of what was heard that the pass before heard as well.
// An ear often changes its mind about the last word or two, and hardly about those before.
func agreed(before, now string) string {
	a, b := strings.Fields(before), strings.Fields(now)
	n := 0
	for n < min(len(a), len(b)) && strings.EqualFold(words.Plain(a[n]), words.Plain(b[n])) {
		n++
	}
	return strings.Join(b[:n], " ")
}
