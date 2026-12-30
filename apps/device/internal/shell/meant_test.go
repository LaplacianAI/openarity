package shell

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/sdk/stream"
)

// What was heard and is for nobody here goes to no agent, and is on show with a way to send it.
//
//nolint:paralleltest // the key store is the process's
func TestWhatIsNotForAnAgent(t *testing.T) {
	s, m := newTeam(t, func(r *run) { r.writes("1", "Which day?") }), &mic{}
	a := starts(t, s, func(o *Options) {
		o.Microphone, o.Ear = m, m
		o.Meant = func(_ context.Context, said string, _ bool) bool {
			return strings.HasPrefix(said, "what")
		}
	})
	a.does(Does{Do: DoHear, Yes: true})
	a.until("it hears them", func(now Shows) bool { return now.Voice != nil && now.Voice.On })
	unsent := func(text string) func(Shows) bool {
		return func(now Shows) bool {
			return slices.ContainsFunc(now.Talk, func(e Entry) bool { return e.Do == DoSay && e.Of == text })
		}
	}
	m.says("|400 yeah hi |1500")
	a.until("it is not sent", unsent("yeah hi"))
	m.says("oh well |1500")
	now := a.until("nor is that", unsent("oh well"))
	if unsent("yeah hi")(now) || len(s.heard()) != 0 {
		t.Errorf("on show is %+v, and they hear %q", now.Talk, s.heard())
	}
	m.says("what is new |1500")
	a.until("it is asked back", says("Which day?"))
	m.says("the fourth |1500") // which answers it
	a.until("both are sent", func(Shows) bool { return len(s.heard()) == 2 })
	equal(t, "they hear", s.heard(), []string{"what is new", "the fourth"})
}

// What they say goes out in the order they said it, also where it takes longer to tell of the first.
//
//nolint:paralleltest // the key store is the process's
func TestWhatTheySayStaysInOrder(t *testing.T) {
	s, m, tells, second := newTeam(t, func(r *run) { r.writes("1", "Yes.") }), &mic{}, make(chan struct{}), make(chan struct{})
	a := starts(t, s, func(o *Options) {
		o.Microphone, o.Ear = m, m
		o.Meant = func(_ context.Context, said string, _ bool) bool {
			if said == "what is new" {
				<-tells
			} else {
				close(second)
			}
			return true
		}
	})
	a.does(Does{Do: DoHear, Yes: true})
	a.until("it hears them", func(now Shows) bool { return now.Voice != nil && now.Voice.On })
	m.says("|400 what is new |1500")
	m.says("and who wrote |1500")
	<-second
	time.Sleep(100 * time.Millisecond) // in which it would go out
	if got := s.heard(); len(got) != 0 {
		t.Errorf("they hear %q before what was said first", got)
	}
	close(tells)
	a.until("both are sent", func(Shows) bool { return len(s.heard()) == 2 })
	equal(t, "they hear", s.heard(), []string{"what is new", "and who wrote"})
}

// weighing is an app that hears them, and where nothing is known of what they say before tells is
// closed. busy has whether something was under way, for each time that was asked.
func weighing(t *testing.T, s *team, m *mic) (a *app, tells chan struct{}, busy chan bool) {
	t.Helper()
	tells, busy = make(chan struct{}), make(chan bool, 9)
	a = starts(t, s, func(o *Options) {
		o.Microphone, o.Ear = m, m
		o.Meant = func(_ context.Context, said string, is bool) bool {
			busy <- is
			<-tells
			return !strings.HasPrefix(said, "yeah")
		}
	})
	a.does(Does{Do: DoHear, Yes: true})
	a.until("it hears them", func(now Shows) bool { return now.Voice != nil && now.Voice.On })
	return a, tells, busy
}

// Who says stop, or signs out, means what they said just before as well. None of it goes out
// afterwards, and nothing is told of it.
//
//nolint:paralleltest // the key store is the process's
func TestAStopTakesBackWhatIsNotOutYet(t *testing.T) {
	for how, ends := range map[string]func(a *app){
		"a stop": func(a *app) { a.stops(a.t.Context()) },
		"signing out": func(a *app) {
			a.does(Does{Do: DoUnlink})
			a.until("it is signed out", func(now Shows) bool { return now.Linked == nil })
		},
	} {
		t.Run(how, func(t *testing.T) {
			s, m := newTeam(t, func(r *run) { r.writes("1", "Gone.") }), &mic{}
			a, tells, busy := weighing(t, s, m)
			m.says("|400 delete the draft |1500")
			<-busy
			m.says("yeah hi |1500")
			<-busy
			ends(a)
			close(tells)
			time.Sleep(200 * time.Millisecond) // in which it would go out
			if got := s.heard(); len(got) != 0 {
				t.Errorf("after %s they hear %q", how, got)
			}
			a.change(func() {
				if len(a.now.Talk) != 0 || a.now.Kept != "" {
					t.Errorf("after %s there is %+v on show, and %q is kept", how, a.now.Talk, a.now.Kept)
				}
			})
		})
	}
}

// After a stop there is nothing they could turn round, and no question that waits.
//
//nolint:paralleltest // the key store is the process's
func TestAfterAStopNothingIsUnderWay(t *testing.T) {
	s := newTeam(t, func(r *run) { r.writes("1", "Which day?") })
	a := starts(t, s, nil)
	a.does(Does{Do: DoSay, Text: "book a table"})
	a.until("it is asked back, and done", func(now Shows) bool { return !now.Busy && says("Which day?")(now) })
	a.change(func() {
		if !a.underWay() || !a.Shell.asked() {
			t.Error("nothing is under way before the stop")
		}
	})
	a.stops(t.Context())
	a.change(func() {
		if a.underWay() || a.Shell.asked() {
			t.Error("something is still under way after the stop")
		}
	})
}

