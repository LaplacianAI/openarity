package session

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/sdk/stream"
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

func (calm) Risky(context.Context, act.App, string) (bool, error)   { return false, nil }
func (calm) RiskyAt(context.Context, act.App, []byte) (bool, error) { return false, nil }

// A yes may wait for words that are on their way as the lid is closed. As it opens
// their agent has long given up, and the words do not matter any more.
func TestAYesDoesNotOutliveTheNight(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{answers: []func(context.Context, act.Question) act.Answer{after(2*time.Second, act.Answer{Yes: true})}}
		s, b, mail, _ := atWork(t, sam, func(r *run) {
			if r.id == "run1" {
				r.does(answersPriya("Friday works.")...)
				if got := r.told(t); got.Problem != asleep {
					t.Errorf("the agent is told %+v, want that the computer was asleep", got)
				}
			}
		})
		var slept atomic.Int64
		s.wall = func() time.Time { return time.Now().Add(time.Duration(slept.Load())) }
		wait := later(time.Second, func() {
			b.mu.Lock()
			b.trip = 4 * time.Second // they say yes at 2, and it gets there at 5
			b.mu.Unlock()
			if err := s.tells(t.Context(), "Coder, what is the time?", false); err != nil {
				t.Error(err)
			}
		})
		night := later(4*time.Second, func() { slept.Store(int64(8 * time.Hour)) })
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		wait()
		night()
		unsent(t, mail)
	})
}

// A notice may reach another run of its agent, which is asking them something. They
// said nothing, so the question stands, and their yes counts. That run is told with
// its next look, beside what became of its own steps.
func TestANoticeTakesNoQuestionBack(t *testing.T) {
	t.Parallel()
	const other = "“No such thing” is not on the screen, or not as it was: look again"
	for name, c := range map[string]struct {
		to    agents.Taken // with the notice
		yes   bool
		sent  int
		done  int
		wants string
	}{
		"they say yes":            {agents.Taken{Agent: "Max", RunID: "run2", Steered: true}, true, 1, 4, other},
		"they say no":             {agents.Taken{Agent: "Max", RunID: "run2", Steered: true}, false, 0, 3, saidNo + " " + other},
		"its agent had it before": {agents.Taken{Agent: "Max"}, true, 1, 4, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				sam := &person{answers: []func(context.Context, act.Question) act.Answer{after(15*time.Second, act.Answer{Yes: c.yes})}}
				s, b, mail, _ := atWork(t, sam, func(r *run) {
					if r.id == "run1" {
						r.does(`press "No such thing"`)
						time.Sleep(10 * time.Second)
						return
					}
					r.told(t) // the first is at work in that window, so it did not come with the words
					r.does(answersPriya("Friday works.")...)
					if got := r.told(t); got.Problem != c.wants || len(got.Done) != c.done {
						t.Errorf("the agent is told %+v, want its %d steps, and %q", got, c.done, c.wants)
					}
				})
				b.to = func(w agents.Words) []agents.Taken {
					if w.Notice {
						return []agents.Taken{c.to}
					}
					return []agents.Taken{{Agent: "Max", RunID: map[string]string{"first": "run1", "second": "run2"}[w.Text]}}
				}
				wait := later(3*time.Second, func() {
					if err := s.tells(t.Context(), "second", true); err != nil {
						t.Error(err)
					}
				})
				if err := s.tells(t.Context(), "first", true); err != nil {
					t.Fatal(err)
				}
				wait()
				if len(mail.Sent) != c.sent || len(sam.asked) != 1 {
					t.Errorf("sent %+v after the questions %q, want %d after one", mail.Sent, sam.asked, c.sent)
				}
			})
		})
	}
}

// The run that a notice begins may look before this computer knows that it has it. It
// is told then as well what was not done.
func TestALookMayComeBeforeItsNotice(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		looks := 0
		s, b, _, _ := atWork(t, &person{}, func(r *run) {
			if r.id == "run1" {
				r.does(`press 2`, `press "No such thing"`)
				return
			}
			looks++
			if got := r.told(t); !strings.Contains(got.Problem, "“No such thing”") || len(got.Done) != 1 {
				t.Errorf("the agent is told %+v, want what was done and what was not", got)
			}
		})
		b.slow[notDone] = 2 * time.Second
		ctx, quit := context.WithCancel(t.Context())
		heard := later(0, func() { _ = s.Listen(ctx) })
		synctest.Wait()
		if err := s.tells(t.Context(), "Open Priya's mail", true); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Second)
		quit()
		if heard(); looks != 1 {
			t.Errorf("%d looks, want one", looks)
		}
	})
}

// An agent may have no model any more, or no budget, as this computer tells it
// something. Then they are told, and once. Where the brain had it before, as after a
// lost connection, its agent has it.
func TestANoticeThatNobodyTakes(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		to   agents.Taken
		told []string
	}{
		"no model":      {agents.Taken{Agent: "Max", Unanswered: "the team has no model set"}, []string{"Max: “No such thing” is not on the screen, or not as it was: look again"}},
		"had it before": {agents.Taken{Agent: "Max"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				sam := &person{}
				s, b, _, _ := atWork(t, sam, func(r *run) { r.does(`press "No such thing"`) })
				b.to = func(w agents.Words) []agents.Taken {
					if w.Notice {
						return []agents.Taken{c.to}
					}
					return []agents.Taken{{Agent: "Max", RunID: "run1"}}
				}
				if err := s.tells(t.Context(), "Press it", true); err != nil {
					t.Fatal(err)
				}
				equal(t, "they are told", sam.untold, c.told)
			})
		})
	}
}

// Leave that is given again holds for what they say then.
func TestLeaveMayBeGivenAgain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		on := pretend.New(board("Board", "one"))
		b := newBrain(func(r *run) { r.does(`press "one"`) })
		s := New(b, mac, on, &person{}, nil, &minds{})
		s.Allow(true)
		s.Allow(false)
		s.Allow(true)
		if err := s.tells(t.Context(), "Press it", true); err != nil {
			t.Fatal(err)
		}
		equal(t, "pressed", pressed(on), []string{"one"})
	})
}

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
	soon, end := context.WithTimeout(t.Context(), 50*time.Millisecond) // it ends as it waits for what they say
	defer end()
	held := make(chan error, 1)
	go func() { held <- still(soon) }()
	select {
	case err := <-held:
		if !errors.Is(err, act.Held(cutOff)) {
			t.Errorf("a step that ends as they speak is held by %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a step that is over waits for what they say")
	}
	if err := still(ctx); !errors.Is(err, act.Held(cutOff)) {
		t.Errorf("a step of what is over is held by %v, want that it was broken off", err)
	}
	// And where a window is only looked at nothing is ever done.
	if err := (onlooker{s.who}).Still(t.Context()); err == nil {
		t.Error("something may be done where a window is only looked at")
	}
}

