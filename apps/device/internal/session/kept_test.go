package session

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
)

// Nobody is there to say yes. The agent hears that soon, and that it waits for them; one that tries again hears it
// at once. Once they said yes it is told to go on, and does that step with no other question. The yes is for that
// step alone, and for once.
func TestAYesThatComesLater(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{away: true, answers: []func(context.Context, act.Question) act.Answer{never}}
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
		k := s.Next()
		if k == nil || k.Agent != "Max" || len(sam.asked) != 1 || len(b.said) != 1 {
			t.Fatalf("%+v is kept, they were asked %q, and the brain got %+v", k, sam.asked, b.said)
		}

		time.Sleep(3 * time.Hour)
		sam.mu.Lock()
		sam.away = false
		sam.answers = []func(context.Context, act.Question) act.Answer{func(_ context.Context, q act.Question) act.Answer {
			if ago := time.Since(q.Asked); ago < 3*time.Hour || ago > 3*time.Hour+time.Minute || q.Agent != "Max" {
				t.Errorf("%q asked it %s ago", q.Agent, ago)
			}
			return act.Answer{Yes: true, Of: q}
		}}
		sam.mu.Unlock()
		if a, err := s.AsksAgain(t.Context(), k); err != nil || !a.Yes {
			t.Fatalf("asked again it is %+v, %v", a, err)
		}
		if err := s.GoesOn(t.Context(), k); err != nil {
			t.Fatal(err)
		}
		if s.Next() != nil || s.Keeps(k) || len(s.given) != 0 {
			t.Error("they are asked once more, or it may do it once more")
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
		gives := func() { s.mu.Lock(); s.given["max"] = given{one, s.wall().Add(goodFor)}; s.mu.Unlock() }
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
		s.keeps["max"] = &Kept{bot: "max", at: time.Now(), deed: one}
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
			p := &person{away: true, answers: []func(context.Context, act.Question) act.Answer{never}}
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
			if (told == awaits) != (c.bots != nil) || (told == noAnswer) != (c.bots == nil) || (s.Next() != nil) != (c.bots != nil) {
				t.Errorf("%s: it is told %q, and %+v is kept", name, told, s.Next())
			}
			if k := s.Next(); k != nil {
				if _, err := s.AsksAgain(ctx, k); err != nil {
					t.Fatal(err)
				}
				if err := s.GoesOn(ctx, k); err != nil {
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
		sam := &person{away: true, answers: []func(context.Context, act.Question) act.Answer{never}}
		s, b, mail, _ := atWork(t, sam, func(r *run) { r.does(answersPriya("Friday works.")...) })
		if err := s.tells(t.Context(), "Tell Priya Friday works", true); err != nil {
			t.Fatal(err)
		}
		unsent(t, mail)
		if s.Next() == nil || len(b.said) != 1 || len(sam.untold) != 0 {
			t.Errorf("%+v is kept, the brain got %+v, and they are told %q", s.Next(), b.said, sam.untold)
		}
	})
}

// One that tries again once they are there asks them: it is not told to wait for somebody who sits at it.
func TestOnceTheyAreThereItAsks(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		says := func(_ context.Context, q act.Question) act.Answer { return act.Answer{Yes: true, Of: q} }
		sam := &person{away: true, answers: []func(context.Context, act.Question) act.Answer{never, says}}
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
		if len(mail.Sent) != 1 || len(sam.asked) != 2 || s.Next() != nil { // or it would be sent twice
			t.Errorf("sent %+v, they were asked %q, and %+v is kept", mail.Sent, sam.asked, s.Next())
		}
	})
}

// keptOne is a session with one question kept, of an agent that presses Delete each time it is told something, and
// what it pressed.
func keptOne(t *testing.T, sam *person) (*Session, *brain, *Kept, func() int) {
	t.Helper()
	sam.away, sam.answers = true, []func(context.Context, act.Question) act.Answer{never}
	b, on := newBrain(func(r *run) { r.does(`press "Delete"`); _, _ = r.sees() }), pretend.New(board("Board", "Delete"))
	s := New(b, mac, on, sam, nil, nil)
	s.Allow(true)
	_ = s.Say(t.Context(), "Clear the board")
	k := s.Next()
	if k == nil {
		t.Fatal("nothing is kept")
	}
	sam.mu.Lock()
	sam.away = false
	sam.mu.Unlock()
	return s, b, k, func() int { return len(pressed(on)) }
}

