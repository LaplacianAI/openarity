package speech

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// loud is a voice and a loudspeaker: each letter lasts 50 ms, and the first sound of a
// sentence takes a while to be made.
type loud struct {
	takes time.Duration
	fails error

	mu    sync.Mutex
	held  bool
	made  []string // "en-IN: Hello."
	gave  int      // how many letters of these there are
	ended int      // how many of them nobody wanted any more
	heard []heardAt
	quiet []time.Duration // the gaps between two
	began time.Time
	last  time.Time
}

type heardAt struct {
	words string
	from  time.Duration
	whole bool
}

const letter = 50 * time.Millisecond

func (l *loud) Say(ctx context.Context, words, language string) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		l.mu.Lock()
		l.made = append(l.made, language+": "+words)
		l.mu.Unlock()
		select {
		case <-time.After(l.takes):
		case <-ctx.Done():
			l.mu.Lock()
			l.ended++
			l.mu.Unlock()
			yield(nil, ctx.Err())
			return
		}
		if l.fails != nil {
			yield(nil, l.fails)
			return
		}
		for _, r := range words {
			if !yield([]byte(string(r)), nil) {
				return
			}
			l.mu.Lock()
			l.gave++
			l.mu.Unlock()
		}
	}
}

func (l *loud) Holds(yes bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.held = yes
}

// waits is until it may go on.
func (l *loud) waits(ctx context.Context) error {
	for {
		l.mu.Lock()
		held := l.held
		l.mu.Unlock()
		if !held || ctx.Err() != nil {
			return ctx.Err()
		}
		select {
		case <-time.After(letter / 5):
		case <-ctx.Done():
		}
	}
}

func (l *loud) Play(ctx context.Context, sound iter.Seq2[[]byte, error]) error {
	at := -1
	for b, err := range sound {
		if err == nil {
			err = l.waits(ctx)
		}
		if err != nil {
			return err
		}
		l.mu.Lock()
		if at < 0 {
			at = len(l.heard)
			l.heard = append(l.heard, heardAt{from: time.Since(l.began)})
			if !l.last.IsZero() {
				l.quiet = append(l.quiet, time.Since(l.last))
			}
		}
		l.heard[at].words += string(b)
		l.mu.Unlock()
		select {
		case <-time.After(letter):
		case <-ctx.Done():
			return ctx.Err()
		}
		l.mu.Lock()
		l.last = time.Now()
		l.mu.Unlock()
	}
	if at >= 0 {
		l.mu.Lock()
		l.heard[at].whole = true
		l.mu.Unlock()
	}
	return nil
}

func speaking(l *loud) (*Speaking, *[]error) {
	l.began = time.Now()
	var failed []error
	return &Speaking{Voice: l, Speaker: l, Speaks: func() []string { return []string{"en-IN", "ta-IN"} }, Failed: func(err error) { failed = append(failed, err) }}, &failed
}

func (l *loud) words() (all []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, h := range l.heard {
		all = append(all, h.words)
	}
	return all
}

// passes is so much time, and all that happens in it.
func passes(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

// It is read out while it is written, the first three sentences of it, with no gap between
// two but the first.
func TestAnAnswerIsReadOut(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := &loud{takes: 200 * time.Millisecond}
		s, failed := speaking(l)
		for _, more := range []string{"On", " it. Pri", "ya asks about Friday. It is ", "“வெள்ளி” there. She waits. And ", "so on."} {
			s.Writes("a", more)
			passes(100 * time.Millisecond)
		}
		s.Whole("a")
		if passes(200 * time.Millisecond); !s.On() || l.gave != len([]rune("On it.Priya asks about Friday.It is “வெள்ளி” there.")) {
			t.Errorf("it is said: %v, and %d letters are made as the first sentence is said", s.On(), l.gave)
		}
		passes(10 * time.Second)
		if want := []string{"On it.", "Priya asks about Friday.", "It is “வெள்ளி” there."}; !slices.Equal(l.words(), want) {
			t.Errorf("it said %q, want %q", l.words(), want)
		}
		if first := l.heard[0].from; first != 300*time.Millisecond { // it was whole after 0.1 s
			t.Errorf("it began after %s", first)
		}
		if gap := slices.Max(l.quiet); gap > 20*time.Millisecond {
			t.Errorf("between two it was silent for %s", l.quiet)
		}
		if s.On() || len(*failed) != 0 {
			t.Errorf("it goes on: %v, failed: %v", s.On(), *failed)
		}
		s.Writes("b", "ப்ரியா காத்திருக்கிறார்.\n")
		s.Whole("b")
		passes(10 * time.Second)
		if last := l.made[len(l.made)-1]; last != "ta-IN: ப்ரியா காத்திருக்கிறார்." {
			t.Errorf("it is said as %q", last)
		}
	})
}