// What they say while an app is not known to be in front is not lost with the
// stream: the work is where they were.
func TestTheWorkIsWhereTheyWere(t *testing.T) {
	t.Parallel()
	s := New(newBrain(nil), mac, pretend.New(board("Board", "one")), &person{}, nil, nil)
	ctx, quit := context.WithCancel(t.Context())
	quit()
	j := s.begin("run1", "Max", words{})
	j.hears(ctx, &words{theirs: "wait"}, "m1")
	if got := j.worker(t.Context()).App().Name; got != "Board" {
		t.Errorf("the work is in %q, want the app they were in", got)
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

// A run may be over as what brought its steps is given up. Nobody can tell its agent
// any more what was not done, so they are told, and once.
func TestWhatIsGivenUpAtTheEndIsTold(t *testing.T) {
	t.Parallel()
	missing := "“No such thing” is not on the screen, or not as it was: look again"
	for name, c := range map[string]struct {
		steps       []string
		words, quit time.Duration // as other words are on their way for a while, and as it is given up
		why         string
		done        []string
	}{
		"as its step waits":       {[]string{`press 1`}, 120 * time.Millisecond, time.Second, cutOff, nil},
		"in the middle of it":     {[]string{`press "No such thing"`}, time.Minute, time.Second, cutOff, nil},
		"as it is about to say":   {[]string{`press "No such thing"`}, 2 * time.Second, 4 * time.Second, missing, nil},
		"with one more to do":     {[]string{`press "No such thing"`, `press 1`}, 2 * time.Second, 4 * time.Second, missing, nil},
		"after it was said":       {[]string{`press "No such thing"`}, time.Minute, 30 * time.Second, "", nil},
		"as nothing is left over": {[]string{`press "Dana Kim"`}, 500 * time.Millisecond, 3 * time.Second, "", []string{"Dana Kim, Lunch?, 11:10"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				sam := &person{}
				s, b, _, on := atWork(t, sam, func(r *run) {
					switch r.text {
					case "Press it":
						time.Sleep(50 * time.Millisecond)
						r.does(c.steps...)
					case notDone:
						r.told(t)
					}
				})
				b.lag[""] = time.Hour // it knows where the chat is, and brings nothing
				listening, end := context.WithCancel(t.Context())
				heard := later(0, func() { _ = s.Listen(listening) })
				synctest.Wait()
				ctx, quit := context.WithCancel(t.Context())
				speak := func(text string, trip time.Duration, ctx context.Context) error {
					b.mu.Lock()
					b.trip = trip
					b.mu.Unlock()
					return s.tells(ctx, text, false)
				}
				others := later(c.words, func() { _ = speak("Coder, what is the time?", 5*time.Second, t.Context()) })
				time.Sleep(100 * time.Millisecond)
				given := later(c.quit, quit)
				_ = speak("Press it", 0, ctx)
				given()
				others()
				time.Sleep(10 * time.Second)
				want := []string{"Max: " + c.why}
				if c.why == "" {
					want = nil // its agent was, or there is nothing to tell
				}
				equal(t, "they are told", sam.untold, want)
				equal(t, "pressed", pressed(on), c.done)
				end()
				heard()
				if len(s.jobs) != 0 {
					t.Errorf("%d jobs are left", len(s.jobs))
				}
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
			sam := &person{}
			s := New(b, mac, on, sam, nil, &minds{})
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
			sam.mu.Lock()
			equal(t, "they are told", sam.untold, []string{": " + halted})
			sam.mu.Unlock()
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

// A run from before the stop does nothing here any more, until something they said or
// decided since is with it: not with words that get lost, nor with those for another.
// Its step may come while that is on its way. It waits then.
func TestWhatTheyStoppedStaysStopped(t *testing.T) {
	t.Parallel()
	lost := errors.New("the server cannot be reached")
	say := func(text string) func(ctx context.Context, s *Session) error {
		return func(ctx context.Context, s *Session) error { return s.tells(ctx, text, false) }
	}
	answers := func(request string, yes bool) func(ctx context.Context, s *Session) error {
		return func(ctx context.Context, s *Session) error { return s.Decide(ctx, request, yes, "") }
	}
	decide := answers("old", true)
	const sec = time.Second
	for name, c := range map[string]struct {
		before, then func(ctx context.Context, s *Session) error // the stop, which comes at 2 s
		trip, slow   time.Duration                               // how long that is on its way, and how long its answer
		giveUp       time.Duration                               // when it is given up, if it is
		lost         bool
		refused      bool          // whether the brain takes no answer from them
		begins, asks time.Duration // when the run does, and when it asks for its step
		answered     string        // what the chat says of its request at 3 s, with nothing decided here
		pressed      bool
	}{
		"nothing they said":                   {asks: 4 * sec},
		"words that are lost":                 {then: say("go on"), lost: true, asks: 4 * sec},
		"while they are lost":                 {then: say("go on"), lost: true, trip: 2 * sec, asks: 3 * sec},
		"words that are given up":             {then: say("go on"), trip: 3 * sec, giveUp: 4 * sec, asks: 3 * sec},
		"words that nobody takes":             {then: say("nobody?"), asks: 4 * sec},
		"words for another":                   {then: say("another thing"), asks: 4 * sec},
		"while they are on their way there":   {then: say("another thing"), trip: 2 * sec, asks: 3 * sec},
		"what is said for this computer":      {then: say("press nothing"), asks: 6 * sec},
		"words for it":                        {then: say("go on"), asks: 4 * sec, pressed: true},
		"while those are on their way":        {then: say("go on"), slow: 2 * sec, asks: 3 * sec, pressed: true},
		"words that were there before":        {then: say("again"), asks: 4 * sec, pressed: true},
		"what they decided is lost":           {then: decide, lost: true, asks: 4 * sec},
		"what they decided":                   {then: decide, asks: 4 * sec, pressed: true},
		"while that is on its way":            {then: decide, slow: 2 * sec, asks: 3 * sec, pressed: true},
		"what they decided before they stop":  {before: decide, trip: 3 * sec, asks: 5 * sec},
		"what they may not decide":            {then: decide, refused: true, answered: "approved", asks: 4 * sec},
		"what they decided for another":       {then: answers("other", true), asks: 4 * sec},
		"what they decided for a part of it":  {then: answers("part", true), asks: 4 * sec, pressed: true},
		"what they refused a part of it":      {then: answers("part", false), asks: 4 * sec, pressed: true},
		"what they decided deeper in it":      {then: answers("deep", true), asks: 4 * sec, pressed: true},
		"what they decided for another's":     {then: answers("theirs", true), asks: 4 * sec},
		"what they refused another's":         {then: answers("theirs", false), asks: 4 * sec},
		"what they decided too late":          {then: decide, lost: true, answered: "expired", asks: 4 * sec},
		"what was decided elsewhere":          {answered: "approved", asks: 4 * sec},
		"begun since, by nobody":              {begins: 3 * sec, asks: 4 * sec},
		"begun since nobody took their words": {then: say("nobody?"), begins: 3 * sec, asks: 4 * sec},
		"begun after their words":             {then: say("another thing"), begins: 3 * sec, asks: 4 * sec, pressed: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				on, began := pretend.New(board("Board", "one")), time.Now()
				b := newBrain(func(r *run) {
					switch {
					case r.id == "old":
						time.Sleep(c.asks - time.Since(began))
						r.reads()
						r.does(`press "one"`)
						time.Sleep(3 * time.Second)
					case r.text == "press nothing":
						r.does(`press "nothing"`)
					}
				})
				b.to = func(w agents.Words) []agents.Taken {
					switch w.Text {
					case "go on":
						return []agents.Taken{{Agent: "Max", RunID: "old", Steered: true}}
					case "nobody?":
						return []agents.Taken{{Agent: "Max", Unanswered: "the team has no model set"}}
					case "again", notDone:
						return []agents.Taken{{Agent: "Max"}}
					}
					return []agents.Taken{{Agent: "Rita", RunID: "new"}}
				}
				b.trip, b.deaf = c.trip, true
				b.slow["go on"], b.slow["old"], b.slow["another thing"] = c.slow, c.slow, c.slow
				if c.lost {
					b.lost["go on"], b.lost["old"] = lost, lost
				}
				if c.refused {
					b.lost["old"] = &agents.RefusedError{Status: 403, Why: "you may not answer this"}
				}
				sam := &person{}
				s := New(b, mac, on, sam, nil, &minds{})
				s.Allow(true)
				ctx, quit := context.WithCancel(t.Context())
				heard := later(0, func() { _ = s.Listen(ctx) })
				begun := later(c.begins, func() {
					b.mu.Lock()
					defer b.mu.Unlock()
					b.begins(t.Context(), "old", message{"m0", "Press it, once you know"})
				})
				b.mu.Lock()
				for run, of := range map[string]string{"other": "", "theirs": "other", "part": "old", "deep": "part"} {
					b.begins(t.Context(), run, message{"of " + run, "ask them"}, of)
				}
				b.mu.Unlock()
				answered := later(3*time.Second, func() {
					if c.answered == "" {
						return
					}
					b.mu.Lock()
					defer b.mu.Unlock()
					b.put("old", stream.ApprovalDecided{ApprovalID: "old", Decision: c.answered})
				})
				say := func(what func(ctx context.Context, s *Session) error) {
					if what == nil {
						return
					}
					ctx := t.Context()
					if c.giveUp > 0 {
						var done context.CancelFunc
						ctx, done = context.WithTimeout(ctx, c.giveUp-time.Since(began))
						defer done()
					}
					if err := what(ctx, s); (err != nil) != (c.lost || c.refused || c.giveUp > 0) {
						t.Error(err)
					}
				}
				said := later(time.Second, func() { say(c.before) })
				time.Sleep(2 * time.Second)
				if err := s.Stop(t.Context()); err != nil {
					t.Fatal(err)
				}
				say(c.then)
				said()
				begun()
				answered()
				time.Sleep(10 * time.Second)
				quit()
				heard()
				did, stopped, told := []string{"one"}, false, []string(nil)
				if !c.pressed {
					did, stopped, told = nil, true, []string{": " + halted}
				}
				equal(t, "pressed", pressed(on), did)
				equal(t, "they are told", slices.DeleteFunc(sam.untold, func(s string) bool { return strings.Contains(s, "nothing” is not") }), told)
				if stops := b.stopped(); slices.Contains(stops, "old") != stopped {
					t.Errorf("asked to stop %q, want the run among them: %v", stops, stopped)
				}
			})
		})
	}
}

// The brain may not hear of a stop, and its run goes on. What it does here is not done
// then, and it is told of that as it looks, at once. With something new from them it goes
// on from there. Where it does not look, they are told.
func TestARunThatGoesOnAfterAStop(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		says, looks bool
		lost        bool // whether the first answer to its look is
		pressed     []string
		told        []string
	}{
		"nothing new":           {looks: true},
		"something new":         {says: true, looks: true, pressed: []string{"three"}},
		"and it is not told":    {says: true, looks: true, lost: true, pressed: []string{"three"}},
		"and it does not look":  {says: true, told: []string{"Max: " + halted}},
		"nothing, and no looks": {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				sam, on := &person{}, pretend.New(board("Board", "one", "three"))
				b := newBrain(func(r *run) {
					time.Sleep(3 * time.Second) // they stop it at 1, and speak at 2
					r.reads()
					r.does(`press "one"`)
					if c.lost {
						if got, err := r.sees(); err == nil {
							t.Errorf("the agent is told %+v, want that lost", got)
						}
						r.does(`press "one"`) // which counts on what was not done
					}
					if c.looks {
						began := time.Now()
						if got := r.told(t); got.Problem != halted || got.Done != nil || got.Screen != nil || time.Since(began) > time.Second {
							t.Errorf("the agent is told %+v after %s, want that they stopped it, at once", got, time.Since(began))
						}
						r.does(`press "three"`)
						time.Sleep(time.Second)
					}
				})
				b.steers()
				b.deaf, b.deafTo = true, map[bool]int{true: 1}[c.lost]
				s := New(b, mac, on, sam, nil, &minds{})
				s.Allow(true)
				wait := later(time.Second, func() {
					_ = s.Stop(t.Context())
					if time.Sleep(time.Second); c.says {
						_ = s.tells(t.Context(), "press three", false)
					}
				})
				if err := s.tells(t.Context(), "press one", false); err != nil {
					t.Fatal(err)
				}
				wait()
				time.Sleep(5 * time.Second)
				equal(t, "pressed", pressed(on), c.pressed)
				equal(t, "they are told", sam.untold, c.told)
			})
		})
	}
}

