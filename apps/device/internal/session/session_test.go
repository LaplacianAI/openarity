package session

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
)

func inbox() *pretend.Mail {
	return pretend.NewMail(
		pretend.Letter{From: "Dana Kim", Subject: "Lunch?", At: "11:10", Text: "Are you free at one?"},
		pretend.Letter{From: "Priya Nair", Subject: "Friday", At: "10:12", Text: "Does Friday still work for you?"},
	)
}

// answersPriya is a whole job, written in one go.
func answersPriya(text string) []string {
	return []string{`press 2`, `press "Reply"`, `type "Message" "` + text + `"`, `press "Send"`}
}

// A person says what they want. It goes out with the window in front of them, the
// agent's steps are done as they come, the mail goes out after a yes, and the
// agent is shown what came of it before it says so.
func TestAMailIsAnsweredWithAnAgent(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail, sam := inbox(), &person{}
		b := newBrain(func(r *run) {
			r.writes("On it.")
			r.does(answersPriya("Friday works for me.")...)
			got, err := r.sees()
			if err != nil {
				t.Errorf("the agent looks: %v", err)
				return
			}
			equal(t, "the agent is told", got.Done, []string{
				"Pressed “Priya Nair, Friday, 10:12”", "Pressed “Reply”", "Typed “Friday works for me.”",
				"Pressed “Send”: “Friday works for me.” has gone out to Priya Nair",
			})
			if got.Problem != "" || got.Screen == nil || !strings.Contains(*got.Screen, "Message sent") {
				t.Errorf("it is shown %+v, want the window after the mail went out", got)
			}
			r.writes("Priya has your reply.")
		})
		s := New(b, mac, pretend.New(&mail.Program), sam, nil, &minds{})
		s.Allow(true)
		if err := s.tells(t.Context(), "Tell Priya Friday works for me", true); err != nil {
			t.Fatal(err)
		}

		if w := b.said[0]; w.Text != "Tell Priya Friday works for me" || w.Computer == nil || !strings.Contains(w.Computer.Screen, `2 row "Priya Nair, Friday, 10:12"`) {
			t.Errorf("the brain gets %+v with %+v, want the words with the window", w, w.Computer)
		}
		if want := []pretend.Reply{{To: "Priya Nair", Text: "Friday works for me."}}; !slices.Equal(mail.Sent, want) {
			t.Errorf("sent %+v, want %+v", mail.Sent, want)
		}
		equal(t, "asked", sam.asked, []string{"“Friday works for me.” Send it to Priya Nair?"})
		equal(t, "the person hears", sam.heard, []string{"On it.", "Priya has your reply.", "run1 succeeded"})
		if len(s.jobs) != 0 {
			t.Errorf("%d jobs are left over", len(s.jobs))
		}
	})
}

// atWork is a session with a mail app, and an agent that works as the test says.
func atWork(t *testing.T, sam *person, works func(r *run)) (*Session, *brain, *pretend.Mail, *pretend.Computer) {
	t.Helper()
	mail, b := inbox(), newBrain(works)
	on := pretend.New(&mail.Program)
	s := New(b, mac, on, sam, nil, &minds{})
	s.Allow(true)
	return s, b, mail, on
}

func (r *run) told(t *testing.T) agents.Answer {
	t.Helper()
	got, err := r.sees()
	if err != nil {
		t.Errorf("%s looks: %v", r.id, err)
	}
	return got
}

func unsent(t *testing.T, mail *pretend.Mail) {
	t.Helper()
	if len(mail.Sent) != 0 {
		t.Errorf("sent %+v, want nothing", mail.Sent)
	}
}

