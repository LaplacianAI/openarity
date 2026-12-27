package session

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

var (
	openDana = act.Went{Do: steps.Press, Kind: screen.Row, Names: []string{"Dana Kim, Lunch?, 11:10"}}
	reply    = act.Went{Do: steps.Press, Kind: screen.Button, Names: []string{"Reply"}}
)

// answers is an agent that answers a mail: it looks once Reply is pressed, where that
// was not done already, and writes what comes after "that".
func answers(row string) func(r *run) {
	return func(r *run) {
		if !strings.Contains(r.b.shown(r), "Done already") {
			r.does(`press "`+row+`"`, `press "Reply"`)
			_, _ = r.sees()
		}
		_, text, _ := strings.Cut(r.text, " that ")
		r.does(`type "Message" "`+text+`"`, `press "Send"`)
		_, _ = r.sees()
	}
}

// shown is the window that came with what a run was asked.
func (b *brain) shown(r *run) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, w := range b.said {
		if w.Text == r.text && w.Computer != nil {
			return w.Computer.Screen
		}
	}
	return ""
}

// knows is a mind that takes nothing for being about the window, and knows ways.
func knows(t *testing.T) *minds {
	t.Helper()
	ways, err := understand.OpenWays("")
	if err != nil {
		t.Fatal(err)
	}
	return &minds{ways: ways}
}

// Asked for the same again, with other names in it, the app is there already as the
// agent begins. It is told what was done, is shown the window as it is after that, and
// goes on from there. Whose mail it is stays known, for the question.
func TestAskedTheSameAgainItIsThereAlready(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail, sam := inbox(), &person{}
		on := pretend.New(&mail.Program)
		b := newBrain(nil)
		b.works = func(r *run) { answers(map[string]string{"run1": "Priya", "run2": "Dana"}[r.id])(r) }
		s := New(b, mac, on, sam, nil, knows(t))
		s.Allow(true)
		if err := s.tells(t.Context(), "Reply to Priya that Friday works", false); err != nil {
			t.Fatal(err)
		}
		if got := b.said[0].Computer.Screen; got != "" {
			t.Errorf("the first time the agent is shown %q, want nothing", got)
		}
		began := time.Now()
		if err := s.tells(t.Context(), "Reply to Dana that one is fine", false); err != nil {
			t.Fatal(err)
		}
		first, window, ok := strings.Cut(b.said[1].Computer.Screen, "App: Mail.")
		if want := "Done already, as it went the last time:\n- Pressed “Dana Kim, Lunch?, 11:10”\n- Pressed “Reply”\n"; first != want {
			t.Errorf("the agent is told %q, want %q", first, want)
		}
		if !ok || !strings.Contains(window, `text field "Message"`) {
			t.Errorf("the agent is shown %q, want the window with the reply begun", window)
		}
		if took := b.chatAt("Reply to Dana that one is fine").Sub(began); took > 400*time.Millisecond {
			t.Errorf("their words were %s on their way", took)
		}
		if want := []pretend.Reply{{To: "Priya Nair", Text: "Friday works"}, {To: "Dana Kim", Text: "one is fine"}}; !slices.Equal(mail.Sent, want) {
			t.Errorf("sent %+v, want %+v", mail.Sent, want)
		}
		equal(t, "asked", sam.asked, []string{"“Friday works”. Send it to Priya Nair?", "“one is fine”. Send it to Dana Kim?"})
		equal(t, "pressed", pressed(on), []string{"Priya Nair, Friday, 10:12", "Reply", "Send", "Dana Kim, Lunch?, 11:10", "Reply", "Send"})
		if !slices.Contains(sam.did, "Pressed “Dana Kim, Lunch?, 11:10”") {
			t.Errorf("they are shown %q, want what was done ahead as well", sam.did)
		}
		// And it is known the next time as well.
		if s.mind.Way("Mail", "reply to Rita that it works") == nil {
			t.Error("it is known no more")
		}
	})
}