// What an agent wrote before it read their words is not done, though it has read them
// by the time this computer hears that they are there: they may be a "no, wait". That
// another agent has read them changes nothing.
func TestAReadThatOvertakesTheirWords(t *testing.T) {
	t.Parallel()
	for name, reads := range map[string]bool{"it reads them after its step": true, "another reads them": false} {
		// The other is at work since before this program, and did nothing here yet.
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				on := pretend.New(board("Board", "one", "two"))
				b := newBrain(func(r *run) {
					time.Sleep(2200 * time.Millisecond) // the words came to the brain at 2
					if r.id == "run2" {
						r.reads()
						time.Sleep(3 * time.Second)
						return
					}
					r.does(`press "one"`)
					if reads {
						time.Sleep(300 * time.Millisecond)
						r.reads()
						r.does(`press "two"`) // which counts on the other
					}
					if got := r.told(t); got.Problem != theySpoke || len(got.Done) != 0 {
						t.Errorf("the agent is told %+v, want that they spoke before that", got)
					}
				})
				b.to = func(w agents.Words) []agents.Taken {
					if w.Text == "no, wait" {
						return []agents.Taken{{Agent: "Max", RunID: "run1", Steered: true}, {Agent: "Rita", RunID: "run2", Steered: true}}
					}
					return []agents.Taken{{Agent: "Max", RunID: "run1"}}
				}
				b.slow["no, wait"] = 2 * time.Second
				s := New(b, mac, on, &person{}, nil, &minds{})
				s.Allow(true)
				b.mu.Lock()
				b.begins(t.Context(), "run2", message{"m0", "look into it"})
				b.mu.Unlock()
				wait := later(2*time.Second, func() {
					if err := s.tells(t.Context(), "no, wait", false); err != nil {
						t.Error(err)
					}
				})
				if err := s.tells(t.Context(), "Press them", true); err != nil {
					t.Fatal(err)
				}
				wait()
				equal(t, "pressed", pressed(on), nil)
			})
		})
	}
}

// An agent may be done as they answer its question with other words, which its next run
// gets. That step is not done then, and neither is the rest that it wrote.
func TestTheRestIsNotDoneWhereItsNextRunHasTheirWords(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		on := pretend.New(board("Board", "Delete", "next"))
		b := newBrain(func(r *run) {
			if r.id == "run1" {
				r.does(`press "Delete"`, `press "next"`)
			}
		})
		b.to = func(w agents.Words) []agents.Taken {
			return []agents.Taken{{Agent: "Max", RunID: map[bool]string{true: "run2", false: "run1"}[w.With != ""]}}
		}
		sam := &person{answers: []func(context.Context, act.Question) act.Answer{after(2*time.Second, act.Answer{Said: "the other one"})}}
		s := New(b, mac, on, sam, calm{}, &minds{})
		s.Allow(true)
		if err := s.tells(t.Context(), "Clean it up", true); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Second)
		equal(t, "pressed", pressed(on), nil)
		equal(t, "they are told", sam.untold, nil) // the next run reads it
		if len(b.said) != 2 || b.said[1].Text != "the other one"+noYes {
			t.Errorf("said %+v, want what they said and nothing more", b.said)
		}
	})
}

// Whom they speak to may be at work since before this program, and have done nothing
// here yet. What it wrote before it read their words is not done either.
func TestWordsForARunThatIsNotKnownHere(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		on := pretend.New(board("Board", "one", "two"))
		b := newBrain(func(r *run) {
			time.Sleep(2 * time.Second)
			r.does(`press "one"`)
			if got := r.told(t); got.Problem != theySpoke {
				t.Errorf("the agent is told %+v, want that they spoke before that", got)
			}
			r.reads()
			r.does(`press "two"`)
			r.told(t)
		})
		b.to = func(agents.Words) []agents.Taken { return []agents.Taken{{Agent: "Max", RunID: "old", Steered: true}} }
		s := New(b, mac, on, &person{}, nil, &minds{})
		s.Allow(true)
		b.mu.Lock()
		b.begins(t.Context(), "old", message{"m0", "Press them, once you know"})
		b.mu.Unlock()
		time.Sleep(time.Second)
		if err := s.tells(t.Context(), "no, wait", false); err != nil {
			t.Fatal(err)
		}
		equal(t, "pressed", pressed(on), []string{"two"})
	})
}

// What they said in place of a yes tells an agent of that step. What was not done after
// it, for another reason, is told as well.
func TestALaterReasonIsToldAsWell(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		on, told := pretend.New(board("Board", "Delete", "one")), ""
		b := newBrain(func(r *run) {
			if r.id != "run1" {
				told = r.told(t).Problem
				return
			}
			r.does(`press "Delete"`)
			time.Sleep(3 * time.Second)
			r.reads() // what they said to the question at 1
			r.does(`press "one"`)
			time.Sleep(time.Second)
		})
		b.to = func(w agents.Words) []agents.Taken {
			if w.Notice {
				return []agents.Taken{{Agent: "Max", RunID: "run2"}}
			}
			return []agents.Taken{{Agent: "Max", RunID: "run1", Steered: w.Text != "Clean it up"}}
		}
		b.late["wait"] = time.Second
		sam := &person{answers: []func(context.Context, act.Question) act.Answer{after(time.Second, act.Answer{Said: "the other one"})}}
		s := New(b, mac, on, sam, calm{}, &minds{})
		s.Allow(true)
		wait := later(2500*time.Millisecond, func() { _ = s.tells(t.Context(), "wait", false) }) // which it never reads
		if err := s.tells(t.Context(), "Clean it up", true); err != nil {
			t.Fatal(err)
		}
		wait()
		time.Sleep(5 * time.Second)
		equal(t, "pressed", pressed(on), nil)
		if told != theySpoke {
			t.Errorf("the next run is told %q, want that they spoke before that", told)
		}
	})
}

// Words that got lost may have been a "no". They count for a run whose first words are
// still on their way as well, whichever of the two is known first, and whether or not it
// did something by then.
func TestLostWordsCountForARunThatIsNotKnownYet(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ lost, step time.Duration }{{time.Second, 0}, {3 * time.Second, 0}, {time.Second, 1500 * time.Millisecond}} {
		lostAt := c.lost
		synctest.Test(t, func(t *testing.T) {
			on := pretend.New(board("Board", "one"))
			b := newBrain(func(r *run) {
				time.Sleep(c.step)
				r.does(`press "one"`)
				if got := r.told(t); strings.Count(got.Problem, "“no, do not”") != 1 || len(got.Done) != 0 {
					t.Errorf("the agent is told %+v, want what they said and that it was lost, once", got)
				}
			})
			b.slow["Press it"] = 2 * time.Second
			s := New(b, mac, on, &person{}, nil, &minds{})
			s.Allow(true)
			ctx, quit := context.WithCancel(t.Context())
			heard := later(0, func() { _ = s.Listen(ctx) })
			synctest.Wait()
			lost := later(500*time.Millisecond, func() {
				b.mu.Lock()
				b.trip = lostAt - 500*time.Millisecond
				b.lost["no, do not"] = errors.New("the server cannot be reached")
				b.mu.Unlock()
				_ = s.tells(t.Context(), "no, do not", false)
			})
			if err := s.tells(t.Context(), "Press it", true); err != nil {
				t.Fatal(err)
			}
			lost()
			equal(t, "pressed", pressed(on), nil)
			quit()
			heard()
		})
	}
}