// What an agent wrote after a step counts on it. Where one goes wrong nothing
// more is done, and the agent hears which it was, what came before it, and how
// the window looks, and goes on from there.
func TestNothingIsDoneAfterAStepThatWentWrong(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{}
		s, _, mail, on := atWork(t, sam, func(r *run) {
			r.does(`press 2`, `press "Reply"`, `press "Send"`, `press "Discard"`)
			got := r.told(t)
			equal(t, "done", got.Done, []string{"Pressed “Priya Nair, Friday, 10:12”", "Pressed “Reply”"})
			if got.Problem != "“Send” is greyed out" || got.Screen == nil {
				t.Errorf("the agent is told %+v, want that Send is greyed out, and the window", got)
			}
			r.does(`type "Message" "Friday works."`, `press "Send"`)
			if got = r.told(t); got.Problem != "" || len(got.Done) != 2 {
				t.Errorf("then it is told %+v, want its two steps and no problem", got)
			}
		})
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		if len(mail.Sent) != 1 || slices.ContainsFunc(on.Did(), func(d string) bool { return strings.Contains(d, "Discard") }) {
			t.Errorf("sent %+v, did %q: want one mail, and nothing discarded", mail.Sent, on.Did())
		}
	})
}

// "No, make it Saturday" is no yes. It goes to the agent as what the person says
// next, and what the agent wrote before it read that is not done.
func TestAnotherWishAtTheQuestionGoesToTheAgent(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{answers: []func(context.Context, act.Question) act.Answer{says("No, make it Saturday")}}
		s, b, mail, on := atWork(t, sam, func(r *run) {
			r.does(append(answersPriya("Friday works."), `press "Archive"`)...)
			got := r.told(t)
			if got.Problem != saidElse || len(got.Done) != 3 {
				t.Errorf("the agent is told %+v, want its three steps and that they said something else", got)
			}
			equal(t, "it reads", r.reads(), []string{"No, make it Saturday" + noYes})
			r.does(`type "Message" "Saturday works."`, `press "Send"`)
			if got := r.told(t); got.Problem != "" {
				t.Errorf("then it is told %+v, want no problem", got)
			}
		})
		b.to = func(agents.Words) []agents.Taken {
			return []agents.Taken{{Agent: "Max", RunID: "run1", Steered: len(b.runs) > 0}}
		}
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		if want := []pretend.Reply{{To: "Priya Nair", Text: "Saturday works."}}; !slices.Equal(mail.Sent, want) {
			t.Errorf("sent %+v, want %+v", mail.Sent, want)
		}
		if len(b.said) != 2 || b.said[1].Key == b.said[0].Key || b.said[1].Computer == nil || b.said[1].Computer.Screen != "" {
			t.Errorf("the brain got %+v, want both things said, each under its own key", b.said)
		}
		if slices.ContainsFunc(on.Did(), func(d string) bool { return strings.Contains(d, "Archive") }) {
			t.Errorf("did %q: what was written before the agent read their wish was done", on.Did())
		}
	})
}

// An agent that reads what they said in place of a yes knows from it what was not
// done. It need not look before its next steps.
func TestStepsGoOnOnceTheAgentHasReadTheirWords(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{answers: []func(context.Context, act.Question) act.Answer{says("make it Saturday")}}
		s, b, mail, _ := atWork(t, sam, func(r *run) {
			r.does(answersPriya("Friday works.")...)
			r.awaits()
			r.does(`type "Message" "Saturday works."`, `press "Send"`)
		})
		b.to = func(agents.Words) []agents.Taken {
			return []agents.Taken{{Agent: "Max", RunID: "run1", Steered: len(b.runs) > 0}}
		}
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		if want := []pretend.Reply{{To: "Priya Nair", Text: "Saturday works."}}; !slices.Equal(mail.Sent, want) {
			t.Errorf("sent %+v, want %+v", mail.Sent, want)
		}
		if len(b.said) != 2 {
			t.Errorf("the brain got %+v, want nothing said by this computer", b.said)
		}
	})
}

// A question waits for the person a little less long than their agent does. Then
// it is taken back, nothing was done, and the agent hears so. Meanwhile it is told
// that they are asked, or it would take the computer for asleep.
func TestAQuestionNobodyAnswersIsTakenBack(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{answers: []func(context.Context, act.Question) act.Answer{never}}
		s, b, mail, _ := atWork(t, sam, func(r *run) {
			r.does(answersPriya("Friday works.")...)
			if got := r.told(t); got.Problem != noAnswer || len(got.Done) != 3 {
				t.Errorf("the agent is told %+v, want its three steps and that they did not answer", got)
			}
		})
		began := time.Now()
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		unsent(t, mail)
		if took := time.Since(began); took < answerMost || took > 5*time.Minute {
			t.Errorf("the question stood for %s, want nearly 5 minutes", took)
		}
		if len(b.beats) == 0 || b.beats[0] != "asking" {
			t.Errorf("the agent was told %q while it waited, want that they are asked", b.beats)
		}
	})
}