// They stop it while they still talk. The rest of that goes nowhere.
//
//nolint:paralleltest // the key store is the process's
func TestAStopHoldsForTheRestOfWhatTheySay(t *testing.T) {
	s, m := newTeam(t, func(r *run) { r.writes("1", "Yes.") }), &mic{}
	a := hears(t, s, m)
	m.says("|400 open the report |300")
	s.until(t, "the first words are out", func() bool { return len(s.said) == 1 })
	a.stops(t.Context())
	m.says("and send it to Priya |2000")
	a.until("they are done", func(now Shows) bool { return !talks(now) })
	time.Sleep(200 * time.Millisecond) // in which it would go out
	equal(t, "they hear", s.heard(), []string{"open the report…"})
}

// The server may take a while to sign them out. What they said before that does not go out meanwhile.
//
//nolint:paralleltest // the key store is the process's
func TestNothingGoesOutWhileTheySignOut(t *testing.T) {
	s, m := newTeam(t, func(*run) {}), &mic{}
	asked, signed := make(chan struct{}), make(chan struct{})
	s.signsOut = func() { close(asked); <-signed }
	a, tells, busy := weighing(t, s, m)
	m.says("|400 delete the draft |1500")
	<-busy
	a.does(Does{Do: DoUnlink})
	<-asked
	close(tells)
	time.Sleep(200 * time.Millisecond) // in which it would go out
	if got := s.heard(); len(got) != 0 {
		t.Errorf("they hear %q", got)
	}
	close(signed)
	a.until("it is signed out", func(now Shows) bool { return now.Linked == nil })
}

// What they say after a stop goes out as ever.
//
//nolint:paralleltest // the key store is the process's
func TestAfterAStopTheyAreHeard(t *testing.T) {
	s, m := newTeam(t, func(r *run) { r.writes("1", "Yes.") }), &mic{}
	a, tells, busy := weighing(t, s, m)
	m.says("|400 delete the draft |1500")
	<-busy
	a.stops(t.Context())
	m.says("what is new |1500")
	<-busy
	close(tells)
	a.until("that is sent", func(Shows) bool { return len(s.heard()) == 1 })
	equal(t, "they hear", s.heard(), []string{"what is new"})
}

// They turn round what they just asked for, though no agent was heard of yet.
//
//nolint:paralleltest // the key store is the process's
func TestACorrectionMayComeAtOnce(t *testing.T) {
	s, m := newTeam(t, func(*run) {}), &mic{}
	_, tells, busy := weighing(t, s, m)
	defer close(tells)
	m.says("|400 book the table for Friday |1500")
	if <-busy {
		t.Error("something is under way before they said anything")
	}
	m.says("no wait Saturday |1500")
	if !<-busy {
		t.Error("what they said first does not count as under way while it is weighed")
	}
}

func TestWhatIsUnderWay(t *testing.T) {
	t.Parallel()
	done := make(chan struct{})
	close(done)
	for what, is := range map[string]struct {
		s    *Shell
		want bool
	}{
		"nothing":                {&Shell{}, false},
		"all is weighed":         {&Shell{weighed: done}, false},
		"one is weighed":         {&Shell{weighed: make(chan struct{})}, true},
		"it went out just now":   {&Shell{said: time.Now()}, true},
		"it went out long ago":   {&Shell{said: time.Now().Add(-answersIn)}, false},
		"a run goes on":          {&Shell{runs: map[string]going{"r1": {on: true}}}, true},
		"a run waits for them":   {&Shell{runs: map[string]going{"r1": {on: true, waits: 4}}}, true},
		"a run is over long ago": {&Shell{runs: map[string]going{"r1": {}}}, false},
	} {
		if got := is.s.underWay(); got != is.want {
			t.Errorf("%s: under way is %v", what, got)
		}
	}
}

// An agent waits for an answer, whatever another one says after that, and with or without a mark
// at its end. Who asks and goes on by itself waits for none.
//
//nolint:paralleltest // the key store is the process's
func TestWhatAnswersAnAgent(t *testing.T) {
	for what, is := range map[string]struct {
		does func(s *team)
		want bool
	}{
		"another one speaks after it": {func(s *team) {
			s.put("r8", stream.TextMessageChunk{MessageID: "1", Delta: "Which day?"})
			s.put("r9", stream.Said{Agent: "Ben", Text: "Done."})
		}, true},
		"no mark": {func(s *team) { s.put("r8", stream.Asked{Agent: "Max", Question: "Tell me the day."}) }, true},
		"in two pieces": {func(s *team) {
			s.put("r8", stream.TextMessageChunk{MessageID: "1", Delta: "Which "})
			s.put("r8", stream.TextMessageChunk{MessageID: "1", Delta: "day? "})
		}, true},
		"it goes on": {func(s *team) {
			s.put("r8", stream.TextMessageChunk{MessageID: "1", Delta: "Which day?"})
			s.put("r8", stream.TextMessageChunk{MessageID: "1", Delta: " I took Friday."})
		}, false},
		"it tells": {func(s *team) { s.put("r8", stream.Said{Agent: "Max", Text: "It is Friday."}) }, false},
	} {
		t.Run(what, func(t *testing.T) {
			s := newTeam(t, func(*run) {})
			a := starts(t, s, nil)
			s.change(func() {
				is.does(s)
				s.put("r7", stream.Said{Agent: "Eve", Text: "That was all."})
			})
			a.until("all of it is there", says("That was all."))
			a.change(func() {
				if got := a.Shell.asked(); got != is.want {
					t.Errorf("an answer is waited for: %v, with %+v", got, a.now.Talk)
				}
			})
		})
	}
}