// Where the ones before them reach a run at work here, its agent is told of the lost
// ones once.
func TestLostWordsAreToldOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b := newBrain(func(r *run) {
			time.Sleep(5 * time.Second)
			if got := r.told(t); strings.Count(got.Problem, "“no, do not”") != 1 {
				t.Errorf("the agent is told %q, want that once", got.Problem)
			}
		})
		b.steers()
		b.slow["go on"] = 2 * time.Second
		b.lost["no, do not"] = errors.New("the server cannot be reached")
		s := New(b, mac, pretend.New(board("Board", "one")), &person{}, nil, &minds{})
		s.Allow(true)
		before := later(time.Second, func() { _ = s.tells(t.Context(), "go on", false) })
		lost := later(2*time.Second, func() { _ = s.tells(t.Context(), "no, do not", false) })
		if err := s.tells(t.Context(), "Press it", true); err != nil {
			t.Fatal(err)
		}
		before()
		lost()
	})
}

// Lost words count for whoever goes by something from before that was known, also where this
// computer did not know it by then: one that is handed the work, and one that begins
// with what was said before. What was said since stands for itself.
func TestLostWordsCountForWhoComesLater(t *testing.T) {
	t.Parallel()
	const sec = time.Second
	for name, c := range map[string]struct {
		begins time.Duration // the words are lost at 1
		then   bool          // whether they say something new, at 3
		after  bool          // whether it begins with what was said before
		told   bool
	}{
		"from before it":                     {begins: sec / 2, told: true},
		"from before, and all is new":        {begins: sec / 2, then: true, told: true},
		"handed the work":                    {begins: 4 * sec, told: true},
		"handed the work by what is new":     {begins: 4 * sec, then: true},
		"words from before, in the next run": {after: true, told: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				on, began := pretend.New(board("Board", "one")), time.Now()
				until := func(d time.Duration) { time.Sleep(d - time.Since(began)) }
				b := newBrain(func(r *run) {
					switch r.text {
					case "look into it":
						if until(4 * sec); !c.after {
							until(9 * sec)
						}
					case "something new":
						until(9 * sec)
					default:
						until(5 * sec)
						r.does(`press "one"`)
						if got := r.told(t); strings.Contains(got.Problem, "“no, wait”") != c.told || len(got.Done) == 0 != c.told {
							t.Errorf("the agent is told %+v, want it told of the lost words: %v", got, c.told)
						}
						r.does(`press "one"`)
					}
				})
				b.follows, b.names = true, map[string]string{}
				b.to = func(w agents.Words) []agents.Taken {
					if w.Text == "something new" {
						return []agents.Taken{{Agent: "Rita", RunID: "new"}}
					}
					return []agents.Taken{{Agent: "Max", RunID: "run1", Steered: w.Text == "and that"}}
				}
				b.lost["no, wait"] = errors.New("the server cannot be reached")
				s := New(b, mac, on, &person{}, nil, &minds{})
				s.Allow(true)
				ctx, quit := context.WithCancel(t.Context())
				waits := []func(){later(0, func() { _ = s.Listen(ctx) })}
				synctest.Wait()
				say := func(at time.Duration, text string) {
					waits = append(waits, later(at, func() { _ = s.tells(t.Context(), text, false) }))
				}
				if say(0, "look into it"); c.after {
					say(sec/2, "and that") // which run1 never reads
				} else {
					waits = append(waits, later(c.begins, func() {
						b.mu.Lock()
						defer b.mu.Unlock()
						b.begins(t.Context(), "late", message{"m", "go on with this"})
					}))
				}
				if say(sec, "no, wait"); c.then {
					say(3*sec, "something new")
				}
				time.Sleep(10 * sec)
				quit()
				for _, wait := range waits {
					wait()
				}
				equal(t, "pressed", pressed(on), map[bool][]string{true: {"one"}, false: {"one", "one"}}[c.told])
			})
		})
	}
}

// Words that a run did not read are the next one's of its agent. That one goes by them, and
// so by what they said before a no: what has reached another agent since is not for it.
// It may have begun before it is known here that the words are with anybody.
func TestARunThatWaitedGoesByWhatItTook(t *testing.T) {
	t.Parallel()
	const sec = time.Second
	for name, c := range map[string]struct {
		stops bool // they stop everything, which the brain does not hear of; else a no gets lost
		slow  time.Duration
		told  string   // nothing where it has no answer in its time
		then  []string // what is pressed once it was told
	}{
		"a no that got lost":                 {told: "“no, wait”", then: []string{"one"}},
		"a no that got lost, known too late": {slow: 4 * sec, told: "“no, wait”", then: []string{"one"}},
		"a stop":                             {stops: true, told: halted},
		"a stop, and it is known too late":   {stops: true, slow: 4 * sec},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				on := pretend.New(board("Board", "one"))
				b := newBrain(func(r *run) {
					switch r.text {
					case "look into it":
						time.Sleep(3 * sec)
					case "something new":
						time.Sleep(9 * sec)
					default:
						r.does(`press "one"`)
						if got, err := r.sees(); err != nil != (c.told == "") || !strings.Contains(got.Problem, c.told) || len(got.Done) > 0 {
							t.Errorf("the agent is told %+v, %v; want nothing done and it told %q", got, err, c.told)
						}
						equal(t, "pressed before that", pressed(on), nil)
						r.does(`press "one"`)
						time.Sleep(3 * sec)
					}
				})
				b.follows, b.names, b.deaf = true, map[string]string{}, true
				b.to = func(w agents.Words) []agents.Taken {
					if w.Text == "something new" {
						return []agents.Taken{{Agent: "Rita", RunID: "new"}}
					}
					return []agents.Taken{{Agent: "Max", RunID: "run1", Steered: w.Text == "and that"}}
				}
				b.lost["no, wait"], b.slow["and that"] = errors.New("the server cannot be reached"), c.slow
				s := New(b, mac, on, &person{}, nil, &minds{})
				s.Allow(true)
				ctx, quit := context.WithCancel(t.Context())
				waits := []func(){later(0, func() { _ = s.Listen(ctx) })}
				synctest.Wait()
				say := func(at time.Duration, text string) {
					waits = append(waits, later(at, func() { _ = s.tells(t.Context(), text, false) }))
				}
				say(0, "look into it")
				say(sec/2, "and that") // which run1 never reads
				if c.stops {
					waits = append(waits, later(sec, func() { _ = s.Stop(t.Context()) }))
				} else {
					say(sec, "no, wait")
				}
				say(2*sec, "something new")
				time.Sleep(time.Minute)
				quit()
				for _, wait := range waits {
					wait()
				}
				equal(t, "pressed", pressed(on), c.then)
			})
		})
	}
}

// What this computer tells an agent goes by what the run went by that it is of. So after a
// stop it is no more held than that one was, and of words that got lost it is told once.
func TestANoticeGoesByWhatItsRunDid(t *testing.T) {
	t.Parallel()
	for name, lost := range map[string]bool{"after a stop": false, "with words that got lost": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				on := pretend.New(board("Board", "one"))
				b := newBrain(func(r *run) {
					if r.id == "run1" {
						time.Sleep(2 * time.Second)
						r.does(`press "nothing"`)
						return
					}
					if got := r.told(t); lost && strings.Count(got.Problem, "“no, wait”") != 1 || !lost && got.Problem == halted {
						t.Errorf("the next run is told %q", got.Problem)
					}
					r.does(`press "one"`)
					time.Sleep(time.Second)
				})
				b.lost["no, wait"] = errors.New("the server cannot be reached")
				s := New(b, mac, on, &person{}, nil, &minds{})
				s.Allow(true)
				if !lost {
					_ = s.Stop(t.Context())
				}
				wait := later(time.Second, func() {
					if lost {
						_ = s.tells(t.Context(), "no, wait", false)
					}
				})
				if err := s.tells(t.Context(), "Press them", false); err != nil {
					t.Fatal(err)
				}
				wait()
				time.Sleep(5 * time.Second)
				equal(t, "pressed", pressed(on), []string{"one"})
				equal(t, "asked to stop", b.stopped(), nil)
			})
		})
	}
}

