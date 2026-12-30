package session

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
)

// While an agent thinks, a window pops up. It is told at once to look, and of nothing that is there:
// but only if that matters, if it did not do that itself, and not again and again.
func TestAnAgentIsToldWhatIsNew(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		after   time.Duration // since its last step
		matters bool
		takes   time.Duration // for that to be known
		seen    time.Duration // before it is told
		before  func(s *Session)
		told    bool
		asked   int
	}{
		"it matters":                 {after: 3 * time.Second, matters: true, told: true, asked: 1},
		"it does not":                {after: 3 * time.Second, asked: 1},
		"it did that itself":         {after: time.Second, matters: true},
		"it is over by then":         {after: 3 * time.Second, matters: true, takes: 20 * time.Second, asked: 1},
		"it was told a moment ago":   {after: 3 * time.Second, matters: true, before: func(s *Session) { s.stirred = time.Now() }},
		"it did something meanwhile": {after: 3 * time.Second, matters: true, takes: time.Second, seen: 2 * time.Second},
		"nobody asked it for that":   {after: 3 * time.Second, matters: true, before: func(s *Session) { s.jobs["run1"].wish = "" }},
		"nobody knows whose it is":   {after: 3 * time.Second, matters: true, before: func(s *Session) { s.jobs["run1"].bot = "" }},
		"another is asked by nobody": {after: 3 * time.Second, matters: true, before: func(s *Session) { s.jobs["other"] = &job{s: s, run: "other"} }},
		"agents may use nothing":     {after: 3 * time.Second, matters: true, before: func(s *Session) { s.leave = false }},
		"two agents work here":       {after: 3 * time.Second, matters: true, before: func(s *Session) { s.jobs["other"] = &job{s: s, run: "other", bot: "b"} }},
		"another one is only thanks": {after: 3 * time.Second, matters: true, before: func(s *Session) { s.jobs["other"] = &job{s: s, run: "other", bot: "b", last: true} }, told: true, asked: 1},
	} {
		synctest.Test(t, func(t *testing.T) {
			on := pretend.New(board("Board", "one"))
			b := newBrain(func(r *run) {
				r.does(`press "one"`)
				_, _ = r.sees()
				time.Sleep(12 * time.Second) // it thinks
				r.reads()
				r.writes("Done.")
			})
			b.to = steers
			s := New(b, mac, on, &person{}, nil, nil)
			s.Allow(true)
			over := make(chan error, 1)
			go func() { over <- s.Say(t.Context(), "export it") }()
			time.Sleep(time.Second)
			for {
				s.mu.Lock()
				since := time.Since(s.stepped)
				s.mu.Unlock()
				if len(on.Did()) > 0 && since >= c.after {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if c.before != nil {
				s.mu.Lock()
				c.before(s)
				s.mu.Unlock()
			}
			var mu sync.Mutex
			asked, wish := 0, ""
			matters := func(_ context.Context, said string) bool {
				mu.Lock()
				asked, wish = asked+1, said
				mu.Unlock()
				time.Sleep(c.takes)
				return c.matters
			}
			var told atomic.Int64
			began := time.Now()
			var telling sync.WaitGroup
			defer telling.Wait()
			telling.Go(func() {
				s.Stirs(t.Context(), Stir{At: began.Add(-c.seen), Told: func() { told.Store(int64(time.Since(began)) + 1) }}, matters)
			})
			time.Sleep(c.takes + time.Second) // long before its run is over
			s.mu.Lock()
			delete(s.jobs, "other")
			s.mu.Unlock()
			if err := <-over; err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if (told.Load() > 0) != c.told || time.Duration(told.Load()) > c.takes+time.Second || asked != c.asked || asked > 0 && wish != "export it" {
				t.Errorf("%s: it is told %v, and asked %d times about %q", name, told.Load(), asked, wish)
			}
			last := b.said[len(b.said)-1]
			if got := last.Notice && last.BotID != "" && last.OnlyAtWork && last.Computer != nil && last.Computer.Screen == "" && last.Computer.Picture == nil; got != c.told {
				t.Errorf("%s: the brain gets %+v", name, last)
			}
		})
	}
	synctest.Test(t, func(t *testing.T) {
		s := New(newBrain(func(*run) {}), mac, pretend.New(board("Board", "one")), &person{}, nil, nil)
		s.Allow(true)
		s.Stirs(t.Context(), Stir{At: time.Now(), Told: func() { t.Error("nobody works, and somebody is told") }}, func(context.Context, string) bool { t.Error("nobody works, and it is asked"); return true })
	})
}

// What it wrote by then is done all the same: they said nothing, so there is nothing that it has to
// read first.
func TestAStepGoesOnThoughSomethingIsNew(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		on := pretend.New(board("Board", "one", "two"))
		b := newBrain(func(r *run) {
			r.does(`press "one"`)
			_, _ = r.sees()
			time.Sleep(6 * time.Second)
			r.does(`press "two"`)
			_, _ = r.sees()
		})
		b.to = steers
		s := New(b, mac, on, &person{}, nil, nil)
		s.Allow(true)
		over := make(chan error, 1)
		go func() { over <- s.Say(t.Context(), "export it") }()
		time.Sleep(4 * time.Second)
		var telling sync.WaitGroup
		defer telling.Wait()
		telling.Go(func() {
			s.Stirs(t.Context(), Stir{At: time.Now()}, func(context.Context, string) bool { return true })
		})
		if err := <-over; err != nil {
			t.Fatal(err)
		}
		if got := on.Did(); !slices.Contains(got, `Board: press "two"`) || !b.said[len(b.said)-1].OnlyAtWork {
			t.Errorf("it did %q, and was told %+v", got, b.said[len(b.said)-1])
		}
	})
}

