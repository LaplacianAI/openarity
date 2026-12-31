package session

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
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
			if got, err := s.Heard(t.Context(), text, false); got != want || err != nil {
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
		if got, err := s.Heard(t.Context(), "scroll down to the total", false); got != understand.None || err != nil || len(b.said) != 1 || b.said[0].Text != "scroll down to the total" {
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
			if _, err := s.Heard(t.Context(), text, false); err == nil || len(on.Did()) != 0 {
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

// An agent that is given nothing says that it cannot see. So where a window should go along
// and is not to be shown it is told to look, and not what is in front of them.
func TestAWindowThatIsNotShownIsToBeLookedAt(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		app    act.App
		keep   []string
		said   string
		screen string
	}{
		"they were not asked about the app": {app: act.App{Name: "Board"}, keep: []string{"Board"}, said: "Can you see my screen?", screen: unshown},
		"it is never shown":                 {app: act.App{Name: "1Password"}, said: "Can you see my screen?", screen: unshown},
		"they say nothing about it":         {app: act.App{Name: "Board"}, keep: []string{"Board"}, said: "Remind me to call the bank at four"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				b := newBrain(func(*run) {})
				app := board(c.app.Name, "a secret")
				app.App = c.app
				on := pretend.New(app)
				s := New(b, mac, on, &person{keepOut: c.keep}, nil, understand.Window{})
				s.Allow(true)
				if err := s.Say(t.Context(), c.said); err != nil {
					t.Fatal(err)
				}
				if got := b.said[0].Computer; got == nil || got.Screen != c.screen {
					t.Errorf("the brain gets %+v, want %q", got, c.screen)
				}
			})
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
			if _, err := s.Heard(t.Context(), "never mind", false); err != nil {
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

// An app that they let nobody use is not looked at, whatever they say, and nothing of
// it is told: not to the brain, nor to this computer's own mind.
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
		if on.Reads("Mail") != 0 || len(m.told) != 0 {
			t.Errorf("read %d times, and told %+v; want nothing of it", on.Reads("Mail"), m.told)
		}
		if b.said[0].Computer == nil || b.said[0].Computer.Screen != "" || b.said[0].Computer.Picture != nil {
			t.Errorf("the brain gets %+v, want leave and no window", b.said[0].Computer)
		}
	})
}

// Whoever is with the person is told which runs have what they said, and how they said it: an
// answer to what they typed is not for their ears. The rest of what they say aloud, and what they
// say aloud in place of a yes, is said aloud too.
func TestWhichRunHasWhatTheySaidAloud(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b := newBrain(func(*run) {})
		p := &person{}
		s := New(b, mac, pretend.New(board("Board", "one")), p, nil, nil)
		s.Allow(true)
		for text, aloud := range map[string]bool{"what is new": true, "and what else": false} {
			if _, err := s.Heard(t.Context(), text, aloud); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			p.mu.Lock()
			if want := map[bool]string{true: "run", false: "not run"}[aloud]; len(p.aloud) != 1 || !strings.HasPrefix(p.aloud[0], want) {
				t.Errorf("%q, aloud %v: %q", text, aloud, p.aloud)
			}
			p.aloud = nil
			p.mu.Unlock()
		}
		talk, sends := s.Begin("Open the calendar…")
		if err := sends(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := talk.End(t.Context(), "…and close the mail", "Open the calendar and close the mail"); err != nil {
			t.Fatal(err)
		}
		if err := s.Say(t.Context(), "typed"); err != nil {
			t.Fatal(err)
		}
		if len(p.aloud) != 3 || strings.HasPrefix(p.aloud[0], "not") || strings.HasPrefix(p.aloud[1], "not") || !strings.HasPrefix(p.aloud[2], "not") {
			t.Errorf("said, said on and typed: %q", p.aloud)
		}
	})
}

