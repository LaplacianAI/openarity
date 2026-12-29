package shell

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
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