// A yes that does not reach its agent is no lost one: it is told again, for some minutes, and then they are asked
// again. They hear of it once. What ends the work ends that as well.
func TestAYesThatReachesNobody(t *testing.T) {
	t.Parallel()
	lost := errors.New("the server cannot be reached")
	for name, c := range map[string]struct {
		back  time.Duration // when the server is back
		then  func(s *Session, k *Kept)
		did   int
		asked bool // whether they are asked again after an hour
		told  []string
	}{
		"for a moment": {back: time.Minute, did: 1, told: []string{"Max: " + untold}},
		"for long":     {back: 30 * time.Minute, asked: true, told: []string{"Max: " + untold}},
		"and they stop everything": {
			back: time.Minute, then: func(s *Session, _ *Kept) { _ = s.Stop(context.Background()) },
			told: []string{"Max: " + untold},
		},
		"and it asked something else since": {back: time.Minute, then: func(s *Session, k *Kept) {
			s.mu.Lock()
			s.keeps[k.bot] = &Kept{Agent: "Max", bot: k.bot, at: time.Now()}
			s.mu.Unlock()
		}, asked: true, told: []string{"Max: " + untold}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				sam := &person{}
				s, b, k, did := keptOne(t, sam)
				b.mu.Lock()
				b.lost[goOn] = lost
				b.mu.Unlock()
				if a, err := s.AsksAgain(t.Context(), k); err != nil || !a.Yes {
					t.Fatalf("%+v, %v", a, err)
				}
				over := later(0, func() {
					if err := s.GoesOn(t.Context(), k); err != nil {
						t.Error(err)
					}
				})
				time.Sleep(10 * time.Second)
				if s.Next() != nil {
					t.Error("they said yes, and are asked while it is on its way")
				}
				if c.then != nil {
					c.then(s, k)
				}
				time.Sleep(c.back)
				b.mu.Lock()
				delete(b.lost, goOn)
				b.mu.Unlock()
				time.Sleep(time.Hour)
				over()
				if did() != c.did || (s.Next() != nil) != c.asked {
					t.Errorf("it was done %d times, and %+v is asked; want %d, %v", did(), s.Next(), c.did, c.asked)
				}
				synctest.Wait()
				equal(t, "they are told", sam.untold, c.told)
			})
		})
	}
}

// Where its agent has no model any more, say, there is nobody to tell again.
func TestAYesThatNobodyTakes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{}
		s, b, k, did := keptOne(t, sam)
		b.to = func(agents.Words) []agents.Taken {
			return []agents.Taken{{Agent: "Max", Unanswered: "the team has no model set"}}
		}
		_, _ = s.AsksAgain(t.Context(), k)
		if err := s.GoesOn(t.Context(), k); err != nil {
			t.Error(err)
		}
		synctest.Wait()
		if did() != 0 || s.Next() != nil {
			t.Errorf("it was done %d times, and %+v is kept", did(), s.Next())
		}
		synctest.Wait()
		equal(t, "they are told", sam.untold, []string{"Max: " + noTaker})
	})
}

// They may press Yes in the moment that they stop everything, or that a day is over. That is no yes any more.
func TestAYesToWhatIsKeptNoMore(t *testing.T) {
	t.Parallel()
	for name, ends := range map[string]func(s *Session){
		"they stop everything": func(s *Session) { _ = s.Stop(context.Background()) },
		"they quit":            func(s *Session) { _ = s.Quit(context.Background()) },
		"a day is over":        func(*Session) { time.Sleep(keptFor + time.Minute) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				sam := &person{}
				s, b, k, did := keptOne(t, sam)
				sam.answers = []func(context.Context, act.Question) act.Answer{func(_ context.Context, q act.Question) act.Answer {
					ends(s)
					return act.Answer{Yes: true, Of: q}
				}}
				if a, err := s.AsksAgain(t.Context(), k); err != nil || a.Yes {
					t.Errorf("%+v, %v; want no yes", a, err)
				}
				if err := s.GoesOn(t.Context(), k); err != nil || did() != 0 || len(b.said) != 1 || s.Keeps(k) {
					t.Errorf("%v: it was done %d times, and the brain got %+v", err, did(), b.said)
				}
			})
		})
	}
}

