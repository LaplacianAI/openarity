package shell

import (
	"context"
	"errors"
	"iter"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers"
	"github.com/LaplacianAI/openarity/apps/device/internal/providers/offer"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech"
	"github.com/LaplacianAI/openarity/apps/device/internal/speech/pretend"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// aloud is the voices and the loudspeaker of a computer. A sentence lasts 100 ms, and longer
// where it is slow.
type aloud struct {
	slow  atomic.Bool
	fails atomic.Bool
	late  atomic.Bool
	held  atomic.Bool

	mu   sync.Mutex
	said []string // "en-IN: Hello.", and with "…" where it was not to go on
}

func (a *aloud) For(language string) string {
	return map[string]string{"en-IN": "Rishi", "ta-IN": "Vani", "en-US": "Samantha"}[language]
}

func (a *aloud) Say(_ context.Context, words, language string) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		if a.fails.Load() {
			yield(nil, errors.New("the voices do not answer"))
			return
		}
		if a.late.Load() {
			time.Sleep(tryLate + 100*time.Millisecond)
		}
		yield([]byte(language+": "+words), nil)
	}
}

func (a *aloud) Holds(yes bool) { a.held.Store(yes) }

func (a *aloud) Play(ctx context.Context, sound iter.Seq2[[]byte, error]) error {
	for words, err := range sound {
		if err != nil {
			return err
		}
		a.mu.Lock()
		at := len(a.said)
		a.said = append(a.said, string(words)+"…")
		a.mu.Unlock()
		lasts := 100 * time.Millisecond
		if a.slow.Load() {
			lasts = 20 * time.Second
		}
		select {
		case <-time.After(lasts):
		case <-ctx.Done():
			return ctx.Err()
		}
		a.mu.Lock()
		a.said[at] = string(words)
		a.mu.Unlock()
	}
	return nil
}

func (a *aloud) words() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.said)
}

// until waits until something was read out.
func (a *aloud) until(t *testing.T, want ...string) {
	t.Helper()
	for began := time.Now(); !slices.Equal(a.words(), want); time.Sleep(time.Millisecond) {
		if time.Since(began) > 5*time.Second {
			t.Fatalf("it reads out %q, want %q", a.words(), want)
		}
	}
}

func reads(m *mic, v *aloud, folder string) func(o *Options) {
	return func(o *Options) {
		mayChoose(m, folder)(o)
		o.Who = providers.New(providers.Own{Ear: m, Model: small{yes: .9}, Voice: v}, keys.Of)
		o.Ear, o.Voice, o.Speaker, o.Voices = o.Who.Ear(), o.Who.Voice(), v, "Voices of macOS"
	}
}

func readsOut(t *testing.T, s *team, m *mic, v *aloud, change func(o *Options)) *app {
	t.Helper()
	a := starts(t, s, func(o *Options) {
		reads(m, v, "")(o)
		if change != nil {
			change(o)
		}
	})
	a.until("it is linked", func(now Shows) bool { return now.Linked != nil && now.Models != nil })
	a.does(Does{Do: DoHear, Yes: true})
	a.until("it hears them", func(now Shows) bool { return now.Voice.On })
	m.says("|400")
	return a
}

// shown is how often something new was on show, once nothing new is for a moment.
func (a *app) shown() int {
	n := func() int {
		a.seen.Lock()
		defer a.seen.Unlock()
		return len(a.all)
	}
	for was := n(); ; was = n() {
		if time.Sleep(200 * time.Millisecond); n() == was {
			return was
		}
	}
}

// An answer to what they said aloud is read out while it is written. What an agent does is
// not, nor what the app itself has to say, nor an answer to what they typed.
//
//nolint:paralleltest // the key store is the process's
func TestAnswersAreReadOut(t *testing.T) {
	m, v := &mic{}, &aloud{}
	s := newTeam(t, func(r *run) {
		switch r.asked {
		case "what is new":
			r.writes("1", "**Priya** asks ")
			r.writes("1", "about Friday. She waits")
			time.Sleep(20 * time.Millisecond)
			r.writes("1", " until noon. Then it is late. And this is on the screen alone.")
		case "and what does she want":
			r.does(`press "Priya Nair"`)
			r.sees()
			r.writes("2", "A yes")
		default:
			r.writes("3", "Nobody hears this.")
		}
	})
	a := readsOut(t, s, m, v, nil)
	m.says("what is new |2000")
	v.until(t, "en-IN: Priya asks about Friday.", "en-IN: She waits until noon.", "en-IN: Then it is late.")
	a.does(Does{Do: DoApp, Text: "Mail", Yes: true})
	m.says("and what does she want |2000")
	v.until(t, "en-IN: Priya asks about Friday.", "en-IN: She waits until noon.", "en-IN: Then it is late.", "en-IN: A yes")
	a.does(Does{Do: DoSay, Text: "typed"})
	a.until("it is answered", says("Nobody hears this."))
	a.does(Does{Do: DoRead})
	a.until("nothing is read out", func(now Shows) bool { return !now.Models.Reads })
	leaves := m.leaves.Load()
	m.says("nor this |3000")
	s.until(t, "it is said", func() bool { return len(s.said) == 4 })
	a.until("all is over", func(now Shows) bool { return !now.Busy && !talks(now) })
	time.Sleep(100 * time.Millisecond)
	if n := len(v.words()); n != 4 || m.leaves.Load() != leaves {
		t.Errorf("it reads out %q, and the microphone was told %d times more", v.words(), m.leaves.Load()-leaves)
	}
	a.does(Does{Do: DoRead, Yes: true})
	a.until("answers are read out", func(now Shows) bool { return now.Models.Reads })
	before := v.words()
	m.says("this again |2000")
	v.until(t, append(before, "en-IN: Nobody hears this.")...)
}

