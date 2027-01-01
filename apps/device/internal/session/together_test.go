package session

import (
	"context"
	"errors"
	"fmt"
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

// board is an app with nothing but buttons, which shows how many were pressed.
func board(name string, buttons ...string) *pretend.Program {
	p, times := &pretend.Program{App: act.App{Name: name}, Takes: 80 * time.Millisecond}, 0
	p.Press = func(screen.Item) { times++ }
	p.Draw = func() []screen.Item {
		out := []screen.Item{
			{Kind: screen.Window, Name: name, Parent: -1, Enabled: true, W: 900, H: 600},
			{Kind: screen.Text, Value: fmt.Sprint(times, " so far"), Enabled: true, X: 10, Y: 400, W: 200, H: 20},
		}
		for i, b := range buttons {
			out = append(out, screen.Item{Kind: screen.Button, Name: b, Enabled: true, X: 10, Y: float64(30 * (i + 1)), W: 200, H: 20})
		}
		return out
	}
	return p
}

// steers sends everything said after the first to that one's run.
func (b *brain) steers() {
	b.to = func(agents.Words) []agents.Taken {
		return []agents.Taken{{Agent: "Max", RunID: "run1", Steered: len(b.runs) > 0}}
	}
}

func pressed(on *pretend.Computer) (out []string) {
	for _, d := range on.Did() {
		if _, what, ok := strings.Cut(d, "press "); ok {
			out = append(out, strings.Trim(what, `"`))
		}
	}
	return out
}

// later does something in a while. What it gives waits until that is done.
func later(d time.Duration, f func()) (wait func()) {
	var done sync.WaitGroup
	done.Go(func() {
		time.Sleep(d)
		f()
	})
	return done.Wait
}

// Stop is for all that goes on here, whatever it is in the middle of: the question
// is gone, nothing is sent, and what an agent still writes is not done.
func TestStopEndsEverythingAtOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{answers: []func(context.Context, act.Question) act.Answer{never}}
		s, b, mail, on := atWork(t, sam, func(r *run) {
			r.does(answersPriya("Friday works.")...)
			<-r.ctx.Done()
			r.does(`press "Archive"`) // it ends within a second, and not before
		})
		wait := later(10*time.Second, func() {
			before := time.Now()
			if err := s.Stop(t.Context(), "run1", "run9"); err != nil || time.Since(before) > 0 {
				t.Errorf("Stop took %s: %v", time.Since(before), err)
			}
		})
		began := time.Now()
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		wait()
		if took := time.Since(began); took > 11*time.Second {
			t.Errorf("it went on for %s after a stop at 10", took)
		}
		unsent(t, mail)
		equal(t, "asked to stop", b.stopped(), []string{"run1", "run9"}) // the second does nothing here
		equal(t, "the person hears", sam.heard, []string{"run1 cancelled"})
		if slices.ContainsFunc(on.Did(), func(d string) bool { return strings.Contains(d, "Archive") }) || len(b.said) != 1 || len(s.jobs) != 0 {
			t.Errorf("did %q, said %d things, %d jobs left: want nothing after the stop", on.Did(), len(b.said), len(s.jobs))
		}
	})
}

// Words may still be on their way as the person stops everything.
func TestStopIsForWordsOnTheirWayAsWell(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{}
		s, b, mail, on := atWork(t, sam, func(r *run) {
			r.does(answersPriya("Friday works.")...)
			time.Sleep(5 * time.Second) // it hears of it late
		})
		b.trip, b.deaf = 2*time.Second, true
		wait := later(time.Second, func() {
			_ = s.Stop(t.Context())
		})
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		wait()
		unsent(t, mail)
		equal(t, "asked to stop", b.stopped(), []string{"run1"})
		if len(on.Did()) != 0 || len(sam.untold) != 0 { // they know that they stopped it
			t.Errorf("did %q, and they are told %q, want nothing", on.Did(), sam.untold)
		}
	})
}

// A run that was stopped elsewhere, or failed, does nothing more here either.
func TestARunThatIsStoppedElsewhereStopsHere(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{answers: []func(context.Context, act.Question) act.Answer{never}}
		s, b, mail, _ := atWork(t, sam, func(r *run) {
			r.does(answersPriya("Friday works.")...)
			time.Sleep(10 * time.Second)
			r.stop()
		})
		began := time.Now()
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		unsent(t, mail)
		if took := time.Since(began); took > 11*time.Second || len(b.stopped()) != 0 || len(s.jobs) != 0 {
			t.Errorf("it went on for %s, and asked to stop %q, with %d jobs left", took, b.stopped(), len(s.jobs))
		}
	})
}

// A stream may lose its connection with nobody told, and what is said next has one
// of its own, which begins where the chat was heard to. So every step is done once
// and in order, and at once, whichever stream brings it.
func TestTwoStreamsAreOneChat(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{}
		mail, app := inbox(), board("Board", "one", "two", "three", "four", "five", "six")
		var began time.Time
		b := newBrain(func(r *run) {
			if r.id != "run1" {
				time.Sleep(20 * time.Second)
				return
			}
			r.does(`press "one"`, `press "two"`)
			time.Sleep(time.Second)
			r.b.mu.Lock()
			r.b.cut["count"] = true
			r.b.mu.Unlock()
			r.does(`press "three"`)
			time.Sleep(5 * time.Second) // they speak to another agent meanwhile
			began = time.Now()
			r.does(`press "four"`, `press "five"`)
			r.told(t)
			if took := time.Since(began); took > time.Second {
				t.Errorf("two steps took %s, as the first stream was dead", took)
			}
			r.b.mu.Lock()
			r.b.cut["count"] = false // it is there again, and brings all of it once more
			r.b.mu.Unlock()
			time.Sleep(time.Second)
			r.does(`press "six"`)
		})
		on := pretend.New(app, &mail.Program)
		s := New(b, mac, on, sam, nil, &minds{})
		s.Allow(true)
		wait := later(5*time.Second, func() {
			if err := s.tells(t.Context(), "Coder, what is the time?", false); err != nil {
				t.Error(err)
			}
		})
		if err := s.tells(t.Context(), "count", false); err != nil {
			t.Fatal(err)
		}
		wait()
		equal(t, "pressed", pressed(on), []string{"one", "two", "three", "four", "five", "six"})
		if !slices.IsSorted(sam.seqs) || len(slices.Compact(slices.Clone(sam.seqs))) != len(sam.seqs) || len(sam.seqs) == 0 {
			t.Errorf("the person hears events %v, want each once and in order", sam.seqs)
		}
	})
}

