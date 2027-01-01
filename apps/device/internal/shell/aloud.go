package shell

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// talksFor is how long after they said something aloud an answer to it is still for their ears.
// What comes later surprises nobody: it is on the screen.
const talksFor = 5 * time.Minute

// readOut is a run, as far as it is read out.
type readOut struct {
	since time.Time // when they said aloud what it answers, or none: it is for their eyes alone
	known bool      // whether it is known what it answers
	id    string    // what it writes at the moment, as far as it did, and when that began
	text  string
	from  time.Time
	over  bool  // nothing more comes of it
	shown []int // the entries of what it said
}

// early is how long some of a run may be there before it is known what it answers: that comes
// another way.
const early = 3 * time.Second

func (s *Shell) out(run string) *readOut {
	if s.outs[run] == nil {
		s.outs[run] = &readOut{}
	}
	return s.outs[run]
}

// Reaches is as session.Person says.
func (p person) Reaches(runs []string, said time.Time) {
	p.change(func() {
		if said.Before(p.enough) { // they typed, left or had enough before it was known what answers it
			said = time.Time{}
		}
		for _, run := range runs {
			t := p.out(run)
			late := !t.known && t.since.IsZero() // what there is of it was for nobody's ears so far
			if t.known, t.since = true, said; late && t.text != "" && time.Since(t.from) < early {
				p.reading(t, t.text, t.over)
			}
			p.forgetsOut(run)
		}
	})
}

// forgetsOut forgets a run that is over, once it is known what it answered. The lock is held.
func (s *Shell) forgetsOut(run string) {
	maps.DeleteFunc(s.outs, func(id string, t *readOut) bool {
		return t.over && (id == run && t.known || time.Since(t.from) > early)
	})
}

// joins is that a run began by itself. One that began while another one was at something they
// said aloud has a part of that, as an agent handed it on. The lock is held.
func (s *Shell) joins(run string) {
	for other, t := range s.outs {
		if other != run && !t.since.IsZero() && s.runs[other].on && !s.out(run).known {
			s.out(run).since = t.since
		}
	}
}

// read has more of what a run writes for them read out, where they said aloud what it answers.
// The lock is held.
func (s *Shell) read(run, message, text string, whole bool) {
	t := s.out(run)
	if message != "" && message != t.id {
		t.id, t.text, t.from = message, "", time.Now()
	}
	t.text += text
	s.reading(t, text, whole)
}

func (s *Shell) reading(t *readOut, text string, whole bool) {
	if t.id == "" || t.since.IsZero() || time.Since(t.since) > talksFor || !s.aloud() {
		return
	}
	some := text != "" && s.reads.Writes(t.id, Tame(text))
	if whole {
		some = s.reads.Whole(t.id)
	}
	at := slices.IndexFunc(s.now.Talk, func(e Entry) bool { return e.Kind == Agent && e.ID == s.begun[t.id] })
	if some && at >= 0 { // where nothing of it can be said, as of code, VoiceOver has to tell of it
		s.now.Talk[at].Aloud = true
	}
}

// hush is that nobody wants to hear more of what was written so far.
func (s *Shell) hush() {
	if s.reads != nil {
		s.reads.Silent()
	}
}

// quiet is that nobody wants to hear more of any run either, until they say something aloud
// again: they typed, had enough, or left their computer.
func (s *Shell) quiet() {
	s.mu.Lock()
	s.forEyes()
	s.mu.Unlock()
	s.hush()
}

// forEyes has nothing more of any run read out, also of one that answers what they said by now.
// The lock is held.
func (s *Shell) forEyes() {
	s.enough = time.Now()
	for _, t := range s.outs {
		t.known, t.since = true, time.Time{}
	}
}

// theySpeak is what they speak.
func (s *Shell) theySpeak() []string {
	if s.o.Who == nil {
		return nil
	}
	return s.o.Who.Chosen().Speaks
}

// unread is that something could not be read out. The rest of it is not tried either.
func (s *Shell) unread(err error) {
	if s.o.Who == nil {
		return
	}
	s.change(func() {
		s.forEyes()
		for i := range s.now.Talk {
			s.now.Talk[i].Aloud = false
		}
		s.lacks(providers.Says, Entry{Title: "Not read out", Text: sentence(Clean(err.Error())) + "."})
	})
}

// aloud is whether answers are read out, as they want it.
func (s *Shell) aloud() bool {
	return s.reads != nil && (s.o.Who == nil || !s.o.Who.Chosen().Quiet)
}

// holds has nothing more read out while they may be talking.
func (s *Shell) holds(yes bool) {
	if s.reads != nil {
		s.reads.Holds(yes)
	}
}

// itself is how this computer hears itself while they talk, or may.
type itself struct {
	since time.Time // it said something since then, or none
	both  bool      // the microphone hears that as well
	on    bool      // it was talking as they began
	maybe bool      // it may be that alone which is heard, and nobody talks
}

// rings is how long after its last word it may still hear itself.
const rings = time.Second

// itself is how it hears itself as they begin to talk, or seem to.
func (s *Shell) itself() itself {
	since := time.Now().Add(-rings)
	if s.reads == nil || s.reads.Said(since) == "" {
		return itself{}
	}
	both := !s.o.Microphone.Alone()
	return itself{since: since, both: both, on: s.reads.On(), maybe: both}
}

// without is what they said of what was heard, without its own words. Where macOS took these out
// some may be left while it talks. Where the microphone hears both, nobody can tell them apart
// while they are said at once: there only what ends it counts, and what they say after it.
func (i itself) without(s *Shell, h speech.Heard) speech.Heard {
	if i.since.IsZero() || !i.both && !i.on {
		return h
	}
	said, sofar := s.reads.Said(i.since), h.Words
	theirs, after := speech.Theirs(h.Words, said)
	if i.both {
		surely := after || !i.on && theirs == h.Words
		switch understand.Quickly(theirs) {
		case understand.Stop, understand.Mute:
			surely = after || !has(said, theirs) // it may be about to say so itself
		case understand.None, understand.Back, understand.Down, understand.Up, understand.Wait:
		}
		if !surely {
			theirs = ""
		}
		h.Words, h.Sure = theirs, theirs
		return h
	}
	if all := strings.Fields(sofar); !h.Done && len(all) > 1 { // the last one may be cut
		sofar = strings.Join(all[:len(all)-1], " ")
	}
	if left, _ := speech.Theirs(sofar, said); (theirs == "" || left == "" || speech.Echo(theirs)) && !s.replies(h, said) {
		h.Words, h.Sure = "", ""
	}
	return h
}

// has is whether all the words of one text stand in another.
func has(text, some string) bool {
	all := words.Of(text)
	return !slices.ContainsFunc(words.Of(some), func(w string) bool { return !slices.Contains(all, w) })
}

// repliesIn is with how many words of a question they answer it at most, as "the afternoon" to
// "the morning or the afternoon?". More of its own words are an echo.
const repliesIn = 4

// replies is whether they answer what was asked aloud a moment ago, by some of its words. While
// they are asked for a yes on the screen that is no answer to this.
func (s *Shell) replies(h speech.Heard, said string) bool {
	s.mu.Lock()
	asked := s.open != nil
	s.mu.Unlock()
	n := len(strings.Fields(h.Words))
	return h.Done && !asked && n > 0 && n <= repliesIn && strings.HasSuffix(strings.TrimSpace(said), "?") && !speech.Echo(h.Words) && understand.Quickly(h.Words) == understand.None
}
