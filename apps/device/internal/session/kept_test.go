package session

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
)

// Nobody is there to say yes. The agent hears that soon, and that it waits for them; one that tries again hears it
// at once. Once they said yes it is told to go on, and does that step with no other question. The yes is for that
// step alone, and for once.
func TestAYesThatComesLater(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{away: true, keeps: true, answers: []func(context.Context, act.Question) act.Answer{never}}
		began := time.Now()
		s, b, mail, _ := atWork(t, sam, func(r *run) {
			switch r.id {
			case "run1":
				r.does(answersPriya("Friday works.")...)
				if got := r.told(t); got.Problem != awaits || time.Since(began) > time.Minute {
					t.Errorf("after %s the agent is told %+v", time.Since(began), got)
				}
				again := time.Now()
				r.does(`press "Send"`)
				if got := r.told(t); got.Problem != awaits || time.Since(again) > 2*time.Second {
					t.Errorf("trying again it is told %+v after %s", got, time.Since(again))
				}
			case "run2":
				r.does(`press "Send"`)
				if got := r.told(t); got.Problem != "" {
					t.Errorf("they said yes, and it is told %+v", got)
				}
			}
		})
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		unsent(t, mail)
		if len(sam.kept) != 1 || len(sam.asked) != 1 || len(b.said) != 1 {
			t.Fatalf("%d are kept, they were asked %q, and the brain got %+v", len(sam.kept), sam.asked, b.said)
		}

		time.Sleep(3 * time.Hour)
		sam.mu.Lock()
		sam.away = false
		sam.answers = []func(context.Context, act.Question) act.Answer{func(_ context.Context, q act.Question) act.Answer {
			if ago := time.Since(q.Asked); ago < 3*time.Hour || ago > 3*time.Hour+time.Minute {
				t.Errorf("it was asked %s ago", ago)
			}
			return act.Answer{Yes: true, Of: q}
		}}
		sam.mu.Unlock()
		if a, err := sam.kept[0].Ask(t.Context()); err != nil || !a.Yes {
			t.Fatalf("asked again it is %+v, %v", a, err)
		}
		if err := s.GoesOn(t.Context(), sam.kept[0]); err != nil {
			t.Fatal(err)
		}
		if len(mail.Sent) != 1 || mail.Sent[0].Text != "Friday works." || len(sam.asked) != 2 {
			t.Errorf("sent %+v, and they were asked %q", mail.Sent, sam.asked)
		}
		if w := b.said[1]; w.Text != goOn || !w.Notice || w.BotID == "" || w.Computer == nil {
			t.Errorf("its agent was told %+v", w)
		}
	})
}

// What goes by a yes is that alone, of that agent, once, and not for long.
func TestWhatAYesIsGoodFor(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var asked []act.Question
		note := func(_ context.Context, q act.Question) act.Answer { asked = append(asked, q); return act.Answer{Of: q} }
		p := &person{answers: slices.Repeat([]func(context.Context, act.Question) act.Answer{note}, 2)}
		s := New(newBrain(func(r *run) { r.does(`press "Delete one"`, `press "Delete two"`); _, _ = r.sees() }), mac, pretend.New(board("Board", "Delete one", "Delete two")), p, nil, nil)
		s.Allow(true)
		_ = s.Say(t.Context(), "Delete both")
		_ = s.Say(t.Context(), "Delete both")
		if len(asked) != 2 {
			t.Fatalf("they were asked %+v", asked)
		}
		one := asked[0]
		two := one
		two.Text, two.Yes = "Press “Delete two”?", "Delete two"
		gives := func() { s.mu.Lock(); s.given["max"] = given{&one, s.wall().Add(goodFor)}; s.mu.Unlock() }
		gives()
		if s.goesBy("kim", one) || s.goesBy("max", act.Question{Text: one.Text}) {
			t.Error("another agent goes by it, or another question")
		}
		if !s.goesBy("max", one) || s.goesBy("max", one) {
			t.Error("it is good for once")
		}
		gives()
		time.Sleep(goodFor + time.Second)
		if s.goesBy("max", one) {
			t.Error("it is good for ever")
		}
		gives()
		s.keeps["max"] = &one
		_ = s.Stop(t.Context())
		if s.goesBy("max", one) || s.waitsFor("max", one) {
			t.Error("they stopped everything, and it goes on")
		}
	})
}