// It is nothing new for anyone else: who begins by itself after it, and goes by what was
// before words got lost, is told of them all the same.
func TestANoticeIsNothingNewForOthers(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		on := pretend.New(board("Board", "one"))
		b := newBrain(func(r *run) {
			switch r.id {
			case "run1":
				r.awaits() // their yes, once the words are lost
				r.does(`press "nothing"`)
			case "late":
				r.does(`press "one"`)
				if got := r.told(t); !strings.Contains(got.Problem, "“no, wait”") {
					t.Errorf("the agent is told %+v, want it told of the lost words", got)
				}
			}
		})
		b.lost["no, wait"] = errors.New("the server cannot be reached")
		s := New(b, mac, on, &person{}, nil, &minds{})
		s.Allow(true)
		ctx, quit := context.WithCancel(t.Context())
		heard := later(0, func() { _ = s.Listen(ctx) })
		synctest.Wait()
		if err := s.tells(t.Context(), "Press them, once I say so", false); err != nil {
			t.Fatal(err)
		}
		_ = s.tells(t.Context(), "no, wait", false)
		if err := s.Decide(t.Context(), "run1", true, ""); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		b.mu.Lock()
		if len(b.said) != 2 || !b.said[1].Notice {
			t.Errorf("said %+v, want a notice that not all was done", b.said)
		}
		b.begins(t.Context(), "late", message{"m", "go on with this"})
		b.mu.Unlock()
		time.Sleep(time.Second)
		equal(t, "pressed", pressed(on), nil)
		quit()
		heard()
	})
}

// The newest that is with a run counts, in whatever order it came. Of one that is over
// nothing is kept.
func TestTheNewestCountsUntilARunIsOver(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		o := newOrder()
		if o.stops(); !o.holds("run") {
			t.Error("a run from before the stop may go on")
		}
		if o.reaches("run", 1); o.holds("run") {
			t.Error("something new is with a run, and it may not go on")
		}
		if o.reaches("run", 0); o.holds("run") {
			t.Error("what is older came later, and it may not go on")
		}
		b := newBrain(func(r *run) {
			if r.id != "other" { // which does nothing here
				r.does(`press "one"`)
			}
		})
		s := New(b, mac, pretend.New(board("Board", "one")), &person{}, nil, &minds{})
		s.Allow(true)
		ctx, quit := context.WithCancel(t.Context())
		heard := later(0, func() { _ = s.Listen(ctx) })
		synctest.Wait()
		b.mu.Lock()
		b.begins(t.Context(), "other", message{"m0", "the news, at nine"})
		b.mu.Unlock()
		if err := s.Quit(t.Context(), "other"); err != nil {
			t.Fatal(err)
		}
		if err := s.tells(t.Context(), "Press it", false); err != nil {
			t.Fatal(err)
		}
		quit()
		heard()
		if o := s.order; len(s.jobs)+len(o.cut)+len(o.by)+len(o.took)+len(o.as) != 0 {
			t.Errorf("%d jobs are kept, and of runs %v, %v, %v and %v", len(s.jobs), o.cut, o.by, o.took, o.as)
		}
	})
}

// A quit ends what is at work, and the brain may not hear of it in time. That does nothing more here then, however often
// it asks, and nobody is told of it: they quit. What begins after that by itself is done, and so is what goes by
// something they said since.
func TestOnlyWhatWasAtWorkAsTheyQuitIsHeld(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		begins  time.Duration // when the run does. They quit at 2 s
		first   time.Duration // when it does its first step
		here    bool          // whether it did one here before they quit
		says    bool          // whether they say something to it after that
		pressed []string
	}{
		"at work here":               {begins: time.Second, here: true, first: 4 * time.Second, pressed: []string{"one"}},
		"at work in the chat":        {begins: time.Second, first: 4 * time.Second},
		"and they spoke to it since": {begins: time.Second, here: true, says: true, first: 5 * time.Second, pressed: []string{"one", "three"}},
		"begun since":                {begins: 3 * time.Second, first: 4 * time.Second, pressed: []string{"two", "three"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				sam, on, at := &person{}, pretend.New(board("Board", "one", "two", "three")), time.Now()
				b := newBrain(func(r *run) {
					if c.here {
						r.does(`press "one"`)
					}
					time.Sleep(c.first - time.Since(at))
					r.reads()
					r.does(`press "two"`)
					_, _ = r.sees() // it hears there that it was ended, and goes on from there
					r.does(`press "three"`)
					_, _ = r.sees()
				})
				b.to = func(agents.Words) []agents.Taken {
					return []agents.Taken{{Agent: "Max", RunID: "old", Steered: true}}
				}
				b.deaf = true
				s := New(b, mac, on, sam, nil, &minds{})
				s.Allow(true)
				ctx, quit := context.WithCancel(t.Context())
				heard := later(0, func() { _ = s.Listen(ctx) })
				begun := later(c.begins, func() {
					b.mu.Lock()
					defer b.mu.Unlock()
					b.begins(t.Context(), "old", message{"m0", "the news, at nine"})
				})
				time.Sleep(2 * time.Second)
				var runs []string
				if c.begins < 2*time.Second {
					runs = []string{"old"}
				}
				if err := s.Quit(t.Context(), runs...); err != nil {
					t.Fatal(err)
				}
				time.Sleep(time.Second)
				if c.says {
					_ = s.tells(t.Context(), "press three", false)
				}
				begun()
				time.Sleep(10 * time.Second)
				quit()
				heard()
				equal(t, "pressed", pressed(on), c.pressed)
				equal(t, "they are told", sam.untold, nil)
			})
		})
	}
}

// What was on its way as they stopped everything is given up with it. That it got lost is
// no news for who goes by what they said since.
func TestWhatTheyGaveUpIsNotMissed(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		on := pretend.New(board("Board", "one"))
		b := newBrain(func(r *run) {
			time.Sleep(2 * time.Second)
			r.does(`press "one"`)
			if got := r.told(t); got.Problem != "" {
				t.Errorf("the agent is told %q, want nothing", got.Problem)
			}
		})
		b.lost["no, wait"], b.late["no, wait"] = errors.New("the server cannot be reached"), 2*time.Second
		s := New(b, mac, on, &person{}, nil, &minds{})
		s.Allow(true)
		lost := later(0, func() { _ = s.tells(t.Context(), "no, wait", false) })
		time.Sleep(time.Second)
		if err := s.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := s.tells(t.Context(), "press it", false); err != nil {
			t.Fatal(err)
		}
		lost()
		equal(t, "pressed", pressed(on), []string{"one"})
	})
}

// A step that came early may be given up with its stream before it is known what the run
// began with. That news does not make it done: nothing after it is, until its agent
// knows.
func TestWhatFailedOutlivesTheNewsOfHowItBegan(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		on := pretend.New(board("Board", "one", "two"))
		b := newBrain(func(r *run) {
			r.does(`press "one"`)
			time.Sleep(2 * time.Second)
			r.does(`press "two"`)
			if got := r.told(t); got.Problem != cutOff || len(got.Done) != 0 {
				t.Errorf("the agent is told %+v, want that it was cut off", got)
			}
		})
		b.slow["Press them"] = 3 * time.Second
		s := New(b, mac, on, &person{}, nil, &minds{})
		s.Allow(true)
		ctx, quit := context.WithCancel(t.Context())
		heard := later(0, func() { _ = s.Listen(ctx) })
		synctest.Wait()
		given := later(time.Second, quit)
		if err := s.tells(t.Context(), "Press them", true); err != nil {
			t.Fatal(err)
		}
		given()
		heard()
		equal(t, "pressed", pressed(on), nil)
	})
}

// The words that a run began with come first, though this computer may hear of those
// said to it later before. What they named in them is theirs all the same.
func TestWhatARunBeganWithComesFirst(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail, app, sam := inbox(), browser(), &person{}
		b := newBrain(func(r *run) {
			time.Sleep(time.Second + queuesIn + 500*time.Millisecond) // the later words are there by then
			r.reads()
			r.does(`web "https://linear.app"`)
			r.told(t)
		})
		b.steers()
		b.slow["Go to linear.app"] = 2*time.Second + queuesIn
		on := pretend.New(&mail.Program, app)
		s := New(b, mac, on, sam, nil, &minds{})
		s.Allow(true)
		ctx, quit := context.WithCancel(t.Context())
		heard := later(0, func() { _ = s.Listen(ctx) })
		synctest.Wait()
		wait := later(time.Second, func() {
			if err := s.tells(t.Context(), "quickly, please", false); err != nil {
				t.Error(err)
			}
		})
		if err := s.tells(t.Context(), "Go to linear.app", false); err != nil {
			t.Fatal(err)
		}
		wait()
		quit()
		heard()
		equal(t, "asked", sam.asked, nil)
		if did := on.Did(); len(did) != 1 || !strings.Contains(did[0], "linear.app") {
			t.Errorf("did %q, want the site opened", did)
		}
	})
}