// A person has one chat on all their computers, and each does only what is asked
// of it.
func TestAnotherComputersStepsAreLeftToIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s, _, _, on := atWork(t, &person{}, func(r *run) {
			r.doesAt("another", `press 1`)
			r.does(`press 2`)
			r.device(agents.Asked{DeviceID: "another", Look: "theirs"})
			r.told(t)
		})
		if err := s.tells(t.Context(), "Open Priya's mail", true); err != nil {
			t.Fatal(err)
		}
		equal(t, "pressed", pressed(on), []string{"Priya Nair, Friday, 10:12"})
	})
}

// With no leave given, words go out alone: no window, and nothing that would let
// an agent use this computer.
func TestNothingIsShownOrDoneWithNoLeave(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s, b, _, on := atWork(t, &person{}, func(r *run) { r.does(`press "Dana Kim"`) })
		s.Allow(false)
		if err := s.tells(t.Context(), "What does she want?", true); err != nil {
			t.Fatal(err)
		}
		if b.said[0].Computer != nil || on.Reads("Mail") != 0 || len(on.Did()) != 0 {
			t.Errorf("the brain gets %+v; the window was read %d times, and %q was done", b.said[0].Computer, on.Reads("Mail"), on.Did())
		}
		if len(b.said) != 1 {
			t.Errorf("said %+v: an agent is not told again and again that it may not", b.said)
		}
	})
}

// Leave that is taken back counts at once: for a question that is open, for the
// steps after it, and for the window.
func TestLeaveIsTakenBackAtOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{answers: []func(context.Context, act.Question) act.Answer{never}}
		s, _, mail, on := atWork(t, sam, func(r *run) {
			r.does(append(answersPriya("Friday works."), `press "Archive"`)...)
			if got := r.told(t); got.Problem != noLeave || got.Screen != nil || len(got.Done) != 3 {
				t.Errorf("the agent is told %+v, want its three steps, that it has no leave, and no window", got)
			}
			r.does(`press "Dana Kim"`) // which nobody is asked about
			if got := r.told(t); got.Problem != noLeave || got.Screen != nil || len(got.Done) != 0 {
				t.Errorf("then it is told %+v, want the same and nothing done", got)
			}
		})
		var reads int
		wait := later(10*time.Second, func() {
			s.Allow(false)
			synctest.Wait()
			reads = on.Reads("Mail")
		})
		began := time.Now()
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		wait()
		unsent(t, mail)
		if took := time.Since(began); took > 11*time.Second || on.Reads("Mail") != reads {
			t.Errorf("it went on for %s, and read the window %d times after leave was taken back", took, on.Reads("Mail")-reads)
		}
	})
}

// Two agents may work one computer. One step is done at a time, those of each in
// the order it wrote them, and a number is of the window that agent was shown. One
// that waits for the other's question is told that this computer is at it.
func TestTwoAgentsAtOneComputer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{answers: []func(context.Context, act.Question) act.Answer{after(4*time.Minute, act.Answer{Yes: true})}}
		app := board("Board", "one", "two", "three")
		mail := inbox()
		b := newBrain(func(r *run) {
			if r.id == "run1" {
				r.does(answersPriya("Friday works.")...)
				if got := r.told(t); got.Problem != "" || len(got.Done) != 4 {
					t.Errorf("the first is told %+v, want its four steps", got)
				}
				return
			}
			time.Sleep(time.Second)
			r.does(`press 1`, `press 3`, `press 2`)
			if got := r.told(t); got.Problem != "" || len(got.Done) != 3 || !strings.Contains(*got.Screen, "App: Board") {
				t.Errorf("the second is told %+v, want its three steps and its own window", got)
			}
		})
		on := pretend.New(&mail.Program, app)
		s := New(b, mac, on, sam, nil, &minds{})
		s.Allow(true)
		wait := later(5*time.Second, func() {
			on.Switch(app)
			if err := s.tells(t.Context(), "Press them all", true); err != nil {
				t.Error(err)
			}
		})
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		wait()
		equal(t, "pressed", pressed(on), []string{"Priya Nair, Friday, 10:12", "Reply", "Send", "one", "three", "two"})
		if !slices.Contains(b.beats, "asking") || !slices.Contains(b.beats, "working") {
			t.Errorf("they were told %q while they waited, want asking and working", b.beats)
		}
	})
}

// A computer that sleeps in the middle of a job wakes up to an agent that gave up
// on it long ago, and to a person who does something else by now.
func TestWhatWasSleptThroughIsNotDone(t *testing.T) {
	t.Parallel()
	// Its agent may not have heard yet that they are asked, and then waits for half a
	// minute only.
	for _, long := range []time.Duration{8 * time.Hour, 40 * time.Second} {
		t.Run(fmt.Sprint("a question is over after ", long), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				sam := &person{}
				s, _, mail, _ := atWork(t, sam, func(r *run) {
					r.does(answersPriya("Friday works.")...)
					if got := r.told(t); got.Problem != asleep {
						t.Errorf("the agent is told %+v, want that the computer was asleep", got)
					}
				})
				var slept atomic.Int64
				s.wall = func() time.Time { return time.Now().Add(time.Duration(slept.Load())) }
				sam.answers = []func(context.Context, act.Question) act.Answer{func(_ context.Context, q act.Question) act.Answer {
					slept.Store(int64(long))
					return act.Answer{Yes: true, Of: q} // as the lid opens
				}}
				if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
					t.Fatal(err)
				}
				unsent(t, mail)
			})
		})
	}
	t.Run("a question is taken down", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			sam := &person{}
			s, _, mail, _ := atWork(t, sam, func(r *run) {
				r.does(answersPriya("Friday works.")...)
				r.told(t)
			})
			var slept atomic.Int64
			s.wall = func() time.Time { return time.Now().Add(time.Duration(slept.Load())) }
			sam.answers = []func(context.Context, act.Question) act.Answer{func(ctx context.Context, q act.Question) act.Answer {
				slept.Store(int64(8 * time.Hour))
				return never(ctx, q)
			}}
			began := time.Now()
			if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
				t.Fatal(err)
			}
			unsent(t, mail)
			if took := time.Since(began); took > 5*time.Second {
				t.Errorf("the question stood for %s after the computer woke up", took)
			}
		})
	})
	t.Run("the steps after it", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			sam, began := &person{}, time.Now()
			s, _, _, on := atWork(t, sam, func(r *run) {
				r.does(`press 2`, `press "Reply"`, `press "Archive"`)
				if got := r.told(t); got.Problem != asleep || len(got.Done) != 1 {
					t.Errorf("the agent is told %+v, want its first step, and that the rest was slept through", got)
				}
			})
			s.wall = func() time.Time {
				if time.Since(began) < 60*time.Millisecond {
					return time.Now()
				}
				return time.Now().Add(time.Minute) // the lid was closed in the first step, with all of them heard
			}
			if err := s.tells(t.Context(), "Archive Priya's mail", true); err != nil {
				t.Fatal(err)
			}
			equal(t, "pressed", pressed(on), []string{"Priya Nair, Friday, 10:12"})
		})
	})
}