// They talk: it is silent at once, and says no more of that. What comes later is said again.
func TestItIsSilentOnceTheyTalk(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := &loud{takes: 100 * time.Millisecond}
		s, failed := speaking(l)
		s.Writes("a", "This is a long sentence. And one more.\n")
		passes(500 * time.Millisecond)
		began := time.Now()
		s.Silent()
		synctest.Wait()
		if quiet := l.last.Sub(began); quiet > letter || s.On() {
			t.Errorf("it is silent %s later", quiet)
		}
		s.Writes("a", "It goes on here.\n")
		s.Whole("a")
		passes(5 * time.Second)
		if got := l.words(); len(got) != 1 || l.heard[0].whole {
			t.Errorf("it said %q", got)
		}
		s.Writes("b", "Something new.\n")
		passes(5 * time.Second)
		if got := l.words(); len(got) != 2 || got[1] != "Something new." || len(*failed) != 0 {
			t.Errorf("then it said %q (%v)", got, *failed)
		}
		s.Silent() // with nothing said it is as silent
		l.takes = time.Hour
		s.Writes("c", "Nobody wants this. Nor this. Nor that.\n")
		passes(time.Second)
		s.Silent()
		if synctest.Wait(); l.ended != 3 {
			t.Errorf("%d of three sentences are made no further", l.ended)
		}
	})
}

// A new message has what waits of an older one left out, but for the one that is said.
func TestOneMessageAfterTheOther(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := &loud{takes: 100 * time.Millisecond}
		s, _ := speaking(l)
		s.Writes("a", "One is said. Two is late by now.\n")
		passes(300 * time.Millisecond)
		s.Writes("b", "Nobody hears this.\n")
		s.Writes("c", "Three comes next.\n")
		s.Writes("b", "Nor that.\n")
		passes(20 * time.Second)
		if want := []string{"One is said.", "Three comes next."}; !slices.Equal(l.words(), want) { // the work went on after "One"
			t.Errorf("it said %q, want %q", l.words(), want)
		}
	})
}

// The last sentence of a message is known to be whole only once nothing more comes of it for a moment. By then a newer
// message may have begun, and that one is still to be said.
func TestALateSentenceMakesNothingOld(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := &loud{takes: 100 * time.Millisecond}
		s, _ := speaking(l)
		s.Writes("a", "One is said late.")
		passes(100 * time.Millisecond)
		s.Writes("b", "Two is ")
		passes(500 * time.Millisecond)
		s.Writes("b", "newer.\n")
		passes(20 * time.Second)
		if got := l.words(); len(got) == 0 || got[len(got)-1] != "Two is newer." {
			t.Errorf("it said %q, want the newer one too", got)
		}
	})
}

// What comes next may be nothing to say, such as code. What was written before it is still the newest then.
func TestWhatIsNotSaidMakesNothingOld(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := &loud{takes: 100 * time.Millisecond}
		s, _ := speaking(l)
		s.Writes("a", "One is said. Two is as well.\n")
		s.Whole("nobody knows")
		s.Writes("b", "```\ngo build\n```\n")
		passes(20 * time.Second)
		if want := []string{"One is said.", "Two is as well."}; !slices.Equal(l.words(), want) {
			t.Errorf("it said %q, want %q", l.words(), want)
		}
	})
}

// An agent says something and goes to work. The last sentence of that is said all the same,
// once nothing more comes.
func TestAMessageThatRests(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := &loud{}
		s, _ := speaking(l)
		s.Writes("a", "I look at")
		passes(2 * time.Second)
		s.Writes("a", " what Dr.")
		passes(2 * time.Second)
		if s.On() {
			t.Errorf("half a sentence is said: %q", l.words())
		}
		s.Writes("a", " Rao wrote")
		s.Writes("a", ".")
		passes(300 * time.Millisecond)
		if s.On() {
			t.Error("it does not wait for more")
		}
		passes(5 * time.Second)
		s.Writes("a", " She asks for Friday.")
		passes(5 * time.Second)
		s.Writes("a", "\n1.")
		passes(5 * time.Second)
		s.Writes("a", " Reply.")
		passes(5 * time.Second)
		if want := []string{"I look at what Dr. Rao wrote.", "She asks for Friday.", "Reply."}; !slices.Equal(l.words(), want) {
			t.Errorf("it said %q, want %q", l.words(), want)
		}
	})
}

// lingers is a loudspeaker that takes a moment to be silent.
type lingers struct {
	*loud
	on, most int
}