// A way is gone only where nothing is in its way: they let agents work there, nothing
// else goes on, and it is what they said.
func TestWhenAKnownWayIsNotGone(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		said    string
		keepOut []string
		first   func(t *testing.T, s *Session, b *brain, m *minds)
		did     []string
	}{
		"it is":                   {said: "Reply to Dana that one is fine", did: []string{"Dana Kim, Lunch?, 11:10", "Reply"}},
		"something else":          {said: "Reply to Dana and archive it"},
		"who is not there":        {said: "Reply to Rita that one is fine"},
		"an app that is kept out": {said: "Reply to Dana that one is fine", keepOut: []string{"Mail"}},
		"no leave":                {said: "Reply to Dana that one is fine", first: func(_ *testing.T, s *Session, _ *brain, _ *minds) { s.Allow(false) }},
		"an agent at work":        {said: "Reply to Dana that one is fine", first: func(_ *testing.T, s *Session, _ *brain, _ *minds) { s.begin("other", "Rita", words{}) }},
		"something on its way":    {said: "Reply to Dana that one is fine", first: func(_ *testing.T, s *Session, _ *brain, _ *minds) { s.lifts(&words{key: "other"}, nil) }},
		"what needs a yes":        {said: "archive the mail from Dana", did: []string{"Dana Kim, Lunch?, 11:10"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				mail, m := inbox(), knows(t)
				on := pretend.New(&mail.Program)
				b := newBrain(func(*run) {})
				sam := &person{keepOut: c.keepOut}
				s := New(b, mac, on, sam, nil, m)
				s.Allow(true)
				m.Keep("Mail", "reply to Dana that it works", []act.Went{openDana, reply})
				m.Keep("Mail", "archive the mail from Dana", []act.Went{openDana, {Do: steps.Press, Kind: screen.Button, Names: []string{"Archive"}}})
				if c.first != nil {
					c.first(t, s, b, m)
				}
				w := &words{key: "k", text: c.said, theirs: c.said, first: true}
				s.lifts(w, nil)
				window := s.shows(t.Context(), w)
				equal(t, "pressed", pressed(on), c.did)
				if strings.Contains(window, "Done already") != (c.did != nil) {
					t.Errorf("the agent is shown %q", window)
				}
				equal(t, "asked", sam.asked, nil)
				// Gone, it is not known until it all ended well.
				if known := m.Way("Mail", c.said) != nil; known && c.did != nil {
					t.Error("it is still known")
				}
			})
		})
	}
}

// What ends otherwise than well is not gone again: they stopped it, put it right, or
// it failed. It may have been the way that was wrong.
func TestAWayThatEndedBadlyIsForgotten(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		at    time.Duration // after their words, instead of a second
		then  func(t *testing.T, s *Session)
		fails bool
		known bool
	}{
		"it ended well": {known: true},
		"they stop it":  {then: func(t *testing.T, s *Session) { _ = s.Stop(t.Context()) }},
		// With another agent, and so quickly that it counts for the first words as well.
		"they say more at once": {at: 10 * time.Millisecond, then: func(t *testing.T, s *Session) { _ = s.tells(t.Context(), "Coder, is it late?", false) }},
		"they say more":         {then: func(t *testing.T, s *Session) { _ = s.tells(t.Context(), "no, to Priya", false) }},
		"a step fails":          {fails: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				mail, m := inbox(), knows(t)
				b := newBrain(func(r *run) {
					time.Sleep(2 * time.Second)
					r.reads()
					if c.fails {
						r.does(`press "No such thing"`)
					}
				})
				if c.at == 0 {
					b.steers()
				}
				s := New(b, mac, pretend.New(&mail.Program), &person{}, nil, m)
				s.Allow(true)
				m.Keep("Mail", "reply to Dana that it works", []act.Went{openDana})
				wait := later(cmp.Or(c.at, time.Second), func() {
					if c.then != nil {
						c.then(t, s)
					}
				})
				if err := s.tells(t.Context(), "Reply to Dana that one is fine", false); err != nil {
					t.Fatal(err)
				}
				wait()
				time.Sleep(5 * time.Second)
				if known := m.Way("Mail", "reply to Priya that it works") != nil; known != c.known {
					t.Errorf("it is known: %v, want %v", known, c.known)
				}
			})
		})
	}
}