// A stream that was dead for a while brings steps that are old by then.
func TestStepsThatAreHeardTooLateAreNotDone(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		dead time.Duration
		done int
	}{"soon enough": {20 * time.Second, 1}, "too late": {40 * time.Second, 0}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				sam := &person{}
				s, b, _, on := atWork(t, sam, func(r *run) {
					r.b.mu.Lock()
					r.b.cut["Open it"] = true
					r.b.mu.Unlock()
					r.does(`press 2`)
					time.Sleep(c.dead)
					r.b.mu.Lock()
					r.b.cut["Open it"] = false
					r.b.mu.Unlock()
				})
				if err := s.tells(t.Context(), "Open it", true); err != nil {
					t.Fatal(err)
				}
				if len(on.Did()) != c.done || len(b.said) != 1 {
					t.Errorf("did %q and said %+v, want %d steps and nothing more said", on.Did(), b.said, c.done)
				}
				equal(t, "they are told", sam.untold, map[int][]string{0: {"Max: " + asleep}}[c.done])
			})
		})
	}
}

// Whom something said is for is known a moment later. Nothing is done until then:
// it may have been "no, wait". An agent it is not for goes on after that. One it is
// for hears what was not done because of it, and goes on from there.
func TestNothingIsDoneWhileWordsAreOnTheirWay(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		run  string
		want []string
	}{
		"for this one": {"run1", []string{"one", "six"}},
		"for another":  {"run2", []string{"one", "two", "three", "six"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				app := board("Board", "one", "two", "three", "four", "six")
				var on *pretend.Computer
				b := newBrain(func(r *run) {
					if r.id != "run1" {
						return
					}
					r.does(`press "one"`)
					time.Sleep(1500 * time.Millisecond) // they speak at 1 s, which gets there at 3
					r.does(`press "two"`, `press "three"`)
					time.Sleep(time.Second)
					equal(t, "pressed before anyone had their words", pressed(on), []string{"one"})
					time.Sleep(2 * time.Second)
					if c.run == "run1" {
						equal(t, "it reads", r.reads(), []string{"wait"})
						r.does(`press "four"`) // it does not know yet that two and three were not done
						if got := r.told(t); got.Problem != theySpoke || len(got.Done) != 1 {
							t.Errorf("the agent is told %+v, want one step, and that they spoke before the next", got)
						}
					}
					r.does(`press "six"`)
				})
				b.to = func(w agents.Words) []agents.Taken {
					if w.Text == "wait" {
						return []agents.Taken{{RunID: c.run, Steered: c.run == "run1"}}
					}
					return []agents.Taken{{RunID: "run1"}}
				}
				on = pretend.New(app)
				s := New(b, mac, on, &person{}, nil, &minds{})
				s.Allow(true)
				wait := later(time.Second, func() {
					b.mu.Lock()
					b.trip = 2 * time.Second
					b.mu.Unlock()
					if err := s.tells(t.Context(), "wait", false); err != nil {
						t.Error(err)
					}
				})
				if err := s.tells(t.Context(), "Press them", true); err != nil {
					t.Fatal(err)
				}
				wait()
				equal(t, "pressed", pressed(on), c.want)
			})
		})
	}
}

// What the person says may go to the run whose question is open. It is no answer
// to that, and a yes a moment later would be to the old words.
func TestAQuestionIsTakenBackAsTheirWordsReachItsAgent(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{answers: []func(context.Context, act.Question) act.Answer{after(time.Minute, act.Answer{Yes: true})}}
		s, b, mail, _ := atWork(t, sam, func(r *run) {
			r.does(answersPriya("Friday works.")...)
			equal(t, "it reads", r.awaits(), []string{"make it Saturday"})
			if got := r.told(t); got.Problem != theySpoke || len(got.Done) != 3 {
				t.Errorf("the agent is told %+v, want its three steps, and that they spoke before the last", got)
			}
			r.does(`type "Message" "Saturday works."`, `press "Send"`)
		})
		b.steers()
		wait := later(10*time.Second, func() {
			if err := s.tells(t.Context(), "make it Saturday", false); err != nil {
				t.Error(err)
			}
		})
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		wait()
		if want := []pretend.Reply{{To: "Priya Nair", Text: "Saturday works."}}; !slices.Equal(mail.Sent, want) || len(b.said) != 2 {
			t.Errorf("sent %+v, want %+v; said %+v", mail.Sent, want, b.said)
		}
	})
}

// An agent may ask the person something itself. Their answer interrupts nothing: it
// asked for it, and what it wrote before that goes on.
func TestAnAnswerToTheAgentStopsNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		app := board("Board", "one", "two", "three")
		app.Takes = 400 * time.Millisecond // so that they answer in the middle of it
		on := pretend.New(app)
		b := newBrain(func(r *run) {
			r.does(`press "one"`, `press "two"`)
			equal(t, "they answer", r.awaits(), []string{"Priya Nair"})
			r.does(`press "three"`)
			if got := r.told(t); got.Problem != "" || len(got.Done) != 3 {
				t.Errorf("the agent is told %+v, want all three steps", got)
			}
		})
		b.to = func(agents.Words) []agents.Taken {
			return []agents.Taken{{Agent: "Max", RunID: "run1", Steered: len(b.runs) > 0, Answers: len(b.runs) > 0}}
		}
		s := New(b, mac, on, &person{}, nil, &minds{})
		s.Allow(true)
		wait := later(300*time.Millisecond, func() {
			if err := s.tells(t.Context(), "Priya Nair", false); err != nil {
				t.Error(err)
			}
		})
		if err := s.tells(t.Context(), "Press them", true); err != nil {
			t.Fatal(err)
		}
		wait()
		equal(t, "pressed", pressed(on), []string{"one", "two", "three"})
	})
}