// Of several things that are new at once one is told.
func TestOneOfSeveralIsTold(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := New(newBrain(func(*run) {}), mac, pretend.New(board("Board", "one")), &person{}, nil, nil)
		s.Allow(true)
		s.jobs["r1"] = &job{s: s, run: "r1", bot: "b", wish: "export it"}
		var all sync.WaitGroup
		var n atomic.Int32
		for range 9 {
			all.Go(func() {
				if j, _, asked := s.toTell(time.Now(), true); j != nil && asked == "export it" {
					n.Add(1)
				}
			})
		}
		if all.Wait(); n.Load() != 1 {
			t.Errorf("%d are told", n.Load())
		}
	})
}

// steers is a brain where a notice goes to the run at work.
func steers(w agents.Words) []agents.Taken {
	return []agents.Taken{{Agent: "Max", RunID: "run1", Steered: w.Notice}}
}

// The run may end before it is told. Then nobody is, and that is nothing for the person to hear.
func TestNobodyIsAtWorkAnyMore(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b, who := newBrain(func(*run) {}), &person{}
		b.to = func(w agents.Words) []agents.Taken {
			return []agents.Taken{{Agent: "Max", Unanswered: "it has nothing at work that this is for"}}
		}
		s := New(b, mac, pretend.New(board("Board", "one")), who, nil, nil)
		s.Allow(true)
		s.jobs["run1"] = &job{s: s, run: "run1", agent: "Max", bot: "b", wish: "export it"}
		s.Stirs(t.Context(), Stir{At: time.Now(), Told: func() { t.Error("it is told") }}, func(context.Context, string) bool { return true })
		if len(b.said) != 1 || who.reached != 0 {
			t.Errorf("%d are sent, and they hear of %d", len(b.said), who.reached)
		}
		if err := s.Say(t.Context(), "hello"); err != nil {
			t.Fatal(err)
		}
		if who.reached != 1 {
			t.Errorf("of what they said they hear %d times whom it reached", who.reached)
		}
	})
}