// Two things said quickly count in the order they were said: the work is where they
// were with the last.
func TestWordsAreHeardInTheirOrder(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		first, then, last := board("First", "one"), board("Then", "one"), board("Last", "one")
		on := pretend.New(first, then, last)
		b := newBrain(func(r *run) {
			time.Sleep(5 * time.Second)
			r.reads()
			r.does(`press "one"`)
			r.told(t)
		})
		b.steers()
		b.slow["here"], b.slow["no, here"] = time.Second, time.Second
		s := New(b, mac, on, &person{}, nil, &minds{})
		s.Allow(true)
		var waits []func()
		for i, c := range []struct {
			app  *pretend.Program
			said string
		}{{then, "here"}, {last, "no, here"}} {
			waits = append(waits, later(time.Second+time.Duration(i)*500*time.Millisecond, func() {
				on.Switch(c.app)
				if err := s.tells(t.Context(), c.said, true); err != nil {
					t.Error(err)
				}
			}))
		}
		if err := s.tells(t.Context(), "Press it", true); err != nil {
			t.Fatal(err)
		}
		for _, wait := range waits {
			wait()
		}
		equal(t, "did", on.Did(), []string{`Last: press "one"`})
	})
}

// A run may be over before this computer hears that it has their words. Nothing of it is
// left here then, to be stopped or waited for.
func TestARunThatIsOverBeforeItIsKnown(t *testing.T) {
	t.Parallel()
	for name, stops := range map[string]bool{"and nothing else": false, "and they stopped it": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				b := newBrain(func(r *run) { r.writes("It is noon.") })
				b.slow["what is the time?"] = 3 * time.Second
				s := New(b, mac, pretend.New(board("Board", "one")), &person{}, nil, &minds{})
				s.Allow(true)
				ctx, quit := context.WithCancel(t.Context())
				heard := later(0, func() { _ = s.Listen(ctx) })
				synctest.Wait()
				stop := later(2*time.Second, func() {
					if stops {
						_ = s.Stop(t.Context())
					}
				})
				if err := s.tells(t.Context(), "what is the time?", false); err != nil {
					t.Fatal(err)
				}
				stop()
				_ = s.Stop(t.Context())
				equal(t, "asked to stop", b.stopped(), nil)
				if len(s.jobs) != 0 || s.early != nil {
					t.Errorf("%d runs are at work here still, and %v is kept", len(s.jobs), s.early)
				}
				quit()
				heard()
			})
		})
	}
}

// noting is a computer that notes when each press began.
type noting struct {
	*pretend.Computer
	mu sync.Mutex
	at map[string]time.Time
}

func (n *noting) Press(ctx context.Context, app act.App, it screen.Item) error {
	n.mu.Lock()
	n.at[it.Name] = time.Now()
	n.mu.Unlock()
	return n.Computer.Press(ctx, app, it)
}

// One thing is done at a time. A run that is given up as it waits for its turn does
// not end that of the one at work.
func TestAGivenUpRunTakesNobodysTurn(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		app := board("Board", "one", "two", "three")
		app.Takes = 500 * time.Millisecond
		on := &noting{Computer: pretend.New(app), at: map[string]time.Time{}}
		b := newBrain(func(r *run) {
			r.does(`press "` + r.id + `"`)
			time.Sleep(3 * time.Second)
		})
		b.to = func(w agents.Words) []agents.Taken { return []agents.Taken{{Agent: w.Text, RunID: w.Text}} }
		s := New(b, mac, on, &person{}, nil, &minds{})
		s.Allow(true)
		ctx, giveUp := context.WithCancel(t.Context())
		var waits []func()
		for i, run := range []string{"one", "two", "three"} {
			mine := map[bool]context.Context{true: ctx, false: t.Context()}[run == "two"]
			waits = append(waits, later(time.Duration(i)*120*time.Millisecond, func() { _ = s.tells(mine, run, false) }))
		}
		time.Sleep(110 * time.Millisecond)
		for _, heard := range []string{"one", "two"} { // what comes next comes on the next stream
			b.mu.Lock()
			b.cut[heard] = true
			b.mu.Unlock()
			time.Sleep(120 * time.Millisecond)
		}
		time.Sleep(100 * time.Millisecond)
		giveUp()
		time.Sleep(3 * time.Second)
		b.mu.Lock()
		clear(b.cut)
		b.mu.Unlock()
		for _, wait := range waits {
			wait()
		}
		first, second, third := on.at["one"], on.at["two"], on.at["three"]
		if first.IsZero() || !second.IsZero() || third.Sub(first) < app.Takes {
			t.Errorf("pressed one at %s, two at %s and three at %s, want the third once the first is done", first, second, third)
		}
	})
}

// What they say after a stop begins anew at once. The first step of that may come on
// another stream, before it is known who has their words. It is done all the same,
// by what they said.
func TestAStepMayComeBeforeItIsKnownWhoseItIs(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail, app, sam := inbox(), browser(), &person{}
		b := newBrain(func(r *run) {
			r.does(`web "https://linear.app"`)
			r.told(t)
		})
		b.slow["Go to linear.app"] = 2 * time.Second
		on := pretend.New(&mail.Program, app)
		s := New(b, mac, on, sam, nil, &minds{})
		s.Allow(true)
		ctx, quit := context.WithCancel(t.Context())
		heard := later(0, func() { _ = s.Listen(ctx) })
		synctest.Wait()
		if err := s.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := s.tells(t.Context(), "Go to linear.app", false); err != nil {
			t.Fatal(err)
		}
		equal(t, "asked to stop", b.stopped(), nil)
		equal(t, "asked", sam.asked, nil) // they named the site
		if did := on.Did(); len(did) != 1 || !strings.Contains(did[0], "linear.app") {
			t.Errorf("did %q, want the site opened", did)
		}
		quit()
		heard()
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

// Whoever still talks has their first words on their way already. The window that those are
// about takes a while to read, and the rest does not overtake them. Where they are stuck it
// waits no longer.
func TestTheRestDoesNotOvertakeTheFirstWords(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		slow, lost bool
		after      time.Duration // the first, until the rest is out
		want       []string
	}{
		// The first are out once the window was read twice, and the rest is ready before that.
		"the window takes long":  {after: time.Second, want: []string{"reply to Priya", "that Friday works"}},
		"they reached nobody":    {lost: true, after: time.Second, want: []string{"that Friday works"}},
		"nobody says who has it": {slow: true, after: 600*time.Millisecond + queuesIn + findsIn, want: []string{"reply to Priya", "that Friday works"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				b := newBrain(func(r *run) { time.Sleep(time.Second); r.reads() })
				b.steers()
				if c.slow {
					b.slow["reply to Priya"] = time.Minute
				}
				if c.lost {
					b.lost["reply to Priya"] = errors.New("no way through")
				}
				s := New(b, mac, slowly{pretend.New(board("Mail", "Reply"))}, &person{}, nil, &minds{})
				s.Allow(true)
				began, out := time.Now(), time.Duration(0)
				wait := later(100*time.Millisecond, func() {
					if _, err := s.Heard(t.Context(), "that Friday works", false); err != nil {
						t.Error(err)
					}
				})
				rest := later(0, func() {
					for {
						b.mu.Lock()
						n := slices.IndexFunc(b.heards, func(h *heard) bool { return h.words.Text == "that Friday works" })
						if n >= 0 {
							out = b.heards[n].at.Sub(began)
							b.mu.Unlock()
							return
						}
						b.mu.Unlock()
						time.Sleep(10 * time.Millisecond)
					}
				})
				if err := s.tells(t.Context(), "reply to Priya", true); err != nil != c.lost {
					t.Error(err)
				}
				wait()
				rest()
				var got []string
				for _, w := range b.said {
					if !w.Notice {
						got = append(got, w.Text)
					}
				}
				equal(t, "the brain hears", got, c.want)
				if out != c.after {
					t.Errorf("the rest goes out after %s, want %s", out, c.after)
				}
			})
		})
	}
}