// Words that got there may be said again, as what the server said to them was
// lost. Whom they are for is in no answer then. They may be for an agent at work
// here, so it stops for them.
func TestWordsForNobodyKnowsWhomStopWhatGoesOn(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		to   agents.Taken
		done int
	}{
		"said before":         {agents.Taken{Agent: "Max"}, 1},
		"for nobody, and why": {agents.Taken{Agent: "Max", Unanswered: "it may not start runs"}, 3},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				app := board("Board", "one", "two", "three")
				on := pretend.New(app)
				b := newBrain(func(r *run) {
					r.does(`press "one"`)
					time.Sleep(2 * time.Second)
					r.does(`press "two"`, `press "three"`)
					if got := r.told(t); len(got.Done) != c.done || (got.Problem == theySpoke) != (c.done == 1) {
						t.Errorf("the agent is told %+v, want %d steps", got, c.done)
					}
				})
				b.to = func(w agents.Words) []agents.Taken {
					if w.Text == "wait" {
						return []agents.Taken{c.to}
					}
					return []agents.Taken{{RunID: "run1"}}
				}
				s := New(b, mac, on, &person{}, nil, &minds{})
				s.Allow(true)
				wait := later(time.Second, func() {
					if err := s.tells(t.Context(), "wait", false); err != nil {
						t.Error(err)
					}
				})
				if err := s.tells(t.Context(), "Press them", true); err != nil {
					t.Fatal(err)
				}
				wait()
			})
		})
	}
}

// A step may be on its way to its question as they speak, or take their leave back.
// It is asked nothing any more then: a yes would be to what was before that.
func TestAQuestionThatComesTooLateIsNotAsked(t *testing.T) {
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
				began := time.Now()
				early, late := board("Board", "one"), board("Board", "one", "Delete")
				app := &pretend.Program{App: early.App, Draw: func() []screen.Item {
					if time.Since(began) < 2*time.Second {
						return early.Draw()
					}
					return late.Draw()
				}}
				sam := &person{answers: []func(context.Context, act.Question) act.Answer{after(time.Minute, act.Answer{Yes: true})}}
				on := pretend.New(app)
				b := newBrain(func(r *run) {
					r.does(`press "Delete"`) // which is not there yet
					if got := r.told(t); got.Problem != c.why || time.Since(began) > 5*time.Second {
						t.Errorf("after %s the agent is told %+v, want %q at once", time.Since(began), got, c.why)
					}
				})
				b.steers()
				s := New(b, mac, on, sam, nil, &minds{})
				s.Allow(true)
				wait := later(time.Second, func() { c.then(t, s) })
				if err := s.tells(t.Context(), "Delete it", true); err != nil {
					t.Fatal(err)
				}
				wait()
				equal(t, "pressed", pressed(on), nil)
			})
		})
	}
}

// Signed out, this computer stops at once, whichever stream hears of it first.
func TestASignedOutComputerStopsAtOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{answers: []func(context.Context, act.Question) act.Answer{never}}
		s, b, mail, _ := atWork(t, sam, func(r *run) {
			r.does(answersPriya("Friday works.")...)
			<-r.ctx.Done()
		})
		wait := later(10*time.Second, func() {
			b.mu.Lock()
			b.gone = &agents.SignedOutError{By: "Asha"}
			b.mu.Unlock()
		})
		began := time.Now()
		err := s.tells(t.Context(), "Tell Priya Friday works", true)
		if out := new(agents.SignedOutError); !errors.As(err, &out) || time.Since(began) > 11*time.Second {
			t.Errorf("after %s Say gives %v, want at once that it is signed out", time.Since(began), err)
		}
		wait()
		unsent(t, mail)
		if len(b.stopped()) != 0 {
			t.Errorf("asked to stop %q with a key that opens nothing", b.stopped())
		}
		b.runs["run1"].quits()
	})
}

// hung is a computer whose windows cannot be read for a while.
type hung struct {
	*pretend.Computer
	until time.Time
}

func (h hung) Read(ctx context.Context, app act.App) (screen.View, error) {
	select {
	case <-time.After(time.Until(h.until)):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return h.Computer.Read(ctx, app)
}

// An app that hangs does not hold up what is said.
func TestWordsDoNotWaitForAnAppThatHangs(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail, began := inbox(), time.Now()
		b := newBrain(func(r *run) {
			if took := time.Since(began); took > 1100*time.Millisecond {
				t.Errorf("the words were out after %s", took)
			}
			if got := r.told(t); got.Screen == nil {
				t.Errorf("the agent is told %+v, want the window once it can be read", got)
			}
		})
		s := New(b, mac, hung{pretend.New(&mail.Program), began.Add(10 * time.Second)}, &person{}, nil, &minds{})
		s.Allow(true)
		if err := s.tells(t.Context(), "What does she want?", true); err != nil {
			t.Fatal(err)
		}
		if b.said[0].Computer == nil || b.said[0].Computer.Screen != "" {
			t.Errorf("the brain gets %+v, want leave and no window", b.said[0].Computer)
		}
	})
}

// What an agent is told after its run is of the app it worked in, though the
// person is in another by then.
func TestAnAgentIsToldOfTheAppItWorkedIn(t *testing.T) {
	t.Parallel()
	for name, asked := range map[string]bool{"a step went wrong": false, "they said something else": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				mail, app := inbox(), board("Board", "one")
				on, sam := pretend.New(&mail.Program, app), &person{}
				b := newBrain(func(r *run) {
					if r.id == "run1" {
						r.does(answersPriya("Friday works.")...)
						if !asked {
							r.does(`press "No such thing"`)
						}
						return
					}
					if got := r.told(t); got.Screen == nil || !strings.Contains(*got.Screen, "App: Mail") {
						t.Errorf("the agent is told %+v, want the window of Mail", got)
					}
				})
				sam.answers = []func(context.Context, act.Question) act.Answer{func(_ context.Context, q act.Question) act.Answer {
					on.Switch(app)
					if asked {
						return act.Answer{Said: "make it Saturday", Of: q}
					}
					return act.Answer{Yes: true, Of: q}
				}}
				s := New(b, mac, on, sam, nil, &minds{})
				s.Allow(true)
				if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
					t.Fatal(err)
				}
				if len(b.said) != 2 {
					t.Errorf("said %+v, want one more thing", b.said)
				}
			})
		})
	}
}

// "Coder, what is the time?" in place of a yes is no yes either, though the agent
// that asked never hears of it but for that.
func TestWordsForAnotherAreNoYes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{answers: []func(context.Context, act.Question) act.Answer{says("Coder, what is the time?")}}
		s, b, mail, _ := atWork(t, sam, func(r *run) {
			if r.id != "run1" {
				return
			}
			r.does(append(answersPriya("Friday works."), `press "Archive"`)...)
			if got := r.told(t); got.Problem != saidOther || len(got.Done) != 3 {
				t.Errorf("the agent is told %+v, want that they did not say yes", got)
			}
		})
		b.to = func(agents.Words) []agents.Taken {
			if len(b.runs) > 0 {
				return []agents.Taken{{Agent: "Coder", RunID: "run2"}}
			}
			return []agents.Taken{{Agent: "Max", RunID: "run1"}}
		}
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		unsent(t, mail)
	})
}