// What an agent says in the chat is read out as well, and what a run came to that wrote
// nothing. What comes long after they said something is on the screen alone.
//
//nolint:paralleltest // the key store is the process's
func TestWhatElseIsReadOut(t *testing.T) {
	m, v := &mic{}, &aloud{}
	s := newTeam(t, func(r *run) {
		if r.asked == "tell me" {
			r.put(stream.Said{Agent: "Max", Text: "It is in the chat."})
			return
		}
		r.ends(stream.RunFinished{Status: stream.StatusSucceeded, Output: "That is all."})
	})
	a := readsOut(t, s, m, v, nil)
	m.says("tell me |2000")
	v.until(t, "en-IN: It is in the chat.")
	m.says("what came of it |2000")
	v.until(t, "en-IN: It is in the chat.", "en-IN: That is all.")
	a.change(func() {
		a.out("slow").since = time.Now().Add(-talksFor - time.Second)
		a.read("slow", "s", "It took all morning.\n", true)
	})
	time.Sleep(100 * time.Millisecond)
	if n := len(v.words()); n != 2 {
		t.Errorf("it reads out %q", v.words())
	}
}

// What answers something they said aloud is read out, and nothing else that comes meanwhile: no
// answer to what they typed before, and nothing that a schedule begins. One that an agent handed
// it to has a part of the answer.
//
//nolint:paralleltest // the key store is the process's
func TestOnlyAnAnswerIsReadOut(t *testing.T) {
	m, v := &mic{}, &aloud{}
	typed, spoken := make(chan struct{}), make(chan struct{})
	s := newTeam(t, func(r *run) {
		switch r.asked {
		case "typed":
			<-typed
			r.writes("t", "This is for their eyes.\n")
		case "what is new":
			r.writes("n", "Coder knows.\n")
			<-spoken
		}
	})
	by := func(run, agent, text string) { // a run that nobody here asked for anything
		s.change(func() {
			s.put(run, stream.RunStarted{Agent: agent})
			s.put(run, stream.TextMessageChunk{MessageID: run, Delta: text + "\n"})
			s.put(run, stream.RunFinished{Status: stream.StatusSucceeded})
		})
	}
	a := readsOut(t, s, m, v, nil)
	a.does(Does{Do: DoSay, Text: "typed"})
	s.until(t, "it is asked", func() bool { return len(s.said) == 1 })
	m.says("what is new |2000")
	v.until(t, "en-IN: Coder knows.")
	by("handed", "Coder", "The build is red.")
	v.until(t, "en-IN: Coder knows.", "en-IN: The build is red.")
	close(typed)
	a.until("what they typed is answered", says("This is for their eyes."))
	close(spoken)
	a.until("all is over", func(now Shows) bool { return !now.Busy && !talks(now) })
	by("night", "Max", "Your report is there.")
	now := a.until("a schedule says something", says("Your report is there."))
	time.Sleep(100 * time.Millisecond)
	if got := v.words(); len(got) != 2 {
		t.Errorf("it reads out %q", got)
	}
	for _, e := range now.Talk {
		if want := e.Text == "Coder knows.\n" || e.Text == "The build is red.\n"; e.Kind == Agent && e.Aloud != want {
			t.Errorf("%q is read out: %v", e.Text, e.Aloud)
		}
	}
}

