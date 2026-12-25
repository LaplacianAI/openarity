package session

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// These are all ways for something to be done after they said stop, or no, or took
// their leave back.

// A yes counts only while nothing they said since is on its way: "no, do not send
// it" may take longer than the press.
func TestAYesWaitsForWhatTheySaidSince(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		to   agents.Taken
		sent int
	}{
		"for this agent": {agents.Taken{Agent: "Max", RunID: "run1", Steered: true}, 0},
		"for another":    {agents.Taken{Agent: "Coder", RunID: "run2"}, 1},
		"for who knows":  {agents.Taken{Agent: "Max"}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				sam := &person{answers: []func(context.Context, act.Question) act.Answer{func(_ context.Context, q act.Question) act.Answer {
					time.Sleep(2 * time.Second)
					return act.Answer{Yes: true, Of: q}
				}}}
				s, b, mail, _ := atWork(t, sam, func(r *run) {
					if r.id == "run1" {
						r.does(answersPriya("Friday works.")...)
						r.told(t)
					}
				})
				b.to = func(agents.Words) []agents.Taken {
					if len(b.runs) > 0 {
						return []agents.Taken{c.to}
					}
					return []agents.Taken{{Agent: "Max", RunID: "run1"}}
				}
				wait := later(time.Second, func() {
					b.mu.Lock()
					b.trip = 3 * time.Second // they say yes at 2, and it gets there at 4
					b.mu.Unlock()
					if err := s.tells(t.Context(), "no, do not send it", false); err != nil {
						t.Error(err)
					}
				})
				if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
					t.Fatal(err)
				}
				wait()
				if len(mail.Sent) != c.sent {
					t.Errorf("sent %+v, want %d", mail.Sent, c.sent)
				}
			})
		})
	}
}

// calm is a judge that takes every button for harmless.
type calm struct{}

func (calm) Risky(context.Context, act.App, string) (bool, error) { return false, nil }

// A step that nobody is asked about waits for its button. What comes meanwhile
// counts for it all the same.
func TestAStepThatWaitsIsNotDoneAfterAll(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		then func(t *testing.T, s *Session)
		why  string
	}{
		"they spoke": {func(t *testing.T, s *Session) {
			if err := s.tells(t.Context(), "wait", false); err != nil {
				t.Error(err)
			}
		}, theySpoke},
		"no leave any more": {func(_ *testing.T, s *Session) { s.Allow(false) }, noLeave},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				began, early, late := time.Now(), board("Board", "one"), board("Board", "one", "two")
				app := &pretend.Program{App: early.App, Draw: func() []screen.Item {
					if time.Since(began) < 2*time.Second {
						return early.Draw()
					}
					return late.Draw()
				}}
				on := pretend.New(app)
				b := newBrain(func(r *run) {
					r.does(`press "two"`) // which is not there yet
					if got := r.told(t); got.Problem != c.why || len(got.Done) != 0 {
						t.Errorf("the agent is told %+v, want %q and nothing done", got, c.why)
					}
				})
				b.steers()
				sam := &person{}
				s := New(b, mac, on, sam, calm{}, &minds{})
				s.Allow(true)
				wait := later(time.Second, func() { c.then(t, s) })
				if err := s.tells(t.Context(), "Press the second", true); err != nil {
					t.Fatal(err)
				}
				wait()
				equal(t, "pressed", pressed(on), nil)
				equal(t, "asked", sam.asked, nil)
			})
		})
	}
}

// What is over is not done, though all it waited for was words on their way.
func TestAStepOfWhatIsOverIsNotDone(t *testing.T) {
	t.Parallel()
	s := New(newBrain(nil), mac, nil, &person{}, nil, nil)
	s.Allow(true)
	ctx, quit := context.WithCancel(t.Context())
	quit()
	still := asker{s.who, s.begin("run1", "Max", words{})}.Still
	if err := still(t.Context()); err != nil {
		t.Errorf("a step is held by %v, and nothing came before it", err)
	}
	s.lifts(&words{key: "k"}, nil)
	if err := still(ctx); !errors.Is(err, act.Held(cutOff)) {
		t.Errorf("a step of what is over is held by %v, want that it was broken off", err)
	}
}