func (s *lingers) Play(ctx context.Context, sound iter.Seq2[[]byte, error]) error {
	s.mu.Lock()
	s.on++
	s.most = max(s.most, s.on)
	s.mu.Unlock()
	err := s.loud.Play(ctx, sound)
	if ctx.Err() != nil {
		time.Sleep(3 * letter)
	}
	s.mu.Lock()
	s.on--
	s.mu.Unlock()
	return err
}

// Something new waits until what was before it is silent.
func TestOneVoiceAtATime(t *testing.T) {
	t.Parallel()
	l := &lingers{loud: &loud{}}
	s, _ := speaking(l.loud)
	s.Speaker = l
	says := func(words string) {
		t.Helper()
		for began := time.Now(); !strings.HasSuffix(strings.Join(l.words(), " "), words); time.Sleep(time.Millisecond) {
			if time.Since(began) > 5*time.Second {
				t.Fatalf("it says %q, want %q", l.words(), words)
			}
		}
	}
	s.Writes("a", "This is a long sentence.\n")
	says("Th")
	s.Silent()
	s.Writes("b", "New.\n")
	says(" New.")
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.most != 1 {
		t.Errorf("%d voices are heard at once", l.most)
	}
}

// Where no voice comes they are told once, and the rest of that message is not tried.
func TestAVoiceThatFails(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		no := errors.New("no voice")
		l := &loud{takes: 100 * time.Millisecond, fails: no}
		s, failed := speaking(l)
		s.Writes("a", "One. Two. Three.\n")
		passes(5 * time.Second)
		s.Writes("a", "Four.\n")
		passes(5 * time.Second)
		if len(*failed) != 1 || !errors.Is((*failed)[0], no) || len(l.heard) != 0 || s.On() {
			t.Errorf("they are told %v, and heard %q", *failed, l.words())
		}
		l.fails = nil
		s.Writes("b", "It works again.\n")
		passes(5 * time.Second)
		if !slices.Equal(l.words(), []string{"It works again."}) || len(*failed) != 1 {
			t.Errorf("then they hear %q, and are told %v", l.words(), *failed)
		}
	})
}

// It may be them who talk, or a door. It is silent in the middle of a word until that is known,
// and then goes on from there.
func TestItIsSilentWhileTheyMayTalk(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := &loud{takes: 100 * time.Millisecond}
		s, failed := speaking(l)
		s.Writes("a", "One is cut in the middle. Two waits.\n")
		passes(330 * time.Millisecond)
		s.Holds(true)
		passes(letter)
		half := l.words()
		s.Writes("a", "Three was written meanwhile.\n")
		passes(5 * time.Second)
		if got := l.words(); len(half) != 1 || half[0] == "One is cut in the middle." || !slices.Equal(got, half) || !s.On() {
			t.Errorf("while they may talk it goes on from %q to %q", half, got)
		}
		s.Holds(false)
		passes(10 * time.Second)
		if want := []string{"One is cut in the middle.", "Two waits.", "Three was written meanwhile."}; !slices.Equal(l.words(), want) || len(*failed) != 0 {
			t.Errorf("it said %q, want %q (%v)", l.words(), want, *failed)
		}
		s.Holds(false) // with nothing to say it says nothing
		s.Holds(true)
		began := time.Now()
		s.Writes("b", "They said something new. So this is over.\n")
		if passes(time.Second); s.On() || s.Said(began) != "" { // what nobody heard is not its own voice
			t.Errorf("while they may talk it begins, and %q was said", s.Said(began))
		}
		s.Silent()
		s.Holds(false)
		if passes(5 * time.Second); len(l.words()) != 3 || s.On() {
			t.Errorf("then it says %q", l.words())
		}
		s.Holds(true)
		s.Writes("c", "This waits.\n")
		passes(time.Second)
		s.Holds(false)
		if passes(5 * time.Second); len(l.words()) != 4 || !l.heard[3].whole {
			t.Errorf("what waited is not said: %q", l.words())
		}
		s.Writes("d", "And this is new.\n")
		passes(300 * time.Millisecond)
		s.Holds(true)
		passes(time.Second)
		s.Silent() // in the middle of it
		passes(time.Second)
		s.Holds(false)
		if passes(5 * time.Second); len(l.words()) != 5 || l.heard[4].whole || s.On() {
			t.Errorf("at last it says %q", l.words())
		}
	})
}