// The first of an answer may be there before it is known what it answers, and all of it too.
//
//nolint:paralleltest // the key store is the process's
func TestAnAnswerThatIsThereFirst(t *testing.T) {
	m, v := &mic{}, &aloud{}
	a := readsOut(t, newTeam(t, func(*run) {}), m, v, nil)
	p := person{a.Shell, t.Context()}
	reads := func(run, text string, whole bool) { a.change(func() { a.read(run, run, text, whole) }) }
	reads("one", "Priya asks ", false)
	p.Reaches([]string{"one"}, time.Now())
	reads("one", "about Friday.\n", false)
	v.until(t, "en-IN: Priya asks about Friday.")
	reads("two", "She waits.\n", true)
	a.change(func() { a.out("two").over = true; a.forgetsOut("two") })
	p.Reaches([]string{"two"}, time.Now())
	v.until(t, "en-IN: Priya asks about Friday.", "en-IN: She waits.")
	reads("three", "Typed.\n", true)
	p.Reaches([]string{"three"}, time.Time{})
	reads("four", "This was there long before.\n", false)
	a.change(func() { a.out("four").from = time.Now().Add(-early) })
	p.Reaches([]string{"four"}, time.Now())
	reads("four", "And this is new.\n", false)
	v.until(t, "en-IN: Priya asks about Friday.", "en-IN: She waits.", "en-IN: And this is new.")
	reads("five", "This is for their eyes. ", false)
	p.Reaches([]string{"five"}, time.Time{})
	p.Reaches([]string{"five"}, time.Now()) // what they say meanwhile goes to the same run
	reads("five", "And this is for their ears.\n", false)
	v.until(t, "en-IN: Priya asks about Friday.", "en-IN: She waits.", "en-IN: And this is new.", "en-IN: And this is for their ears.")
	a.change(func() {
		if a.outs["two"] != nil || a.outs["one"] == nil {
			t.Errorf("it keeps %v", a.outs)
		}
	})
}

// Whoever leaves their computer, or has enough, hears nothing more of what goes on, also of what
// comes after that.
//
//nolint:paralleltest // the key store is the process's
func TestNothingMoreIsReadOnceTheyHadEnough(t *testing.T) {
	for _, enough := range []Does{{Do: DoHush}, {Do: DoStop}} {
		t.Run(enough.Do, func(t *testing.T) {
			m, v := &mic{}, &aloud{}
			goesOn := make(chan struct{})
			s := newTeam(t, func(r *run) {
				r.writes("1", "I look.\n")
				<-goesOn
				r.writes("2", "Priya asks about Friday.\n")
				r.put(stream.Said{Agent: "Max", Text: "She waits."})
			})
			a := readsOut(t, s, m, v, nil)
			m.says("what is new |2000")
			v.until(t, "en-IN: I look.")
			a.does(enough)
			time.Sleep(50 * time.Millisecond)
			close(goesOn)
			a.until("it goes on", says("She waits."))
			time.Sleep(100 * time.Millisecond)
			if got := v.words(); len(got) != 1 {
				t.Errorf("after %q it reads out %q", enough.Do, got)
			}
		})
	}
}

// They lock their screen, type or have enough right after they said something. It is known only
// then which run answers that, and nobody hears it.
//
//nolint:paralleltest // the key store is the process's
func TestNothingIsReadToWhoeverLeftMeanwhile(t *testing.T) {
	m, v := &mic{}, &aloud{}
	a := readsOut(t, newTeam(t, func(*run) {}), m, v, nil)
	p := person{a.Shell, t.Context()}
	reads := func(run, text string) { a.change(func() { a.read(run, run, text, false) }) }
	said := time.Now()
	reads("one", "Priya asks ")
	a.quiet()
	p.Reaches([]string{"one", "two"}, said)
	reads("one", "about Friday.\n")
	reads("two", "She waits.\n")
	time.Sleep(100 * time.Millisecond)
	if got := v.words(); len(got) != 0 {
		t.Errorf("it reads out %q", got)
	}
	p.Reaches([]string{"two"}, time.Now()) // which they say after that
	reads("two", "Until noon.\n")
	v.until(t, "en-IN: Until noon.")
}

// They say one more thing while an agent is at the first. The run that answers it is read out as it
// comes, and not once more as it is known what it answers.
//
//nolint:paralleltest // the key store is the process's
func TestNothingIsReadTwice(t *testing.T) {
	m, v := &mic{}, &aloud{}
	a := readsOut(t, newTeam(t, func(*run) {}), m, v, nil)
	p := person{a.Shell, t.Context()}
	reads := func(run, text string) { a.change(func() { a.read(run, run, text, false) }) }
	a.change(func() { a.runs["one"] = going{on: true} })
	p.Reaches([]string{"one"}, time.Now())
	a.change(func() { a.joins("two") })
	reads("two", "Priya asks about Friday.\n")
	v.until(t, "en-IN: Priya asks about Friday.")
	p.Reaches([]string{"two"}, time.Now())
	reads("two", "She waits.\n")
	v.until(t, "en-IN: Priya asks about Friday.", "en-IN: She waits.")
}