// Stop is for what this computer says itself as well. That begins a run, which
// would go on where the other was stopped.
func TestStopIsForWhatThisComputerSays(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		app := board("Board", "one", "two")
		on := pretend.New(app)
		b := newBrain(func(r *run) {
			if r.id == "run1" {
				r.does(`press "one"`, `press "No such thing"`)
				r.b.mu.Lock()
				r.b.trip, r.b.deaf = 4*time.Second, true
				r.b.mu.Unlock()
				return
			}
			time.Sleep(time.Second)
			r.does(`press "two"`)
			time.Sleep(time.Second)
		})
		s := New(b, mac, on, &person{}, nil, &minds{})
		s.Allow(true)
		wait := later(5*time.Second, func() { // the step fails after 2.5 s, and that gets there at 6.5
			if err := s.Stop(t.Context()); err != nil {
				t.Error(err)
			}
		})
		if err := s.tells(t.Context(), "Press them", true); err != nil {
			t.Fatal(err)
		}
		wait()
		equal(t, "pressed", pressed(on), []string{"one"})
		equal(t, "asked to stop", b.stopped(), []string{"run2"})
	})
}

// Their words in place of a yes are not sent on after a stop.
func TestNothingIsSaidForAJobThatWasStopped(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var s *Session
		sam := &person{answers: []func(context.Context, act.Question) act.Answer{func(ctx context.Context, q act.Question) act.Answer {
			_ = s.Stop(context.WithoutCancel(ctx))
			return act.Answer{Said: "make it Saturday", Of: q}
		}}}
		made, b, mail, _ := atWork(t, sam, func(r *run) {
			r.does(answersPriya("Friday works.")...)
			<-r.ctx.Done()
		})
		s = made
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		unsent(t, mail)
		if len(b.said) != 1 {
			t.Errorf("said %+v after a stop", b.said)
		}
		// And where it comes between their words and the saying of them.
		j := s.begin("run1", "Max", words{})
		_ = s.Stop(t.Context())
		if s.lifts(&words{key: "k"}, j) || len(s.aloft) != 0 {
			t.Error("a job may speak that was stopped")
		}
	})
}

// Something said may be given up here while its run goes on, and is heard on
// another stream. What was dropped was not done, so nothing after it is, until the
// agent has looked.
func TestWhatIsGivenUpIsNotForgotten(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		steps []string
		waits bool // whether they wait for other words, which are on their way
	}{
		"in the middle of a step": {[]string{`press "No such thing"`}, false},
		"before the next":         {[]string{`press "one"`, `press "No such thing"`, `press "one"`}, false},
		"before the first":        {[]string{`press "one"`}, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				on := pretend.New(board("Board", "one", "two"))
				b := newBrain(func(r *run) {
					if r.id != "run1" {
						return
					}
					time.Sleep(600 * time.Millisecond)
					r.does(c.steps...)
					time.Sleep(5 * time.Second)
					r.does(`press "two"`)
					if got := r.told(t); got.Problem != cutOff {
						t.Errorf("the agent is told %+v, want %q", got, cutOff)
					}
				})
				s := New(b, mac, on, &person{}, nil, &minds{})
				s.Allow(true)
				listening, end := context.WithCancel(t.Context())
				b.lag[""] = 700 * time.Millisecond // so that the steps come with the words
				heard := later(0, func() { _ = s.Listen(listening) })
				synctest.Wait()
				ctx, quit := context.WithCancel(t.Context())
				wait, others := later(time.Second, quit), func() {}
				if c.waits {
					others = later(500*time.Millisecond, func() {
						b.mu.Lock()
						b.trip = 3 * time.Second
						b.mu.Unlock()
						if err := s.tells(t.Context(), "Coder, what is the time?", false); err != nil {
							t.Error(err)
						}
					})
				}
				_ = s.tells(ctx, "Press them", false)
				wait()
				others()
				time.Sleep(20 * time.Second)
				for _, p := range pressed(on) {
					if p == "two" {
						t.Errorf("pressed %q after what was dropped", pressed(on))
					}
				}
				end()
				heard()
			})
		})
	}
}