// Words that reach nobody may have been a no. Whoever is at work stops for them,
// and hears of them from this computer. The person hears that they were lost.
func TestWordsThatAreLostStopWhatGoesOn(t *testing.T) {
	t.Parallel()
	for name, asked := range map[string]bool{"said by themselves": false, "in place of a yes": true, "while they are asked": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				sam, began := &person{}, time.Now()
				if asked {
					sam.answers = append(sam.answers, says("not that one"))
				} else {
					sam.answers = append(sam.answers, after(time.Minute, act.Answer{Yes: true}))
				}
				s, b, mail, _ := atWork(t, sam, func(r *run) {
					r.does(`press 2`)
					if name == "said by themselves" {
						time.Sleep(3 * time.Second)
					}
					r.does(`press "Reply"`, `type "Message" "Friday works."`, `press "Send"`)
					if got := r.told(t); got.Problem != "They said “not that one” meanwhile, which did not reach you." {
						t.Errorf("the agent is told %+v, want what they said", got)
					}
					if took := time.Since(began); took > 5*time.Second {
						t.Errorf("the agent is told after %s, want at once", took)
					}
				})
				b.lost["not that one"] = errors.New("no way through")
				b.lost["not that one"+noYes] = errors.New("no way through")
				wait := func() {}
				if !asked {
					wait = later(time.Second, func() {
						if err := s.tells(t.Context(), "not that one", false); err == nil {
							t.Error("nobody was told that the words were lost")
						}
					})
				}
				err := s.tells(t.Context(), "Tell Priya Friday works", true)
				wait()
				if want := map[bool][]string{true: {"not that one: no way through"}}[asked]; err != nil || !slices.Equal(sam.lost, want) {
					t.Errorf("Say gives %v, and they hear that %q was lost, want %q", err, sam.lost, want)
				}
				unsent(t, mail)
			})
		})
	}
}

// What they say may be about another window than the one an agent works in. It goes
// on there where they point at it themselves, by a list of that window alone. That it
// seems to be about that window is a guess, which may be wrong: the window goes along,
// and the work stays where it is.
func TestTheWorkGoesWhereTheirWordsAre(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		said    string
		guess   bool
		keepOut []string // the app they are in is not allowed yet
		app     string   // where the work goes on
		numbers bool     // whether those of its window still hold
		window  bool     // whether theirs goes along
	}{
		"they point at it":            {"and here", true, nil, "Board", false, true},
		"though nobody guesses it":    {"and here", false, nil, "Board", false, false},
		"in an app they did not let":  {"and here", true, []string{"Board"}, "Board", false, false},
		"it seems to be about that":   {"what about the invoice", true, nil, "Mail", false, true},
		"about nothing on the screen": {"what about the invoice", false, nil, "Mail", true, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				mail, app := inbox(), board("Board", "one", "two")
				on := pretend.New(&mail.Program, app)
				b := newBrain(func(r *run) {
					r.does(`press 2`)
					r.awaits()
					r.does(`press 1`)
					got := r.told(t)
					if c.numbers != (got.Problem == "") || !c.numbers && !strings.Contains(got.Problem, "there is no item 1 on the list") {
						t.Errorf("the agent is told %+v, want that its number holds: %v", got, c.numbers)
					}
					if got.Screen == nil || !strings.Contains(*got.Screen, "App: "+c.app+".") {
						t.Errorf("the agent is told %+v, want the window of %s", got, c.app)
					}
				})
				b.steers()
				s := New(b, mac, on, &person{keepOut: c.keepOut}, nil, &minds{})
				s.Allow(true)
				wait := later(5*time.Second, func() {
					on.Switch(app)
					if err := s.tells(t.Context(), c.said, c.guess); err != nil {
						t.Error(err)
					}
				})
				if err := s.tells(t.Context(), "Open Priya's mail", true); err != nil {
					t.Fatal(err)
				}
				wait()
				if got := b.said[1].Computer.Screen; (got != "") != c.window {
					t.Errorf("the brain gets %q with the words, want a window: %v", got, c.window)
				}
			})
		})
	}
}

// Words never wait for the person to let an app be used. They go out without the
// window, and the question comes as the agent looks.
func TestWordsDoNotWaitForAnAppToBeAllowed(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{keepOut: []string{"Mail"}}
		s, b, _, _ := atWork(t, sam, func(r *run) {
			sam.mu.Lock()
			equal(t, "asked before the words were out", sam.may, nil)
			sam.mu.Unlock()
			if got := r.told(t); got.Screen == nil || got.Problem != "" {
				t.Errorf("the agent is told %+v, want the window once they were asked", got)
			}
		})
		if err := s.tells(t.Context(), "What does she want?", true); err != nil {
			t.Fatal(err)
		}
		if b.said[0].Computer == nil || b.said[0].Computer.Screen != "" {
			t.Errorf("the brain gets %+v, want leave and no window", b.said[0].Computer)
		}
		equal(t, "asked for", sam.may, []string{"Mail"})
	})
}

// However much an app shows, and whatever it holds, the brain takes its window: with
// something said, and as an agent looks.
func TestTheBrainTakesAnyWindow(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		app := board("Board", "one")
		app.Menus = screen.Menus{{Kind: screen.MenuName, Name: "History\x00", Parent: -1, Enabled: true}}
		for i := range 5000 {
			app.Menus = append(app.Menus, screen.Item{Kind: screen.Command, Name: fmt.Sprint(i, strings.Repeat("ß", 60)), Enabled: true})
		}
		app.Draw = func() []screen.Item {
			out := []screen.Item{{Kind: screen.Window, Name: "Board\x00", Parent: -1, Enabled: true, W: 900, H: 600}}
			for i := range 200 {
				out = append(out, screen.Item{Kind: screen.Text, Value: strings.Repeat("ß\x00", 700), Enabled: true, X: 10, Y: float64(30 * i), W: 200, H: 20})
			}
			return append(out, screen.Item{Kind: screen.Page, Name: "Page", Enabled: true, W: 900, H: 500})
		}
		app.Page = func() act.Page {
			return act.Page{Loaded: true, Words: strings.Repeat("Read it\x00, all of it.\n\n"+strings.Repeat("ß", 900)+"\n\n", 200)}
		}
		b := newBrain(func(r *run) {
			if got := r.told(t); got.Screen == nil || got.Problem != "" {
				t.Errorf("the agent is told %+v, want the window", got)
			}
		})
		s := New(b, mac, pretend.New(app), &person{}, nil, &minds{})
		s.Allow(true)
		if err := s.tells(t.Context(), "Read it", true); err != nil {
			t.Fatal(err)
		}
		if got := b.said[0].Computer.Screen; !strings.Contains(got, "Parts of the whole page") || !strings.Contains(got, "Its menus") {
			t.Errorf("the brain gets %.200q with the words, want all of the window", got)
		}
	})
}