// An agent may end without a look, and promise what was not done. This computer
// tells it, where the person reads it too, and does nothing more before it has
// looked. What the window said is in the look alone: in the chat it would stand as
// said by the person. One that does it again is not told again, but they are.
func TestAnAgentThatLooksNoMoreIsTold(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		steps  []string
		answer func(context.Context, act.Question) act.Answer
		why    string
		done   int
	}{
		"a step went wrong":     {steps: []string{`press 2`, `press "Reply"`, `press "Send"`}, why: "“Send” is greyed out", done: 2},
		"it wrote no step":      {steps: []string{`have a nice day`}, why: "“have a nice day” is no step."},
		"it looks with a step":  {steps: []string{`look`}, why: "“look” is no step."},
		"nobody answered":       {steps: answersPriya("Friday works."), answer: never, why: noAnswer, done: 3},
		"they said no":          {steps: answersPriya("Friday works."), answer: after(0, act.Answer{}), why: saidNo, done: 3},
		"everything worked out": {steps: answersPriya("Friday works.")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				sam := &person{}
				if c.answer != nil {
					sam.answers = append(sam.answers, c.answer)
				}
				s, b, _, on := atWork(t, sam, func(r *run) {
					switch r.id {
					case "run1":
						r.does(c.steps...)
					case "run2":
						r.does(`press "Archive"`) // it has not looked
						if got := r.told(t); got.Problem != c.why || len(got.Done) != c.done {
							t.Errorf("the agent is told %+v, want %q and what it did before", got, c.why)
						}
						r.does(`press "No such thing"`)
					}
				})
				if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
					t.Fatal(err)
				}
				switch {
				case c.why == "" && len(b.said) != 1:
					t.Errorf("the brain got %+v, want nothing said by this computer", b.said)
				case c.why != "" && (len(b.said) != 2 || b.said[1].Text != notDone || b.said[1].Computer == nil):
					t.Errorf("the brain got %+v, want one thing said by this computer, with leave to use it", b.said)
				}
				again := map[bool][]string{true: {"Max: “No such thing” is not on the screen, or not as it was: look again"}}
				equal(t, "they are told", sam.untold, again[c.why != ""])
				if slices.ContainsFunc(on.Did(), func(d string) bool { return strings.Contains(d, "Archive") }) {
					t.Errorf("did %q, which was written before the agent looked", on.Did())
				}
			})
		})
	}
}

// Each step is told of as it begins, with whose it is and where, then as it is done, with
// how long that took, and then that it is over. What they took to answer is no part of it.
func TestEachStepIsToldOfAsItGoes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{answers: []func(context.Context, act.Question) act.Answer{func(_ context.Context, q act.Question) act.Answer {
			time.Sleep(time.Minute)
			return act.Answer{Yes: true, Of: q}
		}}}
		s, _, _, _ := atWork(t, sam, func(r *run) {
			r.does(append(answersPriya("Friday works."), `press "Nothing"`)...)
			_ = r.told(t)
		})
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, step := range sam.steps {
			if step.What != "" && (step.Agent != "Max" || step.App != "Mail") {
				t.Errorf("%q is by %q in %q", step.What, step.Agent, step.App)
			}
			if step.Took > 5*time.Second {
				t.Errorf("%q took %s", step.What, step.Took)
			}
			got = append(got, step.What)
		}
		equal(t, "they see", got, []string{
			"Presses “Priya Nair, Friday, 10:12”", "Pressed “Priya Nair, Friday, 10:12”", "",
			"Presses “Reply”", "Pressed “Reply”", "",
			"Writes “Friday works.”", "Typed “Friday works.”", "",
			"Presses “Send”", "Pressed “Send”: “Friday works.” has gone out to Priya Nair", "",
			"Presses “Nothing”", "",
		})
	})
}