// Code is not read out. So it does not count as that either, and VoiceOver tells of it.
//
//nolint:paralleltest // the key store is the process's
func TestAnAnswerWithNothingToSay(t *testing.T) {
	m, v := &mic{}, &aloud{}
	s := newTeam(t, func(r *run) {
		r.writes(r.id, map[string]string{"how do I test it": "```\nmake test\n```\n", "and then": "Push it"}[r.asked])
	})
	a := readsOut(t, s, m, v, nil)
	aloud := func(text string) func(now Shows) bool {
		return func(now Shows) bool {
			return slices.ContainsFunc(now.Talk, func(e Entry) bool { return e.Aloud && strings.Contains(e.Text, text) })
		}
	}
	m.says("how do I test it |2000")
	a.until("it is answered", func(now Shows) bool { return says("make test")(now) && !now.Busy })
	time.Sleep(100 * time.Millisecond) // it may be known only then what that answers
	if now := a.until("", func(Shows) bool { return true }); aloud("make test")(now) {
		t.Error("code counts as read out")
	}
	m.says("and then |3000")
	a.until("the end of an answer counts as read out", aloud("Push it"))
	v.until(t, "en-IN: Push it")
}

// They answer what is asked aloud, by some of its words. A longer one is an echo, and so is
// nearly all else that is made of its own words.
//
//nolint:paralleltest // the key store is the process's
func TestAnAnswerByItsOwnWords(t *testing.T) {
	m, v := &mic{}, &aloud{}
	m.alone.Store(true)
	v.slow.Store(true)
	s := newTeam(t, func(r *run) {
		r.writes(r.id, map[string]string{"ask me": "Would you like the morning or the afternoon?\n", "tell me": "Priya comes in the afternoon.\n"}[r.asked])
	})
	a := readsOut(t, s, m, v, nil)
	m.says("ask me |2000")
	v.until(t, "en-IN: Would you like the morning or the afternoon?…")
	m.says("would you like the morning or the |3000") // its first words may be an answer yet
	a.until("nobody talks", func(now Shows) bool { return !talks(now) })
	if !a.reads.On() {
		t.Error("an echo of the question ends it")
	}
	m.says("the afternoon |2000")
	s.until(t, "it is said", func() bool { return len(s.said) == 2 })
	equal(t, "they hear", s.heard(), []string{"ask me", "the afternoon"})
	m.says("tell me |2000")
	v.until(t, "en-IN: Would you like the morning or the afternoon?…", "en-IN: Priya comes in the afternoon.…")
	m.says("the afternoon |2000")
	time.Sleep(100 * time.Millisecond)
	equal(t, "they hear", s.heard(), []string{"ask me", "the afternoon", "tell me"})
	a.reads.Silent()
	m.says("the afternoon |2000") // once it is silent all of it is theirs
	s.until(t, "it is said", func() bool { return len(s.said) == 4 })
}

// What is read out may ask for the same as the screen does. Some of that comes back out of the
// loudspeaker, and is no yes.
//
//nolint:paralleltest // the key store is the process's
func TestAnEchoIsNoYes(t *testing.T) {
	m, v := &mic{}, &aloud{}
	m.alone.Store(true)
	v.slow.Store(true)
	s := newTeam(t, func(r *run) { r.writes("1", "Shall I send it?\n") })
	a := readsOut(t, s, m, v, nil)
	m.says("reply to Priya |2000")
	v.until(t, "en-IN: Shall I send it?…")
	got := make(chan act.Answer, 1)
	go func() {
		is, _ := (person{a.Shell, t.Context()}).Ask(t.Context(), act.Question{Text: "Send “Friday”?", Yes: "Send"}, nil)
		got <- is
	}()
	a.asked("Send “Friday”?")
	time.Sleep(longEnough)
	m.says("send it |2000")
	time.Sleep(100 * time.Millisecond)
	if len(got) != 0 || !a.reads.On() {
		t.Fatalf("its own voice answers %d times, and it goes on: %v", len(got), a.reads.On())
	}
	m.says("yes send it |2000")
	if is := <-got; !is.Yes {
		t.Errorf("what they say is taken as %+v", is)
	}
}

// It says “stop” itself, where the microphone hears both: that stops nothing.
//
//nolint:paralleltest // the key store is the process's
func TestItDoesNotStopItself(t *testing.T) {
	m, v := &mic{}, &aloud{}
	v.slow.Store(true)
	s := newTeam(t, func(r *run) { r.writes("1", "Stop the server first.\n"); time.Sleep(300 * time.Millisecond) })
	a := readsOut(t, s, m, v, nil)
	m.says("what now |2000")
	v.until(t, "en-IN: Stop the server first.…")
	m.says("stop |2000")
	time.Sleep(100 * time.Millisecond)
	if !a.reads.On() || len(s.stopped) != 0 {
		t.Errorf("it goes on: %v, and stopped are %q", a.reads.On(), s.stopped)
	}
	m.says("the server first stop |2000") // which comes after its own words, so it is theirs
	for began := time.Now(); a.reads.On(); time.Sleep(time.Millisecond) {
		if time.Since(began) > 3*time.Second {
			t.Fatal("it does not stop where they say so")
		}
	}
}