// What they say aloud goes out in two parts, and an agent makes sense of the second only
// with the first. Whoever has the first sees the window by itself.
func TestFirstWordsAndTheRest(t *testing.T) {
	t.Parallel()
	const first, whole = "Go to linear.app", "Go to linear.app and tell me what is new"
	for name, c := range map[string]struct {
		lost    []string // what reaches nobody
		slow    bool     // nobody says for long who has the first
		want    []string
		windows []bool // whether one goes along
		unsaid  string
		after   time.Duration // they are done, until it is out
	}{
		"both get there":                 {want: []string{first, "and tell me what is new"}, windows: []bool{true, false}},
		"the first words reached nobody": {lost: []string{first}, want: []string{whole}, windows: []bool{true}},
		"the rest did not":               {lost: []string{"and tell me what is new"}, want: []string{first}, windows: []bool{true}, unsaid: whole},
		"neither did":                    {lost: []string{first, whole}, unsaid: whole},
		"nobody says who has the first":  {slow: true, want: []string{first, "and tell me what is new"}, windows: []bool{true, false}, after: 19 * time.Second}, // the rest makes no sense before it
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				mail, app, sam := inbox(), browser(), &person{}
				b := newBrain(func(r *run) {
					time.Sleep(4 * time.Second)
					if r.reads(); !c.slow { // nothing is done before it is known whom that is for
						r.does(`web "https://linear.app"`) // which they named in the first words
						r.told(t)
					}
				})
				b.steers()
				for _, words := range c.lost {
					b.lost[words] = errors.New("no way through")
				}
				if c.slow {
					b.slow[first] = 20 * time.Second
				}
				m := &minds{}
				m.Store(first, true)
				m.Store(whole, true)
				s := New(b, mac, pretend.New(&mail.Program, app), sam, nil, m)
				s.Allow(true)
				talk, sends := s.Begin(first)
				begun := later(0, func() {
					if err := sends(t.Context()); (err != nil) != slices.Contains(c.lost, first) {
						t.Errorf("the first words: %v", err)
					}
				})
				time.Sleep(time.Second)
				done := time.Now()
				err := talk.End(t.Context(), "and tell me what is new", whole)
				begun()
				unsaid := new(UnsaidError)
				if errors.As(err, &unsaid); unsaid.Text != c.unsaid || (err != nil) != (c.unsaid != "") {
					t.Errorf("the rest: %v, kept %q, want %q", err, unsaid.Text, c.unsaid)
				}
				var got []string
				var windows []bool
				for _, w := range b.said {
					if !w.Notice {
						got, windows = append(got, w.Text), append(windows, w.Computer != nil && w.Computer.Screen != "")
					}
				}
				equal(t, "the brain hears", got, c.want)
				if !slices.Equal(windows, c.windows) {
					t.Errorf("windows go along with %v, want %v", windows, c.windows)
				}
				if last := b.heards[len(b.heards)-1]; !last.words.Notice && last.at.Sub(done) != c.after {
					t.Errorf("the rest is out after %s, want %s", last.at.Sub(done), c.after)
				}
				equal(t, "asked", sam.asked, nil)
			})
		})
	}
}

// The first words may be done before the rest comes, which is another job then. Whose mail
// they opened is known in that one too, for as long as it is on the screen.
func TestTheRestKnowsWhoseMailIsOpen(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		meanwhile string // they open that themselves
		want      string
	}{
		"it is open still": {"", "“Friday works.” Send it to Priya Nair?"},
		"they went on":     {"Dana Kim", "“Friday works.” I cannot see who gets it. Send it?"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				mail := pretend.NewMail(
					pretend.Letter{From: "Priya Nair", Subject: "Friday", At: "10:12", Text: "Does Friday still work for you?"},
					pretend.Letter{From: "Dana Kim", Subject: "Lunch?", At: "11:10", Text: "At one?"})
				sam := &person{answers: []func(context.Context, act.Question) act.Answer{func(_ context.Context, q act.Question) act.Answer { return act.Answer{Of: q} }}}
				b := newBrain(func(r *run) {
					if r.text == "Reply to Priya…" {
						r.does(`press "Priya Nair"`)
						r.told(t)
						return
					}
					r.does(`press "Reply"`, `type "Message" "Friday works."`, `press "Send"`)
					_, _ = r.sees()
				})
				on := pretend.New(&mail.Program)
				s := New(b, mac, on, sam, nil, &minds{})
				s.Allow(true)
				talk, sends := s.Begin("Reply to Priya…")
				if err := sends(t.Context()); err != nil {
					t.Fatal(err)
				}
				if c.meanwhile != "" {
					v, _ := on.Read(t.Context(), mail.App)
					row := slices.IndexFunc(v, func(it screen.Item) bool { return it.Kind == screen.Row && strings.Contains(it.Label(), c.meanwhile) })
					if err := on.Press(t.Context(), mail.App, v[row]); err != nil {
						t.Fatal(err)
					}
					time.Sleep(time.Second) // until it is open: at the same moment either may be first
				}
				if err := talk.End(t.Context(), "…that Friday works.", "Reply to Priya that Friday works."); err != nil {
					t.Fatal(err)
				}
				equal(t, "asked", sam.asked, []string{c.want})
			})
		})
	}
}

// Words that are said again go by the key they had: one that did get there is not said
// twice.
func TestWhatWasSaidAloudIsSaidAgain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b := newBrain(func(*run) {})
		b.lost["Reply to Priya"], b.lost["Reply to Priya that Friday works"] = errors.New("no way through"), errors.New("no way through")
		s := New(b, mac, pretend.New(board("Mail", "Reply")), &person{}, nil, &minds{})
		talk, sends := s.Begin("Reply to Priya")
		if err := sends(t.Context()); err == nil {
			t.Fatal("it got there")
		}
		unsaid := new(UnsaidError)
		if err := talk.End(t.Context(), "that Friday works", "Reply to Priya that Friday works"); !errors.As(err, &unsaid) {
			t.Fatalf("it is told as %v", err)
		}
		clear(b.lost)
		if err := s.Again(t.Context(), unsaid); err != nil {
			t.Fatal(err)
		}
		if len(b.said) != 1 || b.said[0].Text != "Reply to Priya that Friday works" || b.said[0].Key != b.heards[1].words.Key {
			t.Errorf("the brain hears %+v", b.said)
		}
	})
}

// An ear is told the names in front of them, where agents may read those.
func TestNamesForAnEar(t *testing.T) {
	t.Parallel()
	sam := &person{keepOut: []string{"Slack"}}
	slack := board("Slack", "Send", "Random")
	on := pretend.New(board("Board", "one", "two", "three"), slack)
	s := New(newBrain(func(*run) {}), mac, on, sam, nil, nil)
	if got := s.Names(t.Context(), 9); got != nil {
		t.Errorf("agents may not use this computer, and it reads %q", got)
	}
	s.Allow(true)
	equal(t, "all", s.Names(t.Context(), 9), []string{"one", "two", "three"})
	equal(t, "two", s.Names(t.Context(), 2), []string{"one", "two"})
	on.Switch(slack)
	if got := s.Names(t.Context(), 9); got != nil || on.Reads("Slack") != 0 {
		t.Errorf("an app they keep out was read %d times, and gives %q", on.Reads("Slack"), got)
	}
	if len(sam.asked) != 0 {
		t.Errorf("they were asked %q", sam.asked)
	}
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

// A run is asked to end also where nobody follows it any more, but not for long: the
// app may be about to quit.
func TestNobodyWaitsForARunToEnd(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b := newBrain(func(r *run) {
			time.Sleep(time.Second)
			r.does(`press "one"`)
			time.Sleep(time.Second)
		})
		b.hangs = true
		on, sam := pretend.New(board("Board", "one")), &person{}
		s := New(b, mac, on, sam, nil, &minds{})
		s.Allow(true)
		ctx, quit := context.WithCancel(t.Context())
		heard := later(0, func() { _ = s.Listen(ctx) })
		synctest.Wait()
		if err := s.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
		b.mu.Lock()
		b.begins(t.Context(), "handed", message{"", "go on with this"})
		b.mu.Unlock()
		time.Sleep(2 * time.Second)
		quit()
		began := time.Now()
		if heard(); time.Since(began) > stopIn {
			t.Errorf("it went on for %s", time.Since(began))
		}
		equal(t, "pressed", pressed(on), nil)
		equal(t, "they are told", sam.untold, []string{": " + halted})
	})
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

// An ear that is told the names of a window may hear one where nobody talks. That is said to an
// agent as ever, and it is no word of theirs that something is done for unasked.
func TestWhatOnlyNamesTheWindow(t *testing.T) {
	t.Parallel()
	s := New(newBrain(func(*run) {}), mac, pretend.New(board("Board", "Archive", "Priya Nair")), &person{}, nil, nil)
	if s.echoes("Archive") {
		t.Error("nobody was told a name, and it echoes one")
	}
	s.Allow(true)
	_ = s.Names(t.Context(), 9)
	for said, want := range map[string]bool{
		"Archive.": true, "archive": true, "Archive, Priya Nair.": true, "Archive it.": false, "Priya Nair, send it": false, "Archive. Thanks": false, "Priya": false, "": false, " . ": false,
	} {
		if s.echoes(said) != want {
			t.Errorf("%q only names the window: %v", said, !want)
		}
	}
	first, _ := s.Begin("Archive")
	if !first.first.echo {
		t.Error("their first words are taken for theirs")
	}
}