// What it says comes back out of the loudspeaker, so it is known for a while.
func TestWhatItSaidOfLate(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := &loud{}
		s, _ := speaking(l)
		began := time.Now()
		if is := s.Said(began); is != "" {
			t.Errorf("it said %q before it said anything", is)
		}
		s.Writes("a", "One is over. Two goes on.\n")
		passes(200 * time.Millisecond)
		if is := s.Said(time.Now()); is != "One is over." {
			t.Errorf("at first it says %q", is)
		}
		passes(700 * time.Millisecond)
		if is := s.Said(began); is != "One is over. Two goes on." {
			t.Errorf("since the beginning it says %q", is)
		}
		if is := s.Said(time.Now()); is != "Two goes on." {
			t.Errorf("just now it says %q", is)
		}
		passes(5 * time.Second)
		if is := s.Said(time.Now().Add(-time.Second)); is != "" {
			t.Errorf("long after that it says %q", is)
		}
	})
}

// Something that no agent wrote is said by itself, and what they write meanwhile after it. It is
// its own voice as any other, and whoever has enough of it ends it.
func TestSomethingElseIsSaidOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := &loud{}
		s, _ := speaking(l)
		once := func(words string) <-chan error {
			over := make(chan error, 1)
			go func() { over <- s.Once(t.Context(), words, l.Say(t.Context(), words, "en-IN")) }()
			return over
		}
		s.Writes("a", "This is an answer that takes long.\n")
		passes(300 * time.Millisecond)
		over := once("A sample.")
		passes(100 * time.Millisecond)
		s.Writes("b", "Another answer.\n")
		if passes(100 * time.Millisecond); !s.On() || !strings.HasSuffix(s.Said(time.Now().Add(-time.Millisecond)), "A sample.") {
			t.Errorf("as it is said it says %q", s.Said(time.Now()))
		}
		if err := <-over; err != nil {
			t.Error(err)
		}
		passes(5 * time.Second)
		if got := l.words(); len(got) != 3 || got[1] != "A sample." || got[2] != "Another answer." || l.heard[0].whole || !l.heard[2].whole || l.heard[2].from < l.heard[1].from+9*letter {
			t.Errorf("it said %q, at %+v", got, l.heard)
		}
		over = once("One that nobody wants to hear to its end.")
		passes(200 * time.Millisecond)
		s.Silent()
		if err := <-over; err != nil || s.On() {
			t.Errorf("they had enough: %v, and it goes on: %v", err, s.On())
		}
		l.fails = errors.New("no voice")
		if err := <-once("Nobody says this."); !errors.Is(err, l.fails) || s.On() {
			t.Errorf("what does not work is told as %v", err)
		}
	})
}

// What is written while they still talk waits, and it is not on for that: whoever talks would seem
// to talk over it, and it would never be said.
func TestItIsNotOnWhileItIsHeld(t *testing.T) {
	t.Parallel()
	l := &loud{}
	s, _ := speaking(l)
	s.Holds(true)
	for i := range 200 {
		if s.Writes(fmt.Sprint(i), "Shall I send it?\n"); s.On() {
			t.Fatal("it is on, and says nothing")
		}
	}
	if s.Holds(false); !s.On() {
		t.Error("it is not said once they are done")
	}
	s.Silent()
}

// inTurn is a voice that makes one after the other, but for what somebody else says ("!").
type inTurn struct{ *loud }

func (v inTurn) Say(ctx context.Context, words, language string) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		if strings.HasSuffix(words, "!") {
			v.mu.Lock()
			v.made = append(v.made, language+": "+words)
			v.mu.Unlock()
			yield([]byte(words), nil) // at once, while the one before is still made
			return
		}
		if earlier := Before(ctx); earlier != nil {
			select {
			case <-earlier:
			case <-ctx.Done():
				yield(nil, ctx.Err())
				return
			}
		}
		for b, err := range v.loud.Say(ctx, words, language) {
			if !yield(b, err) {
				return
			}
		}
	}
}

// A sentence waits for all before it, also where the last of these was done first.
func TestOneIsMadeAfterTheOther(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		l := &loud{takes: time.Second}
		s, _ := speaking(l)
		s.Voice = inTurn{l}
		s.Writes("a", "One. Two! Three.\n")
		made := func(want ...string) {
			t.Helper()
			l.mu.Lock()
			defer l.mu.Unlock()
			slices.Sort(l.made)
			if !slices.Equal(l.made, want) {
				t.Errorf("by now it makes %q, want %q", l.made, want)
			}
		}
		passes(900 * time.Millisecond)
		made("en-IN: One.", "en-IN: Two!")
		passes(200 * time.Millisecond)
		made("en-IN: One.", "en-IN: Three.", "en-IN: Two!")
		s.Silent()
		s.Writes("b", "Four.\n") // which waits for nothing that nobody wants any more
		passes(100 * time.Millisecond)
		made("en-IN: Four.", "en-IN: One.", "en-IN: Three.", "en-IN: Two!")
		passes(5 * time.Second)
		if got := l.words(); !slices.Equal(got[len(got)-1:], []string{"Four."}) {
			t.Errorf("they hear %q", got)
		}
	})
}