// What is too old is not asked any more, and neither is what its agent asked before the newest. They hear of both.
func TestWhatIsNotAskedAnyMore(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{}
		s, _, _, _ := keptOne(t, sam)
		j := &job{s: s, agent: "Max"}
		if err := j.keeps("bot of Max", &Kept{app: "Notes"}); !errors.Is(err, act.Held(awaits)) {
			t.Fatal(err)
		}
		_ = j.keeps("bot of Max", &Kept{app: "Notes"}) // the same, which is no news
		synctest.Wait()
		equal(t, "they are told", sam.untold, []string{"Max: " + noAnswer})
		if k := s.Next(); k == nil || k.app != "Notes" {
			t.Errorf("%+v is asked, want the newest", k)
		}
		time.Sleep(keptFor + time.Second)
		s.keeps["bot of Max"].sending = true // its agent is being told of a yes, and what comes of that is known soon
		if _ = s.Next(); s.keeps["bot of Max"] == nil {
			t.Error("it is over in the middle of that")
		}
		s.keeps["bot of Max"].sending = false
		if k := s.Next(); k != nil {
			t.Errorf("%+v is asked after a day", k)
		}
		synctest.Wait()
		equal(t, "they are told", sam.untold, []string{"Max: " + noAnswer, "Max: " + noAnswer})
		j.ended = true // they stopped it as its time was over
		if err := j.keeps("bot of Max", &Kept{app: "Notes"}); !errors.Is(err, act.Held(noAnswer)) || s.Next() != nil {
			t.Errorf("%v, and %+v is kept of a job that was stopped", err, s.Next())
		}
	})
}

// A yes to use an app is kept as such, so its agent is not told that it is for one step.
func TestAnAppThatTheyAllowLater(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b := newBrain(func(*run) {})
		s := New(b, mac, pretend.New(board("Board", "one")), &person{}, nil, nil)
		j := &job{s: s, agent: "Max"}
		_ = j.keeps("bot of Max", &Kept{app: "Notes", ask: func(context.Context, *Kept) (act.Answer, error) { return act.Answer{Yes: true}, nil }})
		k := s.Next()
		_, _ = s.AsksAgain(t.Context(), k)
		if err := s.GoesOn(t.Context(), k); err != nil {
			t.Fatal(err)
		}
		if len(b.said) != 1 || b.said[0].Text != goOnIn || len(s.given) != 0 || s.Keeps(k) {
			t.Errorf("its agent is told %+v, goes by %v, and it is kept: %v", b.said, s.given, s.Keeps(k))
		}
		s.Allow(true)
		b.works = func(r *run) { r.does(`press "one"`); _, _ = r.sees() }
		for app, kept := range map[string]bool{"Board": false, "Notes": true} { // they are asked for the board as it is used
			s.mu.Lock()
			s.keeps["bot of Max"] = &Kept{bot: "bot of Max", at: s.wall(), app: app}
			s.mu.Unlock()
			if _ = s.Say(t.Context(), "Press one"); (s.Next() != nil) != kept {
				t.Errorf("they let agents use the board, and %+v is kept", s.Next())
			}
		}
	})
}

// They answer its agent as it asks the same once more. What was kept is settled by that, and so is a yes that it has
// yet to go by. What they were asked besides is not.
func TestAnAnswerSettlesWhatIsKept(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sam := &person{}
		s, b, k, did := keptOne(t, sam)
		b.names = map[string]string{}
		s.mu.Lock()
		s.given[k.bot] = given{k.deed, s.wall().Add(-time.Second)} // too old to go by
		s.mu.Unlock()
		if _ = s.Say(t.Context(), "Clear the board"); did() != 1 || s.Next() != nil || len(s.given) != 0 {
			t.Errorf("it was done %d times, %+v is kept, and it may go by %v", did(), s.Next(), s.given)
		}
		s.mu.Lock()
		s.keeps[k.bot], s.given[k.bot] = k, given{k.deed, s.wall().Add(goodFor)}
		s.mu.Unlock()
		s.settled(k.bot, Kept{app: "Notes"})
		if !s.Keeps(k) || len(s.given) != 1 {
			t.Error("an answer to something else settles it")
		}
		s.settled(k.bot, Kept{deed: k.deed})
		if s.Keeps(k) || len(s.given) != 0 {
			t.Error("the same was answered, and it is kept, or may be done once more")
		}
	})
}

// What ends it may come while their yes is on its way, and that gets lost. Then it is not told again either.
func TestAYesThatIsOnItsWayAsItEnds(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		ends func(s *Session, k *Kept)
		next bool // whether they are asked something after that
	}{
		"they stop everything": {ends: func(s *Session, _ *Kept) { _ = s.Stop(context.Background()) }},
		"its agent asks something else": {func(s *Session, k *Kept) {
			_ = (&job{s: s, agent: "Max"}).keeps(k.bot, &Kept{app: "Notes"})
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				s, b, k, did := keptOne(t, &person{})
				b.mu.Lock()
				b.lost[goOn], b.late[goOn] = errors.New("the server cannot be reached"), 5*time.Second
				b.mu.Unlock()
				_, _ = s.AsksAgain(t.Context(), k)
				over := later(0, func() { _ = s.GoesOn(t.Context(), k) })
				time.Sleep(2 * time.Second)
				c.ends(s, k)
				time.Sleep(10 * time.Second)
				b.mu.Lock()
				delete(b.lost, goOn)
				b.mu.Unlock()
				time.Sleep(5 * time.Minute)
				over()
				if next := s.Next(); did() != 0 || (next != nil) != c.next || next == k || len(s.given) != 0 {
					t.Errorf("it was done %d times, %+v is asked next, and it may go by %v", did(), next, s.given)
				}
			})
		})
	}
}