// A run that began by itself is no answer to words of theirs, so its bot is known by the name of its agent. Where
// it is not, nobody could tell it to go on, and it hears that nobody answered. As it goes on the server is told where
// they asked nobody for that work: their yes is for one step, and the rest is asked as before.
func TestWhoIsToldToGoOn(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		bots    map[string]string
		unasked bool
	}{
		"it is known":                  {map[string]string{"Max": "bot of Max"}, true},
		"it is not":                    {nil, true},
		"it was handed what is theirs": {map[string]string{"Max": "bot of Max"}, false},
	} {
		synctest.Test(t, func(t *testing.T) {
			p := &person{away: true, keeps: true, answers: []func(context.Context, act.Question) act.Answer{never}}
			tells := make(chan string, 1)
			b := newBrain(func(r *run) {
				if r.id == "clock" {
					r.does(`press "Delete"`)
					tells <- r.told(t).Problem
				}
			})
			b.names, b.unasked = map[string]string{"clock": "Max"}, map[string]bool{"clock": c.unasked}
			s := New(b, mac, pretend.New(board("Board", "Delete")), p, nil, nil)
			s.Allow(true)
			s.Bots(c.bots)
			ctx, stop := context.WithCancel(t.Context())
			over := make(chan struct{})
			go func() { defer close(over); _ = s.Listen(ctx) }()
			time.Sleep(time.Second)
			clocked(ctx, b, "clock")
			time.Sleep(2 * time.Minute)
			told := <-tells
			if (told == awaits) != (c.bots != nil) || (told == noAnswer) != (c.bots == nil) || len(p.kept) != len(c.bots) {
				t.Errorf("%s: it is told %q, and %d are kept", name, told, len(p.kept))
			}
			if len(p.kept) == 1 {
				if err := s.GoesOn(ctx, p.kept[0]); err != nil {
					t.Fatal(err)
				}
				if w := b.said[len(b.said)-1]; w.Text != goOn || w.BotID != "bot of Max" || w.Unasked != c.unasked {
					t.Errorf("%s: to go on the server is told %+v", name, w)
				}
			}
			stop()
			<-over
		})
	}
}

// It ends without a look, and never heard that it waits. That is no reason to begin it again: they are not there.
func TestOneThatEndedIsNotBegunForIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{away: true, keeps: true, answers: []func(context.Context, act.Question) act.Answer{never}}
		s, b, mail, _ := atWork(t, sam, func(r *run) { r.does(answersPriya("Friday works.")...) })
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		unsent(t, mail)
		if len(sam.kept) != 1 || len(b.said) != 1 || len(sam.untold) != 0 {
			t.Errorf("%d are kept, the brain got %+v, and they are told %q", len(sam.kept), b.said, sam.untold)
		}
	})
}

// One that tries again once they are there asks them: it is not told to wait for somebody who sits at it.
func TestOnceTheyAreThereItAsks(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		says := func(_ context.Context, q act.Question) act.Answer { return act.Answer{Yes: true, Of: q} }
		sam := &person{away: true, keeps: true, answers: []func(context.Context, act.Question) act.Answer{never, says}}
		s, _, mail, _ := atWork(t, sam, func(r *run) {
			r.does(answersPriya("Friday works.")...)
			if got := r.told(t); got.Problem != awaits {
				t.Errorf("the agent is told %+v", got)
			}
			sam.mu.Lock()
			sam.away = false
			sam.mu.Unlock()
			r.does(`press "Send"`)
			if got := r.told(t); got.Problem != "" {
				t.Errorf("they are there, and it is told %+v", got)
			}
		})
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		if len(mail.Sent) != 1 || len(sam.asked) != 2 {
			t.Errorf("sent %+v, and they were asked %q", mail.Sent, sam.asked)
		}
	})
}