// What is said of a step is cut on a letter's start.
func TestALineIsCutWhereALetterEnds(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{strings.Repeat("ß", 10): "ßßß…", "ßß": "ßß", "a\x00b": "ab"} {
		if got := cut(in, 10); got != want {
			t.Errorf("cut gives %q, want %q", got, want)
		}
	}
}

// Steps also come with an answer to a request, with nothing said at all, and from
// a run that was handed the work.
func TestStepsComeOnEveryStream(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		app := board("Board", "one", "two", "three", "four")
		on := pretend.New(app)
		b := newBrain(func(r *run) {
			if r.id != "run1" {
				r.does(`press "four"`, `press "one"`, `press "four"`)
				return
			}
			r.does(`press "one"`)
			r.awaits() // a yes to what it asked leave for
			r.does(`press "two"`)
			r.awaits() // one that comes from elsewhere
			r.does(`press "three"`, `press "one"`, `press "two"`, `press "three"`)
			r.b.mu.Lock()
			r.b.begins(r.ctx, "handed", message{"", "go on with this"})
			r.b.mu.Unlock()
		})
		sam := &person{}
		s := New(b, mac, on, sam, nil, &minds{})
		s.Allow(true)
		ctx, quit := context.WithCancel(t.Context())
		listening := later(0, func() {
			if err := s.Listen(ctx); !errors.Is(err, context.Canceled) {
				t.Errorf("Listen ends with %v, want that it was ended", err)
			}
		})
		synctest.Wait()
		if err := s.tells(t.Context(), "Press them", false); err != nil {
			t.Fatal(err)
		}
		equal(t, "pressed as the words are answered", pressed(on), []string{"one"})
		if err := s.Decide(t.Context(), "run1", true, ""); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		equal(t, "pressed after the yes", pressed(on), []string{"one", "two"})
		b.mu.Lock()
		b.runs["run1"].waits = false
		b.runs["run1"].unread = []message{{"", "yes"}}
		b.mu.Unlock()
		time.Sleep(10 * time.Second)
		equal(t, "pressed with nothing said", pressed(on), []string{"one", "two", "three", "one", "two", "three", "four", "one", "four"})
		quit()
		listening()
		if len(s.jobs) != 0 {
			t.Errorf("%d jobs are left", len(s.jobs))
		}
		if !slices.IsSorted(sam.seqs) || len(slices.Compact(slices.Clone(sam.seqs))) != len(sam.seqs) {
			t.Errorf("the person hears events %v, want each once and in order", sam.seqs)
		}
	})
}

// As the program ends nothing goes on, in the middle of a step or of a question.
func TestNothingGoesOnAsTheProgramEnds(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{answers: []func(context.Context, act.Question) act.Answer{never}}
		s, _, mail, _ := atWork(t, sam, func(r *run) {
			r.does(answersPriya("Friday works.")...)
			if _, err := r.sees(); !errors.Is(err, errSilent) {
				t.Errorf("the agent's look ends with %v, want that nobody is there", err)
			}
		})
		ctx, quit := context.WithCancel(t.Context())
		wait := later(10*time.Second, quit)
		if err := s.tells(ctx, "Tell Priya Friday works", true); !errors.Is(err, context.Canceled) {
			t.Errorf("Say ends with %v, want that it was ended", err)
		}
		wait()
		unsent(t, mail)
		time.Sleep(6 * time.Minute) // until the agent has given up as well
	})
}

// A run may go on for a moment, and end by itself, as it is asked to stop. Nothing
// it still writes is done, and nothing of it is left.
func TestARunThatEndsAsItIsStoppedIsOver(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{answers: []func(context.Context, act.Question) act.Answer{never}}
		s, b, mail, on := atWork(t, sam, func(r *run) {
			r.does(answersPriya("Friday works.")...)
			time.Sleep(6 * time.Second)
			r.does(`press "Archive"`)
			time.Sleep(4 * time.Second)
		})
		b.deaf = true
		wait := later(5*time.Second, func() { _ = s.Stop(t.Context()) })
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		wait()
		unsent(t, mail)
		if len(s.jobs) != 0 || len(b.said) != 1 {
			t.Errorf("%d jobs are left, and %d things were said, want none and one", len(s.jobs), len(b.said))
		}
		equal(t, "pressed", pressed(on), []string{"Priya Nair, Friday, 10:12", "Reply"})
	})
}

// Say returns once its agents are done here, also where another stream brought
// what they asked.
func TestSayWaitsForWhatAnotherStreamBrought(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		works func(r *run)
		left  int // jobs, as it returns
	}{
		"it waits for them":  {func(r *run) { r.does(`press "one"`); r.awaits() }, 1},
		"it is over":         {func(r *run) { r.does(`press "one"`) }, 0},
		"it looked, at last": {func(r *run) { go func() { _, _ = r.sees() }(); r.awaits() }, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				app := board("Board", "one")
				app.Takes = 800 * time.Millisecond
				on := slowly{pretend.New(app)}
				b := newBrain(c.works)
				b.lag["Press it"] = 200 * time.Millisecond
				s := New(b, mac, on, &person{}, nil, &minds{})
				s.Allow(true)
				ctx, quit := context.WithCancel(t.Context())
				listening := later(0, func() { _ = s.Listen(ctx) })
				synctest.Wait()
				began := time.Now()
				if err := s.tells(t.Context(), "Press it", false); err != nil {
					t.Fatal(err)
				}
				if took := time.Since(began); took < app.Takes || len(s.jobs) != c.left {
					t.Errorf("Say returned after %s with %d jobs left, in the middle of it", took, len(s.jobs))
				}
				quit()
				listening()
				b.runs["run1"].quits()
			})
		})
	}
}