// A stop that a second look takes for another word is one still, as it was read to them.
//
//nolint:paralleltest // the key store is the process's
func TestAStopThatIsMisheard(t *testing.T) {
	m, v := &mic{}, &aloud{}
	m.alone.Store(true)
	v.slow.Store(true)
	s := newTeam(t, func(r *run) {
		if r.asked == "what is new" {
			r.writes(r.id, "This takes long.\n")
		}
	})
	a := readsOut(t, s, m, v, nil)
	m.says("what is new |2000")
	v.until(t, "en-IN: This takes long.…")
	now := &talk{s: a.Shell}
	heard := []string{"what is new"}
	for i, is := range []struct{ first, then, want string }{
		{"Stop.", "Stock.", ""},
		{"", "stock is fine", "stock is fine"},
		{"Stop.", "Stop at the shop.", "Stop at the shop."}, // they went on
		{"Stock.", "Stocks.", "Stocks."},
	} {
		if i > 1 {
			m.says("what is new |2000") // so that something is read to them
			heard = append(heard, "what is new")
			s.until(t, "it is read out", func() bool { return len(v.words()) == i && a.reads.On() })
		}
		now.hears(t.Context(), speech.Heard{})
		if is.first != "" {
			now.hears(t.Context(), speech.Heard{Words: is.first})
		}
		now.hears(t.Context(), speech.Heard{Words: is.then, Done: true})
		if is.want != "" {
			heard = append(heard, is.want)
			s.until(t, "it is said", func() bool { return len(s.said) == len(heard) })
		}
		time.Sleep(100 * time.Millisecond)
		if equal(t, "they hear", s.heard(), heard); is.first != "" && a.reads.On() {
			t.Errorf("after %q it reads on", is.first)
		}
	}
}

// What it says at a try of a voice is its own voice too, and comes in place of an answer.
//
//nolint:paralleltest // the key store is the process's
func TestATryOfAVoiceIsItsOwn(t *testing.T) {
	m, v := &mic{}, &aloud{}
	v.slow.Store(true)
	s := newTeam(t, func(r *run) { r.writes("1", "This takes long.\n") })
	a := readsOut(t, s, m, v, nil)
	m.says("what is new |2000")
	v.until(t, "en-IN: This takes long.…")
	a.does(Does{Do: DoTry, For: "says", By: "here", Yes: true})
	v.until(t, "en-IN: This takes long.…", "en-IN: "+samples["en"]+"…")
	m.says("this is how your agents sound |2000")
	time.Sleep(100 * time.Millisecond)
	if equal(t, "they hear", s.heard(), []string{"what is new"}); !a.reads.On() {
		t.Error("the try is over")
	}
	a.does(Does{Do: DoHush})
	if is := a.until("they had enough", went(WentWell)).Models.Try; is.Title != samples["en"] {
		t.Errorf("the try is %+v", is)
	}
}

// It is silent once they talk, stop it, or have read enough. Where the microphone hears its own
// voice as well they have to say so.
//
//nolint:paralleltest // the key store is the process's
func TestItIsSilentOnceTheyTalk(t *testing.T) {
	for name, c := range map[string]struct {
		alone bool
		does  func(a *app, m *mic)
	}{
		"they talk":                         {true, func(_ *app, m *mic) { m.says("no") }},
		"they stop it, and it hears itself": {false, func(_ *app, m *mic) { m.says("this takes stop |2000") }},
		"they type":                         {true, func(a *app, _ *mic) { a.does(Does{Do: DoSay, Text: "typed"}) }},
		"they stop it":                      {true, func(a *app, _ *mic) { a.does(Does{Do: DoStop}) }},
		"they put it away":                  {true, func(a *app, _ *mic) { a.does(Does{Do: DoHush}) }},
		"they want none any more":           {true, func(a *app, _ *mic) { a.does(Does{Do: DoRead}) }},
		"they sign this computer out":       {true, func(a *app, _ *mic) { a.does(Does{Do: DoForget}) }},
	} {
		t.Run(name, func(t *testing.T) {
			m, v := &mic{}, &aloud{}
			v.slow.Store(true)
			s := newTeam(t, func(r *run) { r.writes("1", "This takes long. And so does this. ") })
			m.alone.Store(c.alone)
			a := readsOut(t, s, m, v, nil)
			m.says("what is new |2000")
			v.until(t, "en-IN: This takes long.…")
			a.until("they are done", func(now Shows) bool { return !talks(now) })
			began := time.Now()
			c.does(a, m)
			for a.reads.On() {
				if time.Since(began) > 3*time.Second {
					t.Fatalf("%s: it goes on", name)
				}
				time.Sleep(time.Millisecond)
			}
			time.Sleep(50 * time.Millisecond)
			if got := v.words(); len(got) != 1 {
				t.Errorf("%s: it reads out %q", name, got)
			}
			a.change(func() {
				if len(a.outs) != 0 && a.now.Linked == nil {
					t.Errorf("of a team that is gone it keeps %v", a.outs)
				}
			})
		})
	}
}