// While a way is gone, a stop ends it before the next press, as more words and leave
// taken back do.
func TestAWayEndsAtOnce(t *testing.T) {
	t.Parallel()
	for name, then := range map[string]func(t *testing.T, s *Session){
		"they stop":     func(t *testing.T, s *Session) { _ = s.Stop(t.Context()) },
		"they say more": func(t *testing.T, s *Session) { _ = s.tells(t.Context(), "no, wait", false) },
		"no leave":      func(_ *testing.T, s *Session) { s.Allow(false) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				mail, m := inbox(), knows(t)
				on := pretend.New(&mail.Program)
				s := New(newBrain(func(*run) {}), mac, on, &person{}, nil, m)
				s.Allow(true)
				m.Keep("Mail", "reply to Dana that it works", []act.Went{openDana, reply})
				wait := later(40*time.Millisecond, func() { then(t, s) })
				if err := s.tells(t.Context(), "Reply to Dana that one is fine", false); err != nil {
					t.Fatal(err)
				}
				wait()
				equal(t, "pressed", pressed(on), []string{"Dana Kim, Lunch?, 11:10"})
			})
		})
	}
}

// An app that is slow, or hangs, keeps their words for as long as ever and no longer.
// What was done is told all the same.
func TestAKnownWayTakesNoLonger(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail, m := inbox(), knows(t)
		mail.Takes = 2 * time.Second
		b := newBrain(func(*run) {})
		s := New(b, mac, pretend.New(&mail.Program), &person{}, nil, m)
		s.Allow(true)
		m.Keep("Mail", "reply to Dana that it works", []act.Went{openDana, reply})
		began := time.Now()
		if err := s.tells(t.Context(), "Reply to Dana that one is fine", false); err != nil {
			t.Fatal(err)
		}
		if took := b.chatAt("Reply to Dana that one is fine").Sub(began); took > showsIn {
			t.Errorf("their words were %s on their way", took)
		}
		if got := b.said[0].Computer.Screen; !strings.HasPrefix(got, "Done already, as it went the last time:\n- Pressed “Dana Kim, Lunch?, 11:10”, and it was stopped before that showed\n") {
			t.Errorf("the agent is told %q", got)
		} else if !strings.Contains(got, "App: Mail.") {
			t.Errorf("the agent is shown %q, want the window as well: there is time left for that", got)
		}
	})
}

// stuck is a computer that shows nothing any more once something was pressed.
type stuck struct {
	*pretend.Computer
	pressed atomic.Bool
}

func (s *stuck) Press(ctx context.Context, app act.App, it screen.Item) error {
	s.pressed.Store(true)
	return s.Computer.Press(ctx, app, it)
}

func (s *stuck) Read(ctx context.Context, app act.App) (screen.View, error) {
	if s.pressed.Load() {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return s.Computer.Read(ctx, app)
}

// Where the window cannot be read after that, the agent is told what was done alone.
func TestWhatWasDoneAheadIsToldWithNoWindow(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail, m := inbox(), knows(t)
		b := newBrain(func(*run) {})
		s := New(b, mac, &stuck{Computer: pretend.New(&mail.Program)}, &person{}, nil, m)
		s.Allow(true)
		m.Keep("Mail", "open Dana", []act.Went{openDana})
		began := time.Now()
		if err := s.tells(t.Context(), "open Priya", false); err != nil {
			t.Fatal(err)
		}
		if took := b.chatAt("open Priya").Sub(began); took > showsIn {
			t.Errorf("their words were %s on their way", took)
		}
		if got, want := b.said[0].Computer.Screen, "Done already, as it went the last time:\n- Pressed “Priya Nair, Friday, 10:12”, and it was stopped before that showed\n"; got != want {
			t.Errorf("the agent is told %q, want %q", got, want)
		}
	})
}