// Words that are given up on their way may have been a no.
func TestWordsThatAreGivenUpStopWhatGoesOn(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		on := pretend.New(board("Board", "one", "two"))
		b := newBrain(func(r *run) {
			r.does(`press "one"`)
			time.Sleep(5 * time.Second)
			r.does(`press "two"`)
			if got := r.told(t); got.Problem != "They said “not the second” meanwhile, which did not reach you." {
				t.Errorf("the agent is told %+v, want what they said", got)
			}
		})
		s := New(b, mac, on, &person{}, nil, &minds{})
		s.Allow(true)
		wait := later(time.Second, func() {
			b.mu.Lock()
			b.trip = 2 * time.Second
			b.mu.Unlock()
			ctx, quit := context.WithTimeout(t.Context(), time.Second)
			defer quit()
			if err := s.tells(ctx, "not the second", false); err == nil {
				t.Error("it was given up, and got there")
			}
		})
		if err := s.tells(t.Context(), "Press them", true); err != nil {
			t.Fatal(err)
		}
		wait()
		equal(t, "pressed", pressed(on), []string{"one"})
	})
}

// This computer tells the agent whose steps they were, as no person would. An agent
// that was handed the work cannot be told, so the person is. What they say to a
// question is for whoever asked it, unless they call another.
func TestWhoIsTold(t *testing.T) {
	t.Parallel()
	t.Run("the one whose steps they were", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			sam := &person{}
			s, b, _, _ := atWork(t, sam, func(r *run) {
				if r.id == "run1" {
					r.does(`press "No such thing"`)
					return
				}
				r.told(t)
			})
			if err := s.tells(t.Context(), "Press it", true); err != nil {
				t.Fatal(err)
			}
			if len(b.said) != 2 || !b.said[1].Notice || b.said[1].BotID != "bot of Max" || b.said[1].With != "" || b.said[0].Notice || b.said[0].BotID+b.said[0].With != "" {
				t.Errorf("said %+v, want their words to nobody in particular, and a notice for Max", b.said)
			}
			equal(t, "they are told", sam.untold, nil)
		})
	})
	t.Run("the person, of one that was handed the work", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			sam := &person{}
			s, b, _, _ := atWork(t, sam, func(r *run) {
				if r.id == "run1" {
					r.b.mu.Lock()
					r.b.begins(r.ctx, "handed", message{"", "go on with this"})
					r.b.mu.Unlock()
					time.Sleep(10 * time.Second)
					return
				}
				r.does(`press "No such thing"`)
			})
			if err := s.tells(t.Context(), "Press it", true); err != nil {
				t.Fatal(err)
			}
			equal(t, "they are told", sam.untold, []string{": “No such thing” is not on the screen, or not as it was: look again"})
			if len(b.said) != 1 {
				t.Errorf("said %+v, want nothing of this computer's", b.said)
			}
		})
	})
	t.Run("the one that asked", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			sam := &person{answers: []func(context.Context, act.Question) act.Answer{says("make it Saturday")}}
			s, b, _, _ := atWork(t, sam, func(r *run) {
				if r.id == "run1" {
					r.does(answersPriya("Friday works.")...)
				}
			})
			if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
				t.Fatal(err)
			}
			if len(b.said) != 2 || b.said[1].With != "bot of Max" || b.said[1].BotID != "" || b.said[1].Notice {
				t.Errorf("said %+v, want their words, said to Max", b.said)
			}
		})
	})
}