// An agent that did what was sure of half a sentence looks again: it gets the window once they are done,
// and the rest is with it by then. Where nothing more came it is not left waiting, nor for ever.
func TestALookWaitsUntilTheyAreDone(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		ends func(t *testing.T, s *Session, talk *Talk)
		took time.Duration
		said int
	}{
		"it was all they said": {nil, 0, 1},
		"they go on": {func(t *testing.T, _ *Session, talk *Talk) {
			t.Helper()
			if err := talk.End(t.Context(), "…in the other tab", "Paint this photo in the other tab"); err != nil {
				t.Error(err)
			}
		}, 4 * time.Second, 2},
		"that was all":         {func(_ *testing.T, _ *Session, talk *Talk) { talk.Over() }, 4 * time.Second, 1},
		"nobody ever tells it": {func(*testing.T, *Session, *Talk) {}, talksMost, 1},
	} {
		synctest.Test(t, func(t *testing.T) {
			var looked time.Duration
			had := 0
			d, m := pretend.NewDrawing(), &minds{}
			var b *brain
			b = newBrain(func(r *run) {
				if r.id != "run1" { // the rest has one of its own here
					return
				}
				began := time.Now()
				_, _ = r.sees()
				looked, had = time.Since(began), len(b.said)
			})
			s := New(b, mac, pretend.New(&d.Program), &person{sees: []string{"Blender"}}, calm{}, m)
			s.Allow(true)
			talk, sends := s.Begin("Paint this photo…")
			if c.ends == nil {
				c.ends = func(*testing.T, *Session, *Talk) {}
			} else {
				talk.GoesOn()
			}
			wait := later(4*time.Second, func() { c.ends(t, s, talk) })
			if err := sends(t.Context()); err != nil {
				t.Fatal(err)
			}
			wait()
			if looked < c.took-time.Second || looked > c.took+time.Second || had != c.said {
				t.Errorf("%s: it had the window after %s, want %s, and %d things were said by then, want %d", name, looked, c.took, had, c.said)
			}
		})
	}
}

func TestOtherWordsThanAYesAreAloudToo(t *testing.T) {
	t.Parallel()
	for _, aloud := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			sam := &person{answers: []func(context.Context, act.Question) act.Answer{func(_ context.Context, q act.Question) act.Answer {
				return act.Answer{Said: "make it Saturday", Aloud: aloud, Of: q}
			}}}
			s, b, mail, _ := atWork(t, sam, func(r *run) {
				r.does(answersPriya("Friday works.")...)
				r.reads()
			})
			if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
				t.Fatal(err)
			}
			unsent(t, mail)
			if len(b.said) < 2 || len(sam.aloud) != 2 || strings.HasPrefix(sam.aloud[1], "not") == aloud {
				t.Errorf("aloud %v: %q", aloud, sam.aloud)
			}
		})
	}
}

// An agent at work elsewhere is told to click in the drawing that they went to. It points in the
// picture that came with those words, and not in none.
func TestAPictureGoesToAnAgentAtWork(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		app, d, m := board("Board", "one"), pretend.NewDrawing(), &minds{}
		on := pretend.New(app, &d.Program)
		b := newBrain(func(r *run) {
			r.does(`press 1`)
			r.told(t)
			time.Sleep(10 * time.Second)
			r.reads()
			r.does(`click 200,200 "the red ball"`)
			r.told(t)
		})
		b.to = func(w agents.Words) []agents.Taken {
			return []agents.Taken{{Agent: "Max", RunID: "run1", Steered: w.Text != "Press the one"}}
		}
		s := New(b, mac, on, &person{sees: []string{"Blender"}}, calm{}, m)
		s.Allow(true)
		wait := later(5*time.Second, func() {
			on.Switch(&d.Program)
			if err := s.tells(t.Context(), "Click the red ball on my screen", true); err != nil {
				t.Error(err)
			}
		})
		if err := s.tells(t.Context(), "Press the one", true); err != nil {
			t.Fatal(err)
		}
		wait()
		if len(b.said) != 2 || len(b.said[1].Computer.Picture) == 0 || !slices.Contains(on.Did(), "Blender: click 150,140") {
			t.Errorf("%d were said, with %d bytes of a picture, and %q is done", len(b.said), len(b.said[len(b.said)-1].Computer.Picture), on.Did())
		}
	})
}

// "Click the red ball" is about the drawing in front. Its picture goes along with the words, and the
// agent points in that with no look before it.
func TestAPictureGoesWithTheirWords(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		sees  []string
		names []screen.Item
	}{
		"they let it be seen": {[]string{"Blender"}, nil},
		"it has names too, as a page with a photo": {[]string{"Blender"}, []screen.Item{
			{Kind: screen.Button, Name: "Back"}, {Kind: screen.Link, Name: "Images"}, {Kind: screen.Text, Value: "The first of nine"}, {Kind: screen.Link, Name: "Visit"},
		}},
		"they do not": {},
	} {
		synctest.Test(t, func(t *testing.T) {
			sees := c.sees
			d, m := pretend.NewDrawing(), &minds{}
			d.Items = c.names
			m.Store("Click the red ball", true)
			on := pretend.New(&d.Program)
			b := newBrain(func(r *run) { r.does(`click 200,200 "the red ball"`); r.told(t) })
			s := New(b, mac, on, &person{sees: sees}, calm{}, m)
			s.Allow(true)
			if err := s.tells(t.Context(), "Click the red ball", true); err != nil {
				t.Fatal(err)
			}
			got := b.said[0].Computer
			if seen := sees != nil; got == nil || (len(got.Picture) > 0) != seen || (len(on.Did()) == 1) != seen || strings.Contains(got.Screen, "No picture") == seen {
				t.Errorf("%s: the brain gets %d bytes of it with %q, and %q is done", name, len(got.Picture), got.Screen, on.Did())
			}
		})
	}
}