// Two agents that have the same words have hands of their own, and one of them goes on
// with those that went ahead: what it does elsewhere moves nobody else. Their first steps
// may come before it is known that they have the words.
func TestOneRunGoesOnWithTheHands(t *testing.T) {
	t.Parallel()
	for name, slow := range map[string]time.Duration{"known at once": 0, "known late": 2 * time.Second} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				mail, app, m := inbox(), board("Board", "one"), knows(t)
				b := newBrain(func(r *run) {
					if r.id == "run1" {
						r.does(`open "Board"`, `press "one"`)
					} else {
						time.Sleep(time.Second)
						r.does(`press "Reply"`)
					}
					_, _ = r.sees()
				})
				b.slow["open the mail from Priya"] = slow
				b.to = func(agents.Words) []agents.Taken {
					return []agents.Taken{{Agent: "Max", RunID: "run1"}, {Agent: "Rita", RunID: "run2"}}
				}
				on := pretend.New(&mail.Program, app)
				s := New(b, mac, on, &person{}, nil, m)
				s.Allow(true)
				m.Keep("Mail", "open the mail from Dana", []act.Went{openDana})
				ctx, quit := context.WithCancel(t.Context())
				heard := later(0, func() { _ = s.Listen(ctx) })
				if err := s.tells(t.Context(), "open the mail from Priya", false); err != nil {
					t.Fatal(err)
				}
				time.Sleep(3 * time.Second)
				quit()
				heard()
				equal(t, "pressed", pressed(on), []string{"Priya Nair, Friday, 10:12", "one", "Reply"})
			})
		})
	}
}

// The work is in the app that the way led to, also for another agent that is handed it.
// What they say there next is for it, so that window does not go along with it.
func TestTheWorkIsWhereTheWayLed(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail, m := inbox(), knows(t)
		b := newBrain(func(r *run) {
			if r.id == "handed" {
				r.does(`press "one"`)
				return
			}
			r.b.mu.Lock()
			r.b.begins(r.ctx, "handed", message{"", "go on with this"})
			r.b.mu.Unlock()
			time.Sleep(5 * time.Second)
		})
		b.steers()
		on := pretend.New(&mail.Program, board("Board", "one"))
		s := New(b, mac, on, &person{}, nil, m)
		s.Allow(true)
		m.Keep("Mail", "open the board", []act.Went{{Do: steps.Open, Names: []string{"Board"}}})
		wait := later(2*time.Second, func() {
			if err := s.tells(t.Context(), "what does it say?", true); err != nil {
				t.Error(err)
			}
		})
		if err := s.tells(t.Context(), "open the board", false); err != nil {
			t.Fatal(err)
		}
		wait()
		if first, then := b.said[0].Computer.Screen, b.said[1].Computer.Screen; !strings.Contains(first, "- Opened Board\nApp: Board.") || then != "" {
			t.Errorf("the agent is shown %q, and then %q; want the board once", first, then)
		}
		equal(t, "pressed", pressed(on), []string{"one"})
	})
}

// Kept is what the agent did that they asked: not what another did that was handed the
// work, and nothing where it did nothing itself.
func TestWhatIsKept(t *testing.T) {
	t.Parallel()
	t.Run("another was handed the work", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			mail, m := inbox(), knows(t)
			b := newBrain(func(r *run) {
				if r.id == "handed" {
					r.does(`press "Dana Kim"`)
					return
				}
				r.b.mu.Lock()
				r.b.begins(r.ctx, "handed", message{"", "go on with this"})
				r.b.mu.Unlock()
				time.Sleep(3 * time.Second)
			})
			on := pretend.New(&mail.Program)
			s := New(b, mac, on, &person{}, nil, m)
			s.Allow(true)
			if err := s.tells(t.Context(), "open Dana", false); err != nil {
				t.Fatal(err)
			}
			equal(t, "pressed", pressed(on), []string{"Dana Kim, Lunch?, 11:10"})
			if got := m.Way("Mail", "open Dana"); got != nil {
				t.Errorf("%+v is known, want nothing", got)
			}
		})
	})
	t.Run("it only looked", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			mail, m := inbox(), knows(t)
			s := New(newBrain(func(r *run) { _, _ = r.sees() }), mac, pretend.New(&mail.Program), &person{}, nil, m)
			s.Allow(true)
			m.Keep("Mail", "open Dana", []act.Went{openDana})
			if err := s.tells(t.Context(), "open Rita", false); err != nil { // who is not there
				t.Fatal(err)
			}
			if m.Way("Mail", "open Dana") == nil {
				t.Error("what was known is forgotten")
			}
		})
	})
}