// What a stream brought is given up with it, and whoever waits for that goes on at
// once, not at the next thing that happens.
func TestWhatAStreamBroughtEndsWithIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		on := pretend.New(board("Board", "one"))
		b := newBrain(func(r *run) {
			if r.id == "run1" {
				time.Sleep(200 * time.Millisecond)
				r.does(`press "one"`)
			}
		})
		b.lag["Press it"] = 500 * time.Millisecond
		s := New(b, mac, on, &person{}, nil, &minds{})
		s.Allow(true)
		ctx, quit := context.WithCancel(t.Context())
		listening := later(0, func() { _ = s.Listen(ctx) })
		wait := later(100*time.Millisecond, func() { // which holds the step up for a while
			b.mu.Lock()
			b.trip = 5 * time.Second
			b.mu.Unlock()
			if err := s.tells(t.Context(), "Coder, what is the time?", false); err != nil {
				t.Error(err)
			}
		})
		ends := later(time.Second, quit)
		began := time.Now()
		if err := s.tells(t.Context(), "Press it", false); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(began); took < time.Second || took > 2*time.Second {
			t.Errorf("Say returned after %s, want as the stream that brought the step ended", took)
		}
		ends()
		listening()
		wait()
		equal(t, "pressed", pressed(on), nil)
	})
}

// browser is an app that goes to addresses.
func browser() *pretend.Program {
	at := "https://openarity.dev/"
	p := &pretend.Program{App: act.App{Name: "Safari", Kind: act.Browser}, Takes: 80 * time.Millisecond, Go: func(address string) { at = address }}
	p.Page = func() act.Page { return act.Page{Address: at, Loaded: true, Words: "A page"} }
	p.Draw = func() []screen.Item {
		return []screen.Item{
			{Kind: screen.Window, Name: "A page", Parent: -1, Enabled: true, W: 900, H: 600},
			{Kind: screen.Page, Name: at, Enabled: true, W: 900, H: 500},
		}
	}
	return p
}

// A run that was handed the work was never shown a window. It goes by what the
// person said, as any other.
func TestARunThatWasHandedTheWork(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail, app, sam := inbox(), browser(), &person{}
		b := newBrain(func(r *run) {
			if r.id == "run1" {
				r.b.mu.Lock()
				r.b.begins(r.ctx, "handed", message{"", "go on with this"})
				r.b.mu.Unlock()
				time.Sleep(time.Second)
				return
			}
			r.does(`press 1`)
			if got := r.told(t); !strings.Contains(got.Problem, "there is no item 1 on the list") {
				t.Errorf("the agent is told %+v, want that it was shown no list", got)
			}
			r.does(`press 1`, `web "https://linear.app"`, `press 1`)
			if got := r.told(t); len(got.Done) != 2 || !strings.Contains(got.Problem, "there is no item 1 on the list") || !strings.Contains(*got.Screen, "App: Safari") {
				t.Errorf("then it is told %+v, want a mail opened, then the page, by a list of its own", got)
			}
		})
		s := New(b, mac, pretend.New(&mail.Program, app), sam, nil, &minds{})
		s.Allow(true)
		if err := s.tells(t.Context(), "Go to linear.app", true); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Second)
		equal(t, "asked", sam.asked, nil) // they named it themselves
	})
}

// What the person says to an agent at work is as much theirs as what it began with,
// and so it is for the run that this computer begins.
func TestLaterWordsAreTheirsAsWell(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail, app, sam := inbox(), browser(), &person{}
		b := newBrain(func(r *run) {
			if r.id == "run1" {
				r.awaits()
				r.does(`web "https://linear.app"`, `press "No such thing"`)
				return
			}
			r.told(t)
			r.does(`web "https://linear.app"`)
			r.told(t)
		})
		b.to = func(w agents.Words) []agents.Taken {
			if w.Text == notDone {
				return []agents.Taken{{Agent: "Max", RunID: "run2"}}
			}
			return []agents.Taken{{Agent: "Max", RunID: "run1", Steered: len(b.runs) > 0}}
		}
		s := New(b, mac, pretend.New(&mail.Program, app), sam, nil, &minds{})
		s.Allow(true)
		wait := later(time.Second, func() {
			if err := s.tells(t.Context(), "and then go to linear.app", false); err != nil {
				t.Error(err)
			}
		})
		if err := s.tells(t.Context(), "Read my Mail", true); err != nil {
			t.Fatal(err)
		}
		wait()
		equal(t, "asked", sam.asked, nil)
		if len(b.said) != 3 {
			t.Errorf("said %+v, want both and one of this computer", b.said)
		}
	})
}

// What was not done may be told to a run at work: it was not the one, and stops
// for it all the same, until it has looked.
func TestARunAtWorkIsToldWhatAnotherDidNotDo(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		app := board("Board", "one", "two")
		on := pretend.New(app)
		b := newBrain(func(r *run) {
			if r.id == "run1" {
				r.does(`press "one"`, `press "No such thing"`)
				return
			}
			r.awaits()
			r.does(`press "two"`)
			if got := r.told(t); !strings.Contains(got.Problem, "“No such thing” is not on the screen") || len(got.Done) != 1 {
				t.Errorf("the agent is told %+v, want what the other did, and did not", got)
			}
		})
		b.to = func(w agents.Words) []agents.Taken {
			return []agents.Taken{{Agent: "Max", RunID: map[string]string{"first": "run1", "second": "run2", notDone: "run2"}[w.Text], Steered: w.Text == notDone}}
		}
		s := New(b, mac, on, &person{}, nil, &minds{})
		s.Allow(true)
		wait := later(time.Second, func() {
			if err := s.tells(t.Context(), "second", false); err != nil {
				t.Error(err)
			}
		})
		if err := s.tells(t.Context(), "first", true); err != nil {
			t.Fatal(err)
		}
		wait()
		equal(t, "pressed", pressed(on), []string{"one"})
	})
}

// An answer to a look may be lost. What it told is told with the next one, and the
// numbers of the window it showed are of nothing.
func TestALostAnswerIsToldWithTheNext(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s, b, _, on := atWork(t, &person{}, func(r *run) {
			r.does(`press 2`)
			if _, err := r.sees(); !errors.Is(err, errSilent) {
				t.Errorf("the look ends with %v, want that nothing came", err)
			}
			r.does(`press 1`)
			got := r.told(t)
			if !strings.Contains(got.Problem, "there is no item 1 on the list") || len(got.Done) != 1 {
				t.Errorf("the agent is told %+v, want its first step, and that the number is of nothing", got)
			}
			if got := r.told(t); got.Problem != "" || !slices.Equal(got.Done, []string{nothingNew}) {
				t.Errorf("then it is told %+v, want nothing twice", got)
			}
			r.does(`press 1`) // which is of the window it was shown now
			if got := r.told(t); got.Problem != "" || len(got.Done) != 1 {
				t.Errorf("at last it is told %+v, want its step", got)
			}
		})
		b.deafTo = 1
		if err := s.tells(t.Context(), "Open Priya's mail", true); err != nil {
			t.Fatal(err)
		}
		equal(t, "pressed", pressed(on), []string{"Priya Nair, Friday, 10:12", "Dana Kim, Lunch?, 11:10"})
	})
}

