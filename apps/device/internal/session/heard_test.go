package session

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/understand"
)

// What is quick is done here, in the app in front, and no agent hears of it. It
// needs no leave: they do it themselves. All else is said.
func TestWhatIsQuickIsDoneHere(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		app := board("Board", "one")
		on := pretend.New(app)
		b := newBrain(func(*run) {})
		s := New(b, mac, on, &person{keepOut: []string{"Board"}}, nil, nil)
		for text, want := range map[string]understand.Quick{
			"scroll down": understand.Down, "scroll up a bit": understand.Up, "go back": understand.Back, "mute": understand.Mute, "stop": understand.Stop,
		} {
			before := len(on.Did())
			if got, err := s.Heard(t.Context(), text); got != want || err != nil {
				t.Errorf("%q gives %d, %v; want %d", text, got, err, want)
			}
			did := ""
			if all := on.Did(); len(all) > before {
				did = all[before]
			}
			if want := map[string]string{"scroll down": "Board: scroll up false", "scroll up a bit": "Board: scroll up true", "go back": "Board: back"}[text]; did != want {
				t.Errorf("%q does %q, want %q", text, did, want)
			}
		}
		if len(b.said) != 0 || on.Reads("Board") != 0 {
			t.Errorf("an agent hears %+v, and the window was read %d times", b.said, on.Reads("Board"))
		}
		if got, err := s.Heard(t.Context(), "scroll down to the total"); got != understand.None || err != nil || len(b.said) != 1 || b.said[0].Text != "scroll down to the total" {
			t.Errorf("%d, %v, and an agent hears %+v; want the words", got, err, b.said)
		}
	})
}

// An app that is never touched is not touched by a word of theirs either.
func TestWhatIsQuickTouchesNoLockedApp(t *testing.T) {
	t.Parallel()
	for _, app := range []act.App{{Name: "1Password"}, {Name: "System Settings", Kind: act.Locked}} {
		on := pretend.New(&pretend.Program{App: app, Draw: board("", "one").Draw})
		s := New(newBrain(nil), mac, on, &person{}, nil, nil)
		for _, text := range []string{"scroll down", "go back"} {
			if _, err := s.Heard(t.Context(), text); err == nil || len(on.Did()) != 0 {
				t.Errorf("%q in %s: %v, and did %q", text, app.Name, err, on.Did())
			}
		}
	}
}

// A page takes a while to read. It is read once it is known to go along.
func TestAPageIsReadOnlyWhereItGoesAlong(t *testing.T) {
	t.Parallel()
	for _, about := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			app, read := browser(), 0
			was := app.Page
			app.Page = func() act.Page { read++; return was() }
			b := newBrain(func(*run) {})
			s := New(b, mac, pretend.New(app), &person{}, nil, &minds{})
			s.Allow(true)
			if err := s.tells(t.Context(), "What does it say?", about); err != nil {
				t.Fatal(err)
			}
			if (read > 0) != about || (b.said[0].Computer.Screen != "") != about {
				t.Errorf("the page was read %d times, and the brain gets %q; want that it goes along: %v", read, b.said[0].Computer.Screen, about)
			}
		})
	}
}

// With no mind of its own the app sends no window, and an agent that needs it looks.
func TestWithNoMindNoWindowGoesAlong(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b := newBrain(func(*run) {})
		s := New(b, mac, pretend.New(board("Board", "one")), &person{}, nil, nil)
		s.Allow(true)
		if err := s.Say(t.Context(), "What does this say?"); err != nil {
			t.Fatal(err)
		}
		if got := b.said[0].Computer; got == nil || got.Screen != "" {
			t.Errorf("the brain gets %+v with the words, want leave and no window", got)
		}
	})
}

// Said while agents are at work, "stop" stops them.
func TestStopIsHeard(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s, b, mail, _ := atWork(t, &person{}, func(r *run) {
			r.does(`press 2`)
			time.Sleep(time.Minute)
		})
		wait := later(time.Second, func() {
			if _, err := s.Heard(t.Context(), "never mind"); err != nil {
				t.Error(err)
			}
		})
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		wait()
		unsent(t, mail)
		equal(t, "asked to stop", b.stops, []string{"run1"})
	})
}