// A door, or somebody who coughs: it is silent for a moment and reads on. So it does where it
// hears what is left of its own voice.
//
//nolint:paralleltest // the key store is the process's
func TestItGoesOnWhereNobodyTalked(t *testing.T) {
	m, v := &mic{}, &aloud{}
	m.alone.Store(true)
	v.slow.Store(true)
	s := newTeam(t, func(r *run) { r.writes("1", "This takes long. And so does this. ") })
	a := readsOut(t, s, m, v, nil)
	if n := m.leaves.Load(); n != 0 {
		t.Errorf("before they said anything the microphone was told %d times to leave this computer out", n)
	}
	m.says("what is new |2000")
	v.until(t, "en-IN: This takes long.…")
	if n := m.leaves.Load(); n != 1 {
		t.Errorf("before something is read out it was told %d times", n)
	}
	a.until("they are done", func(now Shows) bool { return !talks(now) })
	for i, noise := range [][]byte{pretend.Sound(300*time.Millisecond, pretend.Hum), m.Says("This takes"), m.Says("Thanks.")} {
		m.sounds(noise)
		a.until("somebody talks", talks)
		if !v.held.Load() {
			t.Errorf("%d: it goes on while they may talk", i)
		}
		m.says("|2000")
		a.until("nobody does", func(now Shows) bool { return !talks(now) })
		s.until(t, "it goes on", func() bool { return !v.held.Load() })
		if !a.reads.On() || len(v.words()) != 1 {
			t.Errorf("%d: it goes on: %v, and says %q", i, a.reads.On(), v.words())
		}
	}
	equal(t, "they hear", s.heard(), []string{"what is new"})
}

// What is written while they talk waits until they are done. Where they said more by then, it
// is for something they said before, and nobody hears it.
//
//nolint:paralleltest // the key store is the process's
func TestItDoesNotTalkOverThem(t *testing.T) {
	for name, c := range map[string]struct {
		more string
		want []string
	}{
		"that was all":   {"|2000", []string{"en-IN: Friday works."}},
		"they said more": {"and tell Priya |2000", []string{"en-IN: She knows."}},
	} {
		t.Run(name, func(t *testing.T) {
			m, v := &mic{}, &aloud{}
			m.alone.Store(true)
			s := newTeam(t, func(r *run) {
				if strings.Contains(r.asked, "Priya") {
					r.writes("2", "She knows.\n")
					return
				}
				r.writes("1", "Friday works.\n")
			})
			a := readsOut(t, s, m, v, nil)
			m.says("reply to Dana |300")
			if now := a.until("it is answered", says("Friday works.")); !talks(now) {
				t.Fatal("they are done")
			}
			time.Sleep(50 * time.Millisecond)
			if got := v.words(); len(got) != 0 {
				t.Errorf("while they talk it says %q", got)
			}
			m.says(c.more)
			v.until(t, c.want...)
		})
	}
}

// Its own voice comes back out of the loudspeaker, by an ear that gets some of it wrong. It goes
// on, nobody is told any of that, and an agent may ask them something meanwhile. What they say
// after it is theirs, and what they say on top of it nobody can tell from it.
//
//nolint:paralleltest // the key store is the process's
func TestItDoesNotAnswerItself(t *testing.T) {
	m, v := &mic{}, &aloud{}
	v.slow.Store(true)
	s := newTeam(t, func(r *run) { r.writes(r.id, "Reply to Priya that Friday works.\n") })
	a := readsOut(t, s, m, v, nil)
	m.says("what is new |2000")
	v.until(t, "en-IN: Reply to Priya that Friday works.…")
	a.until("all is over", func(now Shows) bool { return !talks(now) && !now.Busy })
	shown := a.shown()
	m.says("reply to Priya |300 that Friday works |2000")
	m.says("free a tab |2000")
	m.says("and tell Max so |3000") // longer than is waited after "so"
	n := a.shown() - shown
	equal(t, "they hear", s.heard(), []string{"what is new"})
	if !a.reads.On() || n != 0 {
		t.Errorf("it goes on: %v, and something new is on show %d times", a.reads.On(), n)
	}

	m.says("reply to Prya that") // and it ends while that is heard
	a.reads.Silent()
	m.says("Friday works and tell Max so |3000")
	s.until(t, "they say more", func() bool { return len(s.said) == 2 })
	equal(t, "they hear", s.heard(), []string{"what is new", "and tell Max so"})
	v.until(t, "en-IN: Reply to Priya that Friday works.…", "en-IN: Reply to Priya that Friday works.…")
	m.says("free a tab")
	a.reads.Silent()
	m.says("|2000")
	time.Sleep(100 * time.Millisecond)
	equal(t, "they hear", s.heard(), []string{"what is new", "and tell Max so"})
	m.says("she will be there |2000") // right after it
	s.until(t, "they say more", func() bool { return len(s.said) == 3 })
	equal(t, "they hear", s.heard(), []string{"what is new", "and tell Max so", "she will be there"})
}