// After a stop nothing goes on by itself: neither what was handed the work since,
// nor a run from before this program. What they say or decide next begins anew.
func TestNothingGoesOnAfterAStop(t *testing.T) {
	t.Parallel()
	t.Run("what was handed the work", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			on := pretend.New(board("Board", "one", "two"))
			b := newBrain(func(r *run) {
				switch r.id {
				case "run1":
					time.Sleep(2 * time.Second) // they stop it at 1
					r.b.mu.Lock()
					r.b.begins(context.WithoutCancel(r.ctx), "handed", message{"", "go on with this"})
					r.b.mu.Unlock()
				case "handed":
					r.does(`press "one"`)
					time.Sleep(time.Second)
				case "handed again":
					r.does(`press "one"`)
				default:
					r.does(`press "two"`)
					r.b.mu.Lock()
					r.b.begins(context.WithoutCancel(r.ctx), "handed again", message{"", "go on with this"})
					r.b.mu.Unlock()
				}
			})
			b.deaf = true
			s := New(b, mac, on, &person{}, nil, &minds{})
			s.Allow(true)
			ctx, quit := context.WithCancel(t.Context())
			heard := later(0, func() { _ = s.Listen(ctx) })
			synctest.Wait()
			wait := later(time.Second, func() { _ = s.Stop(t.Context()) })
			if err := s.tells(t.Context(), "Press the first", false); err != nil {
				t.Fatal(err)
			}
			wait()
			time.Sleep(5 * time.Second)
			equal(t, "pressed", pressed(on), nil)
			equal(t, "asked to stop", b.stopped(), []string{"run1", "handed"})
			if err := s.tells(t.Context(), "Press the second", false); err != nil {
				t.Fatal(err)
			}
			time.Sleep(5 * time.Second)
			equal(t, "pressed after that", pressed(on), []string{"two", "one"})
			quit()
			heard()
		})
	})
	t.Run("what was handed the work by words on their way", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			on := pretend.New(board("Board", "one"))
			b := newBrain(func(r *run) {
				if r.id == "run1" {
					time.Sleep(time.Second)
					r.b.mu.Lock()
					r.b.begins(context.WithoutCancel(r.ctx), "handed", message{"", "go on with this"})
					r.b.mu.Unlock()
					return
				}
				r.does(`press "one"`)
				time.Sleep(time.Second)
			})
			b.deaf, b.trip = true, 2*time.Second
			s := New(b, mac, on, &person{}, nil, &minds{})
			s.Allow(true)
			ctx, quit := context.WithCancel(t.Context())
			heard := later(0, func() { _ = s.Listen(ctx) })
			synctest.Wait()
			wait := later(time.Second, func() { _ = s.Stop(t.Context()) })
			if err := s.tells(t.Context(), "Press it", false); err != nil {
				t.Fatal(err)
			}
			wait()
			time.Sleep(5 * time.Second)
			equal(t, "pressed", pressed(on), nil)
			equal(t, "asked to stop", b.stopped(), []string{"run1", "handed"})
			quit()
			heard()
		})
	})
	t.Run("a run from before", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			var stops []string
			s, b, _, on := atWork(t, &person{}, func(r *run) {
				r.awaits()
				time.Sleep(time.Second) // it may as well only talk
				stops = r.b.stopped()
				r.does(`press "Dana Kim"`)
				time.Sleep(time.Second)
			})
			b.mu.Lock()
			b.begins(t.Context(), "old", message{"m0", "Open Dana's mail"})
			b.mu.Unlock()
			b.to = func(agents.Words) []agents.Taken { return []agents.Taken{{Agent: "Max", RunID: "old", Steered: true}} }
			b.trip, b.deaf = 2*time.Second, true
			wait := later(time.Second, func() { _ = s.Stop(t.Context()) })
			if err := s.tells(t.Context(), "go on", false); err != nil {
				t.Fatal(err)
			}
			wait()
			equal(t, "pressed", pressed(on), nil)
			equal(t, "asked to stop", stops, []string{"old"})
		})
	})
}

// A run that waited for their yes, and never worked this computer, is not stopped
// here. Their answer comes after the stop, and it goes on by that.
func TestAnAnswerAfterAStopBeginsAnew(t *testing.T) {
	t.Parallel()
	for _, yes := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			on := pretend.New(board("Board", "one"))
			b := newBrain(func(r *run) {
				r.awaits()
				r.does(`press "one"`)
			})
			s := New(b, mac, on, &person{}, nil, &minds{})
			s.Allow(true)
			b.mu.Lock()
			b.begins(t.Context(), "waits", message{"m0", "Press it, once I say so"})
			b.mu.Unlock()
			synctest.Wait()
			if err := s.Stop(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := s.Decide(t.Context(), "waits", yes, ""); err != nil {
				t.Fatal(err)
			}
			equal(t, "pressed", pressed(on), []string{"one"})
			equal(t, "asked to stop", b.stopped(), nil)
		})
	}
}