// Two things may be said before an agent reads either. It has to have read both.
func TestAllTheySaidIsReadFirst(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		app := board("Board", "one", "two")
		on := pretend.New(app)
		b := newBrain(func(r *run) {
			time.Sleep(3 * time.Second)
			r.b.mu.Lock()
			r.b.put(r.id, stream.MessageConsumed{MessageIDs: []string{r.unread[0].id}})
			r.unread = r.unread[1:]
			r.b.mu.Unlock()
			r.does(`press "one"`)
			r.reads()
			if got := r.told(t); got.Problem != theySpoke {
				t.Errorf("the agent is told %+v, want that they spoke before its step", got)
			}
		})
		b.steers()
		s := New(b, mac, on, &person{}, nil, &minds{})
		s.Allow(true)
		wait := later(time.Second, func() {
			for _, text := range []string{"not the first", "and not the second"} {
				go func() { _ = s.tells(t.Context(), text, false) }()
				time.Sleep(100 * time.Millisecond)
			}
		})
		if err := s.tells(t.Context(), "Press them", true); err != nil {
			t.Fatal(err)
		}
		wait()
		time.Sleep(time.Second)
		equal(t, "pressed", pressed(on), nil)
	})
}

// A run may end before it has read what they said in place of a yes. Its agent's
// next one reads it, and there what was not done.
func TestWordsThatCameTooLateAreEnough(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{answers: []func(context.Context, act.Question) act.Answer{func(context.Context, act.Question) act.Answer {
			time.Sleep(2 * time.Second)
			return act.Answer{Said: "make it Saturday"}
		}}}
		s, b, mail, _ := atWork(t, sam, func(r *run) {
			r.does(answersPriya("Friday works.")...)
			time.Sleep(4 * time.Second)
		})
		b.steers()
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		unsent(t, mail)
		if len(b.said) != 2 || b.said[1].Text != "make it Saturday"+noYes {
			t.Errorf("said %+v, want their words and nothing of this computer", b.said)
		}
	})
}

// What this computer says is no word of theirs, which they would hear was lost. It
// tells them what its agent does not hear.
func TestWhatThisComputerSaysMayBeLost(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{}
		s, b, _, _ := atWork(t, sam, func(r *run) { r.does(`press "No such thing"`) })
		b.lost[notDone] = errors.New("no way through")
		if err := s.tells(t.Context(), "Press it", true); err != nil || len(sam.lost) != 0 {
			t.Errorf("Say gives %v, and they hear that %q was lost", err, sam.lost)
		}
		equal(t, "they are told", sam.untold, []string{"Max: “No such thing” is not on the screen, or not as it was: look again"})
	})
}

// And it stops nobody else: it was no word of theirs, and so no "no". Nor does what
// they decided for another.
func TestALostNoticeStopsNobodyElse(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		on := pretend.New(board("Board", "one", "two"))
		b := newBrain(func(r *run) {
			if r.id == "run1" {
				r.does(`press "No such thing"`)
				return
			}
			time.Sleep(5 * time.Second)
			r.does(`press "two"`)
			if got := r.told(t); got.Problem != "" || len(got.Done) != 1 {
				t.Errorf("the other is told %+v, want its step", got)
			}
		})
		lost := errors.New("no way through")
		b.lost[notDone], b.lost["another's"] = lost, lost
		s := New(b, mac, on, &person{}, nil, &minds{})
		s.Allow(true)
		wait := later(time.Second, func() {
			if err := s.tells(t.Context(), "Coder, press the second", false); err != nil {
				t.Error(err)
			}
		})
		decided := later(2*time.Second, func() {
			if err := s.Decide(t.Context(), "another's", true, ""); !errors.Is(err, lost) {
				t.Error(err)
			}
		})
		if err := s.tells(t.Context(), "Press it", true); err != nil {
			t.Fatal(err)
		}
		wait()
		decided()
		equal(t, "pressed", pressed(on), []string{"two"})
	})
}

// Words in place of a yes that got there are not lost, whatever becomes of the
// stream that brings what comes of them.
func TestWordsThatGotThereAreNotLost(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam, broken := &person{answers: []func(context.Context, act.Question) act.Answer{says("make it Saturday")}}, errors.New("the line is dead")
		s, b, mail, _ := atWork(t, sam, func(r *run) {
			if r.id == "run2" {
				r.b.mu.Lock()
				r.b.gone = broken
				r.b.mu.Unlock()
				return
			}
			r.does(answersPriya("Friday works.")...)
		})
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); !errors.Is(err, broken) || len(sam.lost) != 0 || len(b.said) != 2 {
			t.Errorf("Say gives %v, and they hear that %q was lost; want that the line is dead, and nothing lost", err, sam.lost)
		}
		unsent(t, mail)
	})
}

// With no leave any more there is nothing to go on with, whatever went wrong. The
// person hears of it.
func TestNothingIsSaidWithNoLeave(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{}
		s, b, _, _ := atWork(t, sam, func(r *run) {
			r.does(`press "No such thing"`)
			time.Sleep(10 * time.Second)
		})
		wait := later(5*time.Second, func() { s.Allow(false) })
		if err := s.tells(t.Context(), "Press it", true); err != nil {
			t.Fatal(err)
		}
		wait()
		if len(b.said) != 1 {
			t.Errorf("said %+v, want nothing more", b.said)
		}
		equal(t, "they are told", sam.untold, []string{"Max: “No such thing” is not on the screen, or not as it was: look again"})
	})
}

// An agent may write more in one answer than a look can tell of. The last of it is
// told, each line as far as the brain takes it.
func TestALookTellsNoMoreThanTheBrainTakes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b := newBrain(func(r *run) { r.awaits() })
		s := New(b, mac, pretend.New(board("Board", "one")), &person{}, nil, &minds{})
		s.Allow(true)
		b.mu.Lock()
		b.begins(t.Context(), "run1", message{"m0", "go"})
		b.looks["look"] = &waited{run: "run1", at: time.Now()}
		b.mu.Unlock()
		j := s.begin("run1", "Max", words{failed: strings.Repeat("ß\x00", 3000)})
		for i := range 250 {
			j.done = append(j.done, fmt.Sprint(i, strings.Repeat("ß", 2000)))
		}
		j.look(t.Context(), agents.Asked{Look: "look"})
		got := b.looks["look"].answer
		if got == nil || len(got.Done) != 200 || !strings.HasPrefix(got.Done[199], "249ß") || got.Problem == "" {
			t.Fatalf("the brain took %+v, want the last 200 lines", got)
		}
		b.runs["run1"].quits()
	})
}
