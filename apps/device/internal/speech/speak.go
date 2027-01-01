package speech

import (
	"context"
	"iter"
	"slices"
	"strings"
	"sync"
	"time"
)

// Says is how many samples a second what is said has, else as Rate.
const Says = 24000

// Voice turns words into sound, wherever it does that.
type Voice interface {
	// Say is the sound of some words in a language (Languages), a piece at a time as it is
	// made. An error is the last of it. It ends with ctx.
	Say(ctx context.Context, words, language string) iter.Seq2[[]byte, error]
}

// Speaker is what a computer is heard by.
type Speaker interface {
	// Play plays some sound to its end, or until ctx ends: then it is silent at once.
	Play(ctx context.Context, sound iter.Seq2[[]byte, error]) error
	// Holds has it be silent at once, and for as long as that. What it plays goes on after that
	// where it was.
	Holds(yes bool)
}

// Speaking reads out what agents write while they write it: the first sentences of each
// message, one message after the other. Several goroutines may use it.
type Speaking struct {
	Voice   Voice
	Speaker Speaker
	Speaks  func() []string // as in How.Languages
	// Failed is told why something was not said. It must not wait.
	Failed func(error)

	plays sync.Mutex // one thing at a time: what is over may take a moment to be silent

	mu    sync.Mutex
	said  []message       // those of late, the oldest first
	line  []line          // what is said next
	on    *speaks         // what says it, while it does
	now   string          // the message that is said, by its id
	holds bool            // nothing more is begun for now
	own   []*aloud        // the sentences of late
	made  <-chan struct{} // closed once the sound of all that was written so far is there, or none was
}

// message is one, as far as it was written.
type message struct {
	id   string
	cuts Sentences
	n    int  // how many sentences of it are to be said, or were
	mute bool // nobody wants to hear more of it
	// rests goes off once nothing more came of it for a moment.
	rests *time.Timer
}

// line is a sentence that waits to be said. Its sound is made meanwhile, so that there is no
// gap before it.
type line struct {
	of, words string
	sound     iter.Seq2[[]byte, error]
	drop      func() // the making of it
}

// speaks is one time that something is said, until there is nothing more to say or nobody
// wants to hear it.
type speaks struct {
	ctx  context.Context //nolint:containedctx // it is what ends
	stop func()
}

// aloud is a sentence that was said, and until when.
type aloud struct {
	words string
	until time.Time // none while it is
}

const (
	// saysMost is how many sentences of a message are read out. The rest is on the screen.
	saysMost = 3
	// remembers is how many messages are known: what comes late of one is not taken for a new one.
	remembers = 20
	// restsFor is how long nothing more comes of a message until its last sentence is said, if
	// it ends as one: whoever writes it is at work.
	restsFor = 400 * time.Millisecond
)

// Writes is that more of a message was written, and whether some of it is said, or was.
func (s *Speaking) Writes(id, text string) (some bool) {
	some = s.adds(id, func(c *Sentences) []string { return c.Add(text) })
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.said {
		switch m := &s.said[i]; {
		case m.id != id:
		case m.rests != nil:
			m.rests.Reset(restsFor)
		default:
			m.rests = time.AfterFunc(restsFor, func() { s.adds(id, (*Sentences).Rest) })
		}
	}
	return some
}

// Whole is that all of it is, and whether some of it is said, or was.
func (s *Speaking) Whole(id string) bool { return s.adds(id, (*Sentences).End) }

func (s *Speaking) adds(id string, more func(*Sentences) []string) (some bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.said, func(m message) bool { return m.id == id })
	if i < 0 {
		s.said = append(s.said, message{id: id})
		s.said = s.said[max(0, len(s.said)-remembers):]
		i = len(s.said) - 1
	}
	m := &s.said[i]
	for _, sentence := range more(&m.cuts) {
		if m.mute || m.n == saysMost {
			continue
		}
		if m.n++; m.n == 1 {
			// What was written before is outdated, also the rest of what is said now: the work went on, and
			// words that come after it tell of what is long done. The sentence itself is said to its end.
			s.quiets(id)
		}
		ctx, drop := context.WithCancel(context.Background())
		s.line = append(s.line, line{id, sentence, s.makes(ctx, sentence), drop})
		s.goes()
	}
	return m.n > 0
}

// goes has what stands in line said, unless it is already. The lock is held.
func (s *Speaking) goes() {
	if s.on != nil || len(s.line) == 0 || s.holds { // held, it says nothing, and is not to be taken for one that does
		return
	}
	ctx, stop := context.WithCancel(context.Background())
	s.on = &speaks{ctx, stop}
	go s.says(s.on)
}

// quiets has nothing more said of the messages that are older than one, or of all of them where there is no
// such one. The last sentence of an old message may come late, and what is newer than that stays. The lock is held.
func (s *Speaking) quiets(than string) {
	i := slices.IndexFunc(s.said, func(m message) bool { return m.id == than })
	if i < 0 {
		i = len(s.said)
	}
	for j := range s.said[:i] {
		s.said[j].mute = true
	}
	newer := s.said[i:]
	s.line = slices.DeleteFunc(s.line, func(l line) bool {
		old := !slices.ContainsFunc(newer, func(m message) bool { return m.id == l.of })
		if old {
			l.drop()
		}
		return old
	})
}