// "Delete the old one… but keep a copy": a yes that is given at once, as with full access, comes before
// the rest is with the agent. It holds only what they said all of, also for a run that was handed the work.
func TestAYesOnHalfASentenceWaitsForTheRest(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		run, rest string
		goesOn    bool
		problem   string
	}{
		"they go on":                 {"run1", "…but keep a copy", true, theySpoke},
		"they never come to it":      {"run1", "", false, stillTalk},
		"it was handed the work":     {"handed", "…but keep a copy", true, theySpoke},
		"handed, and never finished": {"handed", "", false, stillTalk},
	} {
		synctest.Test(t, func(t *testing.T) {
			told := make(chan agents.Answer, 1)
			b := newBrain(func(r *run) {
				if r.id == "run1" && c.run != "run1" {
					r.b.mu.Lock()
					r.b.begins(r.ctx, c.run, message{"", "go on with this"})
					r.b.mu.Unlock()
				}
				if r.id == c.run {
					r.does(`press "Delete"`)
					got, _ := r.sees()
					told <- got
				}
			})
			on := pretend.New(board("Board", "Delete"))
			sam := &person{answers: []func(context.Context, act.Question) act.Answer{func(_ context.Context, q act.Question) act.Answer {
				return act.Answer{Yes: true, Of: q}
			}}}
			s := New(b, mac, on, sam, calm{}, &minds{})
			s.Allow(true)
			ctx, stop := context.WithCancel(t.Context())
			heard := later(0, func() { _ = s.Listen(ctx) }) // where a run that was handed the work is heard of, of whose words nobody tells
			synctest.Wait()
			talk, sends := s.Begin("Delete the old one…")
			talk.GoesOn()
			wait := later(4*time.Second, func() {
				if c.goesOn {
					if err := talk.End(t.Context(), c.rest, "Delete the old one but keep a copy"); err != nil {
						t.Error(err)
					}
				}
			})
			if err := sends(t.Context()); err != nil {
				t.Fatal(err)
			}
			wait()
			if got := <-told; len(on.Did()) > 0 || !strings.Contains(got.Problem, c.problem) {
				t.Errorf("%s: it did %q, and is told %q", name, on.Did(), got.Problem)
			}
			stop()
			heard()
		})
	}
}

// "Write that Friday works… but not to her": nothing is written on half a sentence, whoever wrote the step
// and whatever they gave leave for. To go to what they named loses nothing. Once they are done the agent
// hears the rest before it writes anything.
func TestNothingIsWrittenOnHalfASentence(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		step    string
		goesOn  bool
		done    bool
		problem string
	}{
		"it goes somewhere":     {`press "one"`, true, true, ""},
		"it writes":             {`type "Message" "Friday works"`, true, false, theySpoke},
		"it adds":               {`add "Message" "Friday works"`, true, false, theySpoke},
		"it presses a key":      {`key "cmd+return"`, true, false, theySpoke},
		"they never come to it": {`type "Message" "Friday works"`, false, false, stillTalk},
	} {
		synctest.Test(t, func(t *testing.T) {
			app := board("Board", "one")
			var after time.Duration
			var got agents.Answer
			b := newBrain(func(r *run) {
				if r.id != "run1" {
					return
				}
				began := time.Now()
				r.does(c.step)
				got, _ = r.sees()
				after = time.Since(began)
			})
			on := pretend.New(app)
			s := New(b, mac, on, &person{}, calm{}, &minds{})
			s.Allow(true)
			talk, sends := s.Begin("Write that Friday…")
			talk.GoesOn()
			wait := later(4*time.Second, func() {
				if c.goesOn {
					if err := talk.End(t.Context(), "…works but not to her", "Write that Friday works but not to her"); err != nil {
						t.Error(err)
					}
				}
			})
			if err := sends(t.Context()); err != nil {
				t.Fatal(err)
			}
			wait()
			if (len(on.Did()) > 0) != c.done || !strings.Contains(got.Problem, c.problem) || c.problem == "" && got.Problem != "" || after < 3*time.Second {
				t.Errorf("%s: it did %q, and is told %q after %s", name, on.Did(), got.Problem, after)
			}
		})
	}
}