// They see which voices one has, by the names that people know.
func TestTheySeeItsVoices(t *testing.T) {
	t.Parallel()
	o := Options{System: &dana{}, Hands: desk(), Show: func(Shows) {}}
	reads(&mic{}, &aloud{}, "")(&o)
	s := New(o)
	s.change(func() {
		s.picks.has["elevenlabs"] = []offer.Model{{Name: "eleven_v5", For: "says"}, {Name: "x7", Called: "Sam’s own", For: offer.AVoice}, {Name: "x8", For: offer.AVoice, Of: "eleven_v5"}}
		s.offers()
	})
	i := slices.IndexFunc(s.now.Models.Says.Who, func(w Who) bool { return w.ID == "elevenlabs" })
	w := s.now.Models.Says.Who[i]
	if want := []AVoice{{ID: "x7", Name: "Sam’s own"}, {ID: "x8", Name: "x8", Of: "eleven_v5"}}; !slices.Equal(w.Voices, want) || w.Voiced || !slices.Contains(w.Models, "eleven_v5") {
		t.Errorf("it is %+v, want voices %+v", w, want)
	}
	if i := slices.IndexFunc(s.now.Models.Says.Who, func(w Who) bool { return w.ID == "deepgram" }); !s.now.Models.Says.Who[i].Voiced {
		t.Error("a voice is to be named beside one of Deepgram")
	}
}

// Who reads out is theirs to choose, and to try. This computer has voices for some of what
// they speak, and whoever speaks nothing of it comes last.
//
//nolint:paralleltest // the key store is the process's
func TestTheyChooseWhoReadsOut(t *testing.T) {
	m, v := &mic{}, &aloud{}
	s := newTeam(t, func(r *run) { r.writes(r.id, "Priya waits.\n") })
	a := readsOut(t, s, m, v, nil)
	a.does(Does{Do: DoSpeak, Text: "en-IN ta-IN"})
	now := a.until("they speak both", func(now Shows) bool { return len(now.Models.Speaks) == 2 })
	if is := now.Models.Says; is.By != "here" || !now.Models.Reads || !reflect.DeepEqual(is.Who[0], Who{ID: "here", Name: "Voices of macOS", Says: "Rishi for English, Vani for Tamil", Here: true}) {
		t.Errorf("it is %+v", is)
	}
	equal(t, "who reads out", ids(now.Models.Says), []string{"here", "sarvam", "deepgram", "elevenlabs", "groq", "together", "gateway"})
	a.does(Does{Do: DoSpeak, Text: "ta-IN"})
	now = a.until("they speak Tamil", func(now Shows) bool { return now.Models.Speaks[0] == "ta-IN" })
	equal(t, "for Tamil", ids(now.Models.Says), []string{"here", "sarvam", "elevenlabs", "deepgram", "groq", "together", "gateway"})
	a.does(Does{Do: DoSpeak, Text: "te-IN"})
	now = a.until("they speak Telugu", func(now Shows) bool { return now.Models.Speaks[0] == "te-IN" })
	if is := now.Models.Says; is.By != "" || is.Who[0].ID != "sarvam" {
		t.Errorf("with no voice for it here it is %+v", is)
	}

	a.does(Does{Do: DoPick, For: "says", By: "sarvam"})
	a.until("nobody speaks Telugu", says("Answers are on the screen meanwhile."))
	a.does(Does{Do: DoTry, For: "hears", By: "here", Yes: true}) // which is no matter of who reads out
	a.until("it listens", went(WentListens))
	a.does(Does{Do: DoTry})
	a.does(Does{Do: DoPick, For: "says", By: "here"})
	a.until("it is this computer", func(now Shows) bool { return now.Models.Says.By == "here" })
	a.until("it hears them as before", func(now Shows) bool { return now.Voice.On })
	m.says("|400")

	a.does(Does{Do: DoSpeak, Text: "ta-IN"})
	a.does(Does{Do: DoTry, For: "says", By: "here", Yes: true})
	went := func(is Went) func(Shows) bool {
		return func(now Shows) bool { return now.Models.Try != nil && now.Models.Try.Went == is }
	}
	a.until("it speaks", went(WentSpeaks))
	if is := a.until("it spoke", went(WentWell)).Models.Try; is.Title != samples["ta"] || is.Text != "It began after 0.1 s." || is.For != "says" {
		t.Errorf("the try is %+v", is)
	}
	v.until(t, "ta-IN: "+samples["ta"])
	v.late.Store(true)
	a.does(Does{Do: DoTry, For: "says", By: "here", Yes: true})
	if is := a.until("it is late", went(WentLate)).Models.Try; !strings.HasPrefix(is.Text, "It began after 1.1 s. Answers begin that much later.") || is.Title != samples["ta"] {
		t.Errorf("the try is %+v", is)
	}
	v.late.Store(false)
	v.slow.Store(true)
	m.says("what is new |2000")
	v.until(t, "ta-IN: "+samples["ta"], "ta-IN: "+samples["ta"], "en-US: Priya waits.…")
	a.does(Does{Do: DoTry, For: "says", By: "here", Yes: true}) // which is heard alone
	v.until(t, "ta-IN: "+samples["ta"], "ta-IN: "+samples["ta"], "en-US: Priya waits.…", "ta-IN: "+samples["ta"]+"…")
	v.slow.Store(false)
	v.fails.Store(true)
	a.does(Does{Do: DoTry, For: "says", By: "here", Yes: true})
	if is := a.until("it does not", went(WentNot)).Models.Try; is.Text != "The voices do not answer." || is.Title != "" {
		t.Errorf("the try is %+v", is)
	}
	m.says("what is new |2000")
	now = a.until("they are told", says("Not read out"))
	if e := now.Talk[slices.IndexFunc(now.Talk, func(e Entry) bool { return e.Do == DoPick })]; e.Of != "says" || e.Text != "The voices do not answer." {
		t.Errorf("they are told %+v", e)
	}
	a.does(Does{Do: DoPick, For: "says", By: "sarvam"})
	now = a.until("it is another one", func(now Shows) bool { return now.Models.Says.By == "sarvam" && now.Models.Says.Why != "" })
	if now.Models.Says.Why != "there is no key for Sarvam AI" || !says("This Mac reads out meanwhile.")(now) {
		t.Errorf("with no key it is %+v, and shows %q", now.Models.Says, lines(now))
	}
	for _, l := range speech.Languages { // each sample is said in its own language
		if line := samples[speech.Base([]string{l.Code})]; line != "" && speech.Base([]string{speech.Written(line, []string{l.Code})}) != speech.Base([]string{l.Code}) {
			t.Errorf("%q is no %s", line, l.Name)
		}
	}
}