// says says what stands in line, one after the other, until there is no more or it waits.
func (s *Speaking) says(on *speaks) {
	defer on.stop()
	for {
		s.mu.Lock()
		if on.ctx.Err() != nil || len(s.line) == 0 || s.holds {
			if s.on == on {
				s.on, s.now = nil, ""
			}
			s.mu.Unlock()
			return
		}
		l := s.line[0]
		s.line, s.now = s.line[1:], l.of
		is := s.begins(l.words)
		s.mu.Unlock()

		context.AfterFunc(on.ctx, l.drop) // nor does it wait for a sound that is still to come
		err := s.play(on.ctx, is, l.sound)
		l.drop()
		s.mu.Lock()
		failed := err != nil && on.ctx.Err() == nil
		if failed { // nor is it tried with the next one, and the next
			s.quiets("")
		}
		s.mu.Unlock()
		if failed && s.Failed != nil {
			s.Failed(err)
		}
	}
}

// begins puts down what is said from now on. The lock is held.
func (s *Speaking) begins(words string) *aloud {
	is := &aloud{words: words}
	s.own = append(s.own, is)
	s.own = s.own[max(0, len(s.own)-2*saysMost):]
	return is
}

// play plays the sound of something, once what was before it is silent.
func (s *Speaking) play(ctx context.Context, is *aloud, sound iter.Seq2[[]byte, error]) error {
	s.plays.Lock()
	defer s.plays.Unlock()
	err := ctx.Err()
	if err == nil {
		err = s.Speaker.Play(ctx, sound)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	is.until = time.Now()
	return err
}

// Once says something that no agent wrote, as at a try of a voice, and in place of all that
// they wrote so far. It returns once that was heard, or nobody wanted to hear more of it: that is
// no error.
func (s *Speaking) Once(ctx context.Context, words string, sound iter.Seq2[[]byte, error]) error {
	ctx2, stop := context.WithCancel(ctx)
	defer stop()
	on := &speaks{ctx2, stop}
	s.mu.Lock()
	s.silent()
	s.on, s.now = on, ""
	is := s.begins(words)
	s.mu.Unlock()
	err := s.play(ctx2, is, sound)
	s.mu.Lock()
	enough := s.on != on
	if !enough {
		s.on = nil
		s.goes() // what was written meanwhile
	}
	s.mu.Unlock()
	if enough && ctx.Err() == nil {
		return nil
	}
	return err
}

type before struct{}

// Before is closed once the sound of what is said before this is made. A voice that makes one
// after the other waits for that: sentences come while others are still made. There may be none.
func Before(ctx context.Context) <-chan struct{} {
	is, _ := ctx.Value(before{}).(<-chan struct{})
	return is
}

// makes is the sound of a sentence, which is made from now on, whoever waits for it (Before). The
// lock is held.
func (s *Speaking) makes(ctx context.Context, sentence string) iter.Seq2[[]byte, error] {
	type piece struct {
		sound []byte
		err   error
	}
	made := make(chan piece, 1<<12) // more than a sentence has
	earlier, all := s.made, make(chan struct{})
	s.made = all
	if earlier != nil {
		ctx = context.WithValue(ctx, before{}, earlier)
	}
	go func() {
		defer func() {
			close(made)
			if earlier != nil { // one that did not wait for it may be done first
				<-earlier
			}
			close(all)
		}()
		for sound, err := range s.Voice.Say(ctx, sentence, Written(sentence, s.Speaks())) {
			select {
			case made <- piece{sound, err}:
			case <-ctx.Done():
				return
			}
		}
	}()
	return func(yield func([]byte, error) bool) {
		for {
			select {
			case p, more := <-made:
				if !more || !yield(p.sound, p.err) || p.err != nil {
					return
				}
			case <-ctx.Done():
				yield(nil, ctx.Err())
				return
			}
		}
	}
}

// Holds is that they may be talking. It is silent until that is known. Where nobody talked it
// goes on where it was.
func (s *Speaking) Holds(yes bool) {
	s.Speaker.Holds(yes)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.holds = yes; !yes {
		s.goes()
	}
}

// Silent is that nobody wants to hear more of what was written so far: they said something
// new, or have read enough.
func (s *Speaking) Silent() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.silent()
}

// silent is the same. The lock is held.
func (s *Speaking) silent() {
	if s.quiets(""); s.on != nil {
		s.on.stop()
		s.on, s.now = nil, ""
	}
}

// On is whether something is said at the moment.
func (s *Speaking) On() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.on != nil
}

// Said is what it says at the moment, and what it said since some time.
func (s *Speaking) Said(since time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var all []string
	for _, a := range s.own {
		if a.until.IsZero() || a.until.After(since) {
			all = append(all, a.words)
		}
	}
	return strings.Join(all, " ")
}