// What a deed is done for unasked goes with it to whoever puts the question: what they said, and
// have not had yet, whichever way it came to the agent.
func TestWhatADeedIsDoneFor(t *testing.T) {
	t.Parallel()
	press := `press "Archive"`
	for name, c := range map[string]struct {
		says func(t *testing.T, s *Session)
		run  func(r *run)
		want []string
	}{
		"they said it": {
			func(t *testing.T, s *Session) { _, _ = s.Heard(t.Context(), "archive it", true) },
			func(r *run) { r.does(press) },
			[]string{"archive it"},
		},
		"it is a name in the window": {
			func(t *testing.T, s *Session) { _, _ = s.Heard(t.Context(), "Archive", true) },
			func(r *run) { r.does(press) },
			[]string{""},
		},
		"they typed that name": {
			func(t *testing.T, s *Session) { _, _ = s.Heard(t.Context(), "Archive", false) },
			func(r *run) { r.does(press) },
			[]string{"Archive"},
		},
		"it came while the agent was at work": {
			func(t *testing.T, s *Session) {
				defer later(time.Second, func() { _, _ = s.Heard(t.Context(), "Archive", true) })()
				_, _ = s.Heard(t.Context(), "look at this", true)
			},
			func(r *run) { r.does(`press "one"`); r.awaits(); r.does(press) },
			[]string{"look at this", "look at this"},
		},
		"all of it is a name, first words and rest": {
			func(t *testing.T, s *Session) {
				on, begins := s.Begin("Archive")
				defer later(time.Second, func() { _ = on.End(t.Context(), "one", "Archive, one") })()
				_ = begins(t.Context())
			},
			func(r *run) { r.does(`press "one"`); r.awaits(); r.does(press) },
			[]string{"", ""},
		},
		"it was done, and another agent is handed the work": {
			func(t *testing.T, s *Session) { _, _ = s.Heard(t.Context(), "delete it", true) },
			func(r *run) {
				if r.does(press); r.id == "run1" {
					r.b.mu.Lock()
					r.b.begins(r.ctx, "handed", message{"", "go on with this"})
					r.b.mu.Unlock()
					r.finishes("handed")
				}
			},
			[]string{"delete it", ""},
		},
		"it was done by the one that was handed the work": {
			func(t *testing.T, s *Session) { _, _ = s.Heard(t.Context(), "delete it", true) },
			func(r *run) {
				if r.id == "run1" {
					r.does(`press "one"`)
					r.b.mu.Lock()
					r.b.begins(r.ctx, "handed", message{"", "go on with this"})
					r.b.mu.Unlock()
					time.Sleep(5 * time.Second) // it works on beside that one
				}
				r.does(press)
			},
			[]string{"delete it", "delete it", ""},
		},
		"done for what came later, and handed on": {
			func(t *testing.T, s *Session) {
				defer later(time.Second, func() { _, _ = s.Heard(t.Context(), "delete it", true) })()
				_, _ = s.Heard(t.Context(), "look at this", true)
			},
			func(r *run) {
				if r.id == "run1" {
					r.awaits()
					r.does(press)
					r.b.mu.Lock()
					r.b.begins(r.ctx, "handed", message{"", "go on with this"})
					r.b.mu.Unlock()
					r.finishes("handed")
					return
				}
				r.does(press)
			},
			[]string{"look at this delete it", ""},
		},
		"another agent was handed the work": {
			func(t *testing.T, s *Session) { _, _ = s.Heard(t.Context(), "Archive", true) },
			func(r *run) {
				if r.id == "run1" {
					r.b.mu.Lock()
					r.b.begins(r.ctx, "handed", message{"", "go on with this"})
					r.b.mu.Unlock()
					r.finishes("handed")
					return
				}
				r.does(press)
			},
			[]string{""},
		},
		"and that after some of it was done": {
			func(t *testing.T, s *Session) { _, _ = s.Heard(t.Context(), "archive it", true) },
			func(r *run) {
				switch r.id {
				case "run1":
					r.does(press, `press "No such thing"`)
				case "run2":
					r.b.mu.Lock()
					r.b.begins(r.ctx, "handed", message{"", "go on with this"})
					r.b.mu.Unlock()
					r.finishes("handed")
				default:
					r.told(t)
					r.does(press)
				}
			},
			[]string{"archive it", ""},
		},
		"what was heard wrong is for none": {
			func(t *testing.T, s *Session) {
				defer later(time.Second, func() { _ = s.Meant(t.Context(), "tidy the board", "archive it") })()
				_, _ = s.Heard(t.Context(), "archive it", true)
			},
			func(r *run) { r.awaits(); r.does(press) },
			[]string{"tidy the board"},
		},
		"what was heard wrong is another thing by now": {
			func(t *testing.T, s *Session) {
				defer later(time.Second, func() { _ = s.Meant(t.Context(), "tidy the board", "open the bored") })()
				_, _ = s.Heard(t.Context(), "archive it", true)
			},
			func(r *run) { r.awaits(); r.does(press) },
			[]string{"archive it tidy the board"},
		},
		"a name in it was heard otherwise": {
			func(t *testing.T, s *Session) {
				_, _ = s.Heard(t.Context(), "ask Meenakshi", true, HeardAs("ask Minakshi"))
			},
			func(r *run) { r.does(press) },
			[]string{"ask Minakshi"},
		},
		"it was, and they put another word right": {
			func(t *testing.T, s *Session) {
				_ = s.Meant(t.Context(), "ask Meenakshi today", "ask Meenakshi to die", HeardAs("ask Minakshi today"))
			},
			func(r *run) { r.does(press) },
			[]string{"ask Minakshi today"},
		},
		"it was done, and this computer says what was not": {
			func(t *testing.T, s *Session) { _, _ = s.Heard(t.Context(), "archive it", true) },
			func(r *run) {
				if r.id == "run2" {
					r.told(t) // it looks first
				}
				if r.does(press); r.id == "run1" {
					r.does(`press "No such thing"`)
				}
			},
			[]string{"archive it", ""},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				var got []string
				asked := func(_ context.Context, q act.Question) act.Answer {
					got = append(got, q.Said)
					return act.Answer{Yes: true, Of: q}
				}
				b := newBrain(c.run)
				if strings.HasPrefix(name, "it came") || strings.HasPrefix(name, "done for") || strings.HasPrefix(name, "all of it") || strings.HasPrefix(name, "what was heard") {
					b.steers()
				}
				on, who := pretend.New(board("Board", "one", "Archive")), &person{answers: []func(context.Context, act.Question) act.Answer{asked, asked, asked}}
				s := New(b, mac, on, who, nil, nil)
				s.Allow(true)
				_ = s.Names(t.Context(), 9)
				c.says(t, s)
				time.Sleep(20 * time.Second)
				equal(t, "it is done for", got, c.want)
			})
		})
	}
}

// While the next step waits for the person, whoever asks how it goes is told what for. A server that takes no
// word of that is told that the steps go on, or it would give this computer up.
func TestWhatHoldsAStepUpIsTold(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		no    int
		hold  func(j *job, yes bool)
		still string
		held  string
	}{
		"they have the mouse":  {0, func(j *job, yes bool) { asker{j.s.who, j}.Waits(act.App{Name: "Paint"}, yes) }, "working", "once they are in Paint and leave"},
		"and an older server":  {400, func(j *job, yes bool) { asker{j.s.who, j}.Waits(act.App{Name: "Paint"}, yes) }, "working", ""},
		"and one that is busy": {429, func(j *job, yes bool) { asker{j.s.who, j}.Waits(act.App{Name: "Paint"}, yes) }, "", ""}, // nothing is said twice at once
		"they are asked first": {0, func(j *job, yes bool) { j.s.asks(j, map[bool]context.CancelCauseFunc{true: func(error) {}}[yes]) }, "asking", "waits for their answer"},
		"nothing holds it up":  {0, func(*job, bool) {}, "working", ""},
	} {
		synctest.Test(t, func(t *testing.T) {
			b := newBrain(nil)
			b.no = c.no
			s := New(b, mac, nil, &person{}, nil, nil)
			j := s.begin("run1", "Max", words{})
			b.runs["run1"], b.looks["l1"] = &run{}, &waited{run: "run1"}
			j.looks = []string{"l1"}
			ctx, end := context.WithCancel(t.Context())
			go j.keep(ctx)
			c.hold(j, true)
			time.Sleep(beatEvery + time.Second)
			c.hold(j, false)
			time.Sleep(beatEvery)
			end()
			synctest.Wait()
			if c.still == "" && len(b.beats) == 1 {
				b.beats, b.held = append([]string{""}, b.beats...), append([]string{""}, b.held...) // the first was lost
			}
			if len(b.beats) != 2 || b.beats[0] != c.still || b.beats[1] != "working" || b.held[1] != "" ||
				(b.held[0] == "") != (c.held == "") || !strings.Contains(b.held[0], c.held) {
				t.Errorf("%s: told %q and %q", name, b.beats, b.held)
			}
		})
	}
}