// What reached nobody can be said again as it was, and is the same words to the brain:
// it may have got there, and only the answer was lost. It is about the app they said it
// in, wherever they are by then.
func TestWhatReachedNobodyIsSaidAgainAsItWas(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail, notes, b := inbox(), &pretend.Program{App: act.App{Name: "Notes"}}, newBrain(func(r *run) {
			r.does(append([]string{`press "Priya Nair"`}, answersPriya("Friday works.")[1:]...)...)
		})
		on := pretend.New(&mail.Program, notes)
		s := New(b, mac, on, &person{}, nil, &minds{})
		s.Allow(true)
		b.lost["Tell Priya Friday works"] = errors.New("no way through")
		err := s.Say(t.Context(), "Tell Priya Friday works")
		unsaid := new(UnsaidError)
		if !errors.As(err, &unsaid) || unsaid.Text != "Tell Priya Friday works" || unsaid.Error() != "no way through" {
			t.Fatalf("it is told %v", err)
		}
		unsent(t, mail)
		b.mu.Lock()
		delete(b.lost, "Tell Priya Friday works")
		b.mu.Unlock()
		on.Switch(notes)
		if err := s.Again(t.Context(), unsaid); err != nil {
			t.Fatal(err)
		}
		if len(mail.Sent) != 1 {
			t.Errorf("sent %+v", mail.Sent)
		}
		if len(b.said) != 1 || b.said[0].Key != unsaid.key {
			t.Errorf("%+v was said, want it once and under its key", b.said)
		}
	})
}

func TestWhyIsSaidToThemInTheirWords(t *testing.T) {
	t.Parallel()
	for why, want := range map[string]string{
		halted: "You stopped it.", noLeave: "Agents may not use this computer.", asleep + " " + saidNo: "This computer was asleep or offline. You said no.",
		"“Send” is greyed out": "“Send” is greyed out",
	} {
		if got := ForThem(why); got != want {
			t.Errorf("%q is %q to them, want %q", why, got, want)
		}
	}
}

// An agent that looks again and did nothing meanwhile is told so, once the computer waited for
// something new. A look for a picture is of the same window, and waits for nothing.
func TestASecondLookIsToldThatNothingIsNew(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s, _, _, _ := atWork(t, &person{}, func(r *run) {
			for i, want := range [][]string{nil, {nothingNew}} {
				began := time.Now()
				got := r.told(t)
				if !slices.Equal(got.Done, want) || got.Problem != "" || got.Screen == nil {
					t.Errorf("look %d is told %+v, want %q and the window", i+1, got, want)
				}
				if took := time.Since(began); (took > time.Second) != (want != nil) {
					t.Errorf("look %d took %s", i+1, took)
				}
			}
			r.does(`press 2`)
			if got := r.told(t); len(got.Done) != 1 || got.Done[0] == nothingNew {
				t.Errorf("after a step it is told %q", got.Done)
			}
			r.does(`press 2`) // which changes nothing
			began := time.Now()
			if got := r.told(t); len(got.Done) != 1 || got.Done[0] == nothingNew || time.Since(began) > 1500*time.Millisecond {
				t.Errorf("after a step that changed nothing it is told %q in %s", got.Done, time.Since(began))
			}
		})
		if err := s.tells(t.Context(), "Open the second one", true); err != nil {
			t.Fatal(err)
		}
	})
}

// A look that waits for something new waits no longer once they say more: that comes first.
func TestAWaitForSomethingNewEndsAsTheySpeak(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var took time.Duration
		var got agents.Answer
		b := newBrain(func(r *run) {
			r.told(t)
			began := time.Now()
			got = r.told(t)
			took = time.Since(began)
		})
		b.steers()
		s := New(b, mac, pretend.New(board("Board", "one")), &person{}, nil, nil)
		s.Allow(true)
		wait := later(700*time.Millisecond, func() { _ = s.Say(t.Context(), "and the second one") })
		if err := s.Say(t.Context(), "look at this"); err != nil {
			t.Fatal(err)
		}
		wait()
		if took > 1500*time.Millisecond || slices.Contains(got.Done, nothingNew) {
			t.Errorf("after %s the agent is told %+v", took, got)
		}
	})
}