// Their yes is on its way, or the answer to it got lost, and the step is done meanwhile: they were asked live, or its
// agent did hear of the yes. Then it is told no more, and the step is done once.
func TestAYesIsNeverDoneTwice(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		meanwhile func(t *testing.T, s *Session, k *Kept)
		told      []string
	}{
		"they answered it live": {func(_ *testing.T, s *Session, k *Kept) { s.settled(k.bot, Kept{deed: k.deed}) }, nil},
		"its agent went by it": {func(t *testing.T, s *Session, k *Kept) {
			t.Helper()
			if !s.goesBy(k.bot, k.deed) || s.goesBy(k.bot, k.deed) {
				t.Error("it goes by the yes once")
			}
		}, nil},
		"it went by it after the answer got lost": {func(t *testing.T, s *Session, k *Kept) {
			t.Helper()
			time.Sleep(10 * time.Second)
			if !s.Keeps(k) || !s.goesBy(k.bot, k.deed) {
				t.Error("it heard of the yes, and may not go by it")
			}
		}, []string{"Max: " + untold}},
		"another took its place": {func(_ *testing.T, s *Session, k *Kept) {
			_ = (&job{s: s, agent: "Max"}).keeps(k.bot, &Kept{app: "Notes"})
		}, []string{"Max: " + noTaker}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				sam := &person{}
				s, b, k, did := keptOne(t, sam)
				b.mu.Lock()
				b.lost[goOn], b.late[goOn] = errors.New("the server cannot be reached"), 5*time.Second
				b.mu.Unlock()
				_, _ = s.AsksAgain(t.Context(), k)
				over := later(0, func() { _ = s.GoesOn(t.Context(), k) })
				time.Sleep(2 * time.Second)
				c.meanwhile(t, s, k)
				time.Sleep(10 * time.Second)
				b.mu.Lock()
				delete(b.lost, goOn)
				b.mu.Unlock()
				time.Sleep(time.Hour)
				over()
				if did() != 0 || s.Keeps(k) || len(s.given) != 0 {
					t.Errorf("its agent was told once more and did it %d times, kept %v, and may go by %v", did(), s.Keeps(k), s.given)
				}
				synctest.Wait()
				equal(t, "they are told", sam.untold, c.told)
			})
		})
	}
}

// They say something else as the question is up, as they may have begun to before they saw it. It is no no: they are
// asked again in a while.
func TestSomethingElseIsNoAnswer(t *testing.T) {
	t.Parallel()
	for name, says := range map[string]func(ctx context.Context) act.Answer{
		"to a step":    func(context.Context) act.Answer { return act.Answer{Said: "open the calendar"} },
		"to using one": func(ctx context.Context) act.Answer { Other(ctx); return act.Answer{} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				sam := &person{}
				s, _, k, _ := keptOne(t, sam)
				k.ask = func(ctx context.Context, _ *Kept) (act.Answer, error) { return says(ctx), nil }
				if a, err := s.AsksAgain(t.Context(), k); err != nil || a.Yes || !s.Keeps(k) || s.Next() != nil {
					t.Errorf("%+v, %v: kept %v, and %+v is asked at once", a, err, s.Keeps(k), s.Next())
				}
				if time.Sleep(restsFor); s.Next() != k {
					t.Error("they are not asked again")
				}
				k.ask = func(context.Context, *Kept) (act.Answer, error) { return act.Answer{}, nil }
				if _, _ = s.AsksAgain(t.Context(), k); s.Keeps(k) {
					t.Error("they said no, and it is kept")
				}
				synctest.Wait()
				equal(t, "they are told", sam.untold, nil)
			})
		})
	}
}

// Leave to work in an app is none to see its pictures, and the other way round.
func TestUsingAnAppIsNotSeeingIt(t *testing.T) {
	t.Parallel()
	s := New(newBrain(func(*run) {}), mac, pretend.New(board("Board", "one")), &person{}, nil, nil)
	_ = (&job{s: s, agent: "Max"}).keeps("max", &Kept{app: "Notes", sees: true})
	if s.settled("max", Kept{app: "Notes"}); s.Next() == nil {
		t.Error("they let it use the app, and are not asked any more whether it may see it")
	}
	if s.settled("max", Kept{app: "Notes", sees: true}); s.Next() != nil {
		t.Error("they let it see the app, and are asked once more")
	}
}