// An agent at work in an app sees its window by itself, so what they say there goes
// alone: it is for the work that goes on. In another app the window goes along. The
// work is in the app it began in until it goes on elsewhere.
func TestAWindowThatIsWorkedInStaysHere(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		steps                                  []string
		elsewhere, over, stopped, early, along bool
	}{
		"in the same app":         {steps: []string{`press 2`}},
		"in another":              {steps: []string{`press 2`}, elsewhere: true, along: true},
		"once the work is over":   {steps: []string{`press 2`}, over: true, along: true},
		"before the first step":   {},
		"where the work went":     {steps: []string{`open "Board"`}},
		"where the work was once": {steps: []string{`open "Board"`}, elsewhere: true, along: true},
		"once it was stopped":     {steps: []string{`press 2`}, stopped: true, along: true},
		// And that step came before it was known whose it is, on another stream.
		"while a first step waits for a yes": {steps: []string{`menu "Message > Send"`}, early: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				mail, app := inbox(), board("Board", "one")
				on := pretend.New(&mail.Program, app)
				b := newBrain(func(r *run) {
					if r.id != "run1" {
						return
					}
					if r.does(c.steps...); len(c.steps) > 0 {
						r.told(t)
					}
					if !c.over {
						time.Sleep(10 * time.Second)
					}
				})
				b.deaf = c.stopped
				sam := &person{}
				s := New(b, mac, on, sam, nil, &minds{})
				s.Allow(true)
				ctx, quit := context.WithCancel(t.Context())
				heard := func() {}
				if c.early {
					b.slow["Open Priya's mail"] = 2 * time.Second
					sam.answers = append(sam.answers, after(10*time.Second, act.Answer{Yes: true}))
					heard = later(0, func() { _ = s.Listen(ctx) })
					synctest.Wait()
				}
				wait := later(5*time.Second, func() {
					switch front, _ := on.Front(t.Context()); {
					case c.elsewhere && front == app.App:
						on.Switch(&mail.Program)
					case c.elsewhere:
						on.Switch(app)
					case c.stopped: // and its run takes a while to end
						_ = s.Stop(t.Context())
					}
					if err := s.tells(t.Context(), "Coder, what does this say?", true); err != nil {
						t.Error(err)
					}
				})
				if err := s.tells(t.Context(), "Open Priya's mail", true); err != nil {
					t.Fatal(err)
				}
				wait()
				quit()
				heard()
				if c.early && len(sam.asked) != 1 {
					t.Errorf("asked %q, want one question, open as they spoke", sam.asked)
				}
				if got := b.said[1].Computer; got == nil || (got.Screen != "") != c.along {
					t.Errorf("the brain gets %+v with the words, want a window: %v", got, c.along)
				}
			})
		})
	}
}

// What the mind goes by is the window's title and some names in it. Only of what
// they say by themselves: what this computer says itself is about no window, though
// it may sound like it.
func TestWhatTheMindIsTold(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail, m := inbox(), &minds{}
		m.Store(notDone, true)
		b := newBrain(func(r *run) {
			if r.id == "run1" {
				r.does(`press "No such thing"`)
				return
			}
			r.told(t)
		})
		s := New(b, mac, pretend.New(&mail.Program), &person{}, nil, m)
		s.Allow(true)
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		if len(m.told) != 1 || m.told[0].App.Name != "Mail" || m.told[0].Title == "" || len(m.told[0].Names) < 2 {
			t.Errorf("it is told %+v, want one window with a title and names", m.told)
		}
		if len(b.said) != 2 || b.said[0].Computer.Screen == "" || b.said[1].Text != notDone || b.said[1].Computer.Screen != "" {
			t.Errorf("the brain gets %+v, want a window with their words alone", b.said)
		}
	})
}

// Of an app that they let nobody use only the name is told, to nobody but this
// computer's own mind. Its window is not read.
func TestAnAppThatIsKeptOutIsNotRead(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail, m := inbox(), &minds{}
		on := pretend.New(&mail.Program)
		b := newBrain(func(*run) {})
		s := New(b, mac, on, &person{keepOut: []string{"Mail"}}, nil, m)
		s.Allow(true)
		if err := s.tells(t.Context(), "What does this say?", true); err != nil {
			t.Fatal(err)
		}
		if on.Reads("Mail") != 0 || len(m.told) != 1 || m.told[0].App.Name != "Mail" || m.told[0].Title != "" || m.told[0].Names != nil {
			t.Errorf("read %d times, and told %+v; want its name alone", on.Reads("Mail"), m.told)
		}
		if b.said[0].Computer == nil || *b.said[0].Computer != (agents.Computer{}) {
			t.Errorf("the brain gets %+v, want leave and no window", b.said[0].Computer)
		}
	})
}