// The first two things said may be on their way at once, with nobody knowing yet
// where the chat is. Neither stream takes for heard what only the other brings.
func TestTheFirstTwoWordsAtOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		on := pretend.New(board("Board", "one", "two"))
		b := newBrain(func(r *run) {
			if r.id == "run1" {
				r.does(`press "one"`, `press "two"`)
				time.Sleep(3 * time.Second)
			}
		})
		b.slow["Press them"] = time.Second
		s := New(b, mac, on, &person{}, nil, &minds{})
		s.Allow(true)
		wait := later(500*time.Millisecond, func() {
			if err := s.tells(t.Context(), "Coder, what is the time?", false); err != nil {
				t.Error(err)
			}
		})
		if err := s.tells(t.Context(), "Press them", false); err != nil {
			t.Fatal(err)
		}
		wait()
		equal(t, "pressed", pressed(on), []string{"one", "two"})
	})
}

// Nor does anyone wait for one that is over, and found nothing out.
func TestNobodyWaitsForAStreamThatIsOver(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b := newBrain(func(*run) {})
		b.lost["Press them"] = errors.New("no way through")
		s := New(b, mac, pretend.New(board("Board", "one")), &person{}, nil, &minds{})
		if err := s.tells(t.Context(), "Press them", false); err == nil {
			t.Error("the words were lost, and nobody hears of it")
		}
		began := time.Now()
		if err := s.tells(t.Context(), "what is the time?", false); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(began); took > time.Second {
			t.Errorf("it took %s", took)
		}
	})
}

// One that cannot find out where the chat is holds nobody up for long.
func TestNobodyWaitsForAStreamThatIsStuck(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b := newBrain(func(r *run) { r.writes("It is noon.") })
		b.slow[""] = time.Hour
		sam := &person{}
		s := New(b, mac, pretend.New(board("Board", "one")), sam, nil, &minds{})
		ctx, quit := context.WithCancel(t.Context())
		stuck := later(0, func() { _ = s.Listen(ctx) })
		synctest.Wait()
		began := time.Now()
		if err := s.tells(t.Context(), "what is the time?", false); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(began); took > findsIn+time.Second {
			t.Errorf("it took %s", took)
		}
		equal(t, "the person hears", sam.heard, []string{"It is noon.", "run1 succeeded"})
		quit()
		stuck()
	})
}

// slowly is a computer whose windows take a while to read.
type slowly struct{ *pretend.Computer }

func (s slowly) Read(ctx context.Context, app act.App) (screen.View, error) {
	time.Sleep(500 * time.Millisecond)
	return s.Computer.Read(ctx, app)
}

// Leave that is taken back as the window is read keeps it here, whether it was to
// go along with their words, which go, or an agent looks.
func TestLeaveIsLookedAtLast(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		at    time.Duration
		leave bool // whether the words came with leave to use it
	}{"with their words": {250 * time.Millisecond, false}, "at a look": {800 * time.Millisecond, true}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				b := newBrain(func(r *run) {
					if got := r.told(t); got.Problem != noLeave || got.Screen != nil {
						t.Errorf("the agent is told %+v, want that it may not, and no window", got)
					}
				})
				s := New(b, mac, slowly{pretend.New(board("Board", "one"))}, &person{}, nil, &minds{})
				s.Allow(true)
				wait := later(c.at, func() { s.Allow(false) })
				if err := s.tells(t.Context(), "What does this say?", !c.leave); err != nil {
					t.Fatal(err)
				}
				wait()
				if with := b.said[0].Computer; c.leave != (with != nil) || with != nil && with.Screen != "" {
					t.Errorf("the brain gets %+v with the words, want leave: %v, and no window", with, c.leave)
				}
			})
		})
	}
}