// Where no voice says it, it does not count as read out, nor does what comes of it after that:
// VoiceOver says what is not read out.
//
//nolint:paralleltest // the key store is the process's
func TestAnAnswerThatNoVoiceSays(t *testing.T) {
	m, v := &mic{}, &aloud{}
	v.fails.Store(true)
	goesOn := make(chan struct{})
	s := newTeam(t, func(r *run) {
		r.writes("1", "Priya waits.\n")
		<-goesOn
		r.writes("1", "Until noon.\n")
	})
	a := readsOut(t, s, m, v, nil)
	m.says("what is new |2000")
	a.until("they are told", says("Not read out"))
	close(goesOn)
	for _, e := range a.until("it goes on", func(now Shows) bool { return !now.Busy }).Talk {
		if e.Aloud {
			t.Errorf("%q counts as read out", e.Text)
		}
	}
	if n := len(v.words()); n != 0 {
		t.Errorf("it reads out %q", v.words())
	}
}

// hangs is a voice that never begins.
type hangs struct{ *aloud }

func (hangs) Say(ctx context.Context, _, _ string) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		<-ctx.Done()
		yield(nil, ctx.Err())
	}
}

// One that never says anything at a try is given up after a while.
func TestATryOfAVoiceThatHangs(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		v := hangs{&aloud{}}
		o := Options{System: &dana{}, Hands: desk(), Show: func(Shows) {}}
		reads(&mic{}, v.aloud, "")(&o)
		o.Who = providers.New(providers.Own{Voice: v}, keys.Of)
		s := New(o)
		by, err := s.o.Who.Once(providers.Chosen{}, s.o.Who.Own())
		if err != nil {
			t.Fatal(err)
		}
		began := time.Now()
		s.speaksOnce(t.Context(), by, Try{For: "says", By: "here"}, []string{"en-IN"})
		if is := s.now.Models.Try; is.Went != WentNot || is.Title != "" || time.Since(began) != tryMost {
			t.Errorf("after %s it is %+v", time.Since(began), is)
		}
	})
}

// A try is in a language that this one has a voice for, though they speak another one more.
func TestATryIsInALanguageItSpeaks(t *testing.T) {
	v := &aloud{}
	o := Options{System: &dana{}, Hands: desk(), Show: func(Shows) {}}
	reads(&mic{}, v, "")(&o)
	o.Who = providers.New(providers.Own{Voice: v}, keys.Of)
	s := New(o)
	by, err := s.o.Who.Once(providers.Chosen{}, s.o.Who.Own())
	if err != nil {
		t.Fatal(err)
	}
	for want, speaks := range map[string][]string{samples["en"]: {"hi-IN", "en-IN"}, samples["ta"]: {"hi-IN", "ta-IN", "en-IN"}} {
		s.speaksOnce(t.Context(), by, Try{For: "says", By: "here"}, speaks)
		if is := s.now.Models.Try; is.Went != WentWell || is.Title != want {
			t.Errorf("who speaks %q hears %+v", speaks, is)
		}
	}
	s.speaksOnce(t.Context(), by, Try{For: "says", By: "here"}, []string{"hi-IN"})
	if is := s.now.Models.Try; is.Went != WentWell || is.Title != samples["en"] {
		t.Errorf("who speaks nothing that it does hears %+v", is)
	}
}
