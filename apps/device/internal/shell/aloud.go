package shell

import (
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// talksFor is how long after they said something aloud an answer is still for their ears.
// What comes later, as from a schedule, surprises nobody: it is on the screen.
const talksFor = 5 * time.Minute

// talked is that they said something, aloud or else by their keyboard.
func (s *Shell) talked(aloud bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.spoke = (time.Time{}); aloud {
		s.spoke = time.Now()
	}
}

// read has more of what an agent writes for them read out, where they want that. The lock is
// held.
func (s *Shell) read(message, text string, whole bool) {
	if message == "" || s.spoke.IsZero() || time.Since(s.spoke) > talksFor || !s.aloud() {
		return
	}
	if s.wrote = message; text != "" {
		s.reads.Writes(message, Tame(text))
	}
	if whole {
		s.reads.Whole(message)
	}
}

// hush is that nobody wants to hear more of what is read out.
func (s *Shell) hush() {
	if s.reads != nil {
		s.reads.Silent()
	}
}

// speaks is what they speak.
func (s *Shell) speaks() []string {
	if s.o.Who == nil {
		return nil
	}
	return s.o.Who.Chosen().Speaks
}

// unread is that something could not be read out.
func (s *Shell) unread(err error) {
	if s.o.Who == nil {
		return
	}
	s.change(func() {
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

// without is what they said of what was heard, without its own words. Where the microphone hears
// both, nobody can tell them apart for sure while they are said at once: there only what ends it
// counts, and what they say once it is over.
func (i itself) without(s *Shell, h speech.Heard) speech.Heard {
	if i.since.IsZero() {
		return h
	}
	said, sofar := s.reads.Said(i.since), h.Words
	theirs, after := speech.Theirs(h.Words, said)
	if i.both {
		surely := after || !i.on && theirs == h.Words
		if quick := understand.Quickly(theirs); quick != understand.Stop && quick != understand.Mute && (s.reads.On() || !surely) {
			theirs = ""
		}
		h.Words, h.Sure = theirs, theirs
		return h
	}
	if all := strings.Fields(sofar); !h.Done && len(all) > 1 { // the last one may be cut
		sofar = strings.Join(all[:len(all)-1], " ")
	}
	if left, _ := speech.Theirs(sofar, said); theirs == "" || left == "" || speech.Echo(theirs) {
		h.Words, h.Sure = "", ""
	}
	return h
}
