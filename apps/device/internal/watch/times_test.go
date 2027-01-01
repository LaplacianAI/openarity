package watch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
)

// brain has schedules, and moves one on as it is begun. person says yes to each, and both note what they are asked.
type brain struct {
	mu     sync.Mutex
	list   []agents.Scheduled
	errs   []error // what it answers first, one after the other, when it is time
	away   error   // what the list is answered with
	reads  int
	said   []string
	begins int
}

func (b *brain) Schedules(context.Context) ([]agents.Scheduled, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reads++
	return slices.Clone(b.list), b.away
}

func (b *brain) ItIsTime(_ context.Context, id string, d agents.Due) (agents.Begun, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.said = append(b.said, fmt.Sprintf("%s for %s, skip %v, window %v", id, d.For.Format("15:04"), d.Skip, d.Computer != nil))
	if len(b.errs) > 0 {
		err := b.errs[0]
		b.errs = b.errs[1:]
		return agents.Begun{}, err
	}
	i := slices.IndexFunc(b.list, func(s agents.Scheduled) bool { return s.ID == id })
	b.list[i].Next = d.For.Add(24 * time.Hour)
	slices.SortFunc(b.list, func(x, y agents.Scheduled) int { return x.Next.Compare(y.Next) })
	if d.Skip {
		return agents.Begun{Outcome: "missed"}, nil
	}
	b.begins++
	return agents.Begun{Run: "r", Outcome: "started"}, nil
}

func (b *brain) change(f func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	f()
}

type person struct {
	mu    sync.Mutex
	no    bool
	late  bool   // its time is over as they are there again
	waits string // the one that waits for them for long
	lent  []string
	takes time.Duration
	asked []time.Time
	began []string
	known []agents.Scheduled
}

func (p *person) Knows(all []agents.Scheduled) { p.known = all }

func (p *person) Ready(ctx context.Context, s agents.Scheduled) (Answer, error) {
	p.mu.Lock()
	p.asked = append(p.asked, time.Now())
	takes := p.takes
	if s.ID == p.waits {
		takes = 20 * time.Hour
	}
	p.mu.Unlock()
	select {
	case <-time.After(takes):
	case <-ctx.Done():
	}
	switch {
	case p.late:
		return Lapsed, ctx.Err()
	case p.no:
		return Skip, ctx.Err()
	}
	return Begin, ctx.Err()
}

func (p *person) Lends(_ context.Context, of string) (agents.Computer, func(string)) {
	return agents.Computer{Screen: "App: Reports."}, func(run string) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.lent = append(p.lent, of+": "+run)
	}
}

func (p *person) Began(s agents.Scheduled, b agents.Begun, why error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.began = append(p.began, fmt.Sprint(s.Name, " ", b.Outcome, " ", why))
}

// runs is that for a while, from midnight on (synctest's clock begins there).
func runs(t *testing.T, b *brain, p *person, d time.Duration, meanwhile func(*Times)) (err error) {
	t.Helper()
	ctx, stop := context.WithTimeout(t.Context(), d)
	defer stop()
	k := New(b, p)
	if meanwhile != nil {
		go meanwhile(k)
	}
	return k.Run(ctx)
}

func at(id string, d time.Duration) agents.Scheduled {
	return agents.Scheduled{ID: id, Name: id, Next: time.Now().Add(d)}
}

// Each begins at its time, once, with the window in front, and then waits for its next.
func TestEachBeginsAtItsTime(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		began := time.Now()
		b, p := &brain{list: []agents.Scheduled{at("mail", 3*time.Hour), at("report", 5*time.Hour), {ID: "paused", Paused: true}}}, &person{}
		if err := runs(t, b, p, 28*time.Hour, nil); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("it ended with %v", err)
		}
		if b.begins != 3 || len(p.asked) != 3 || !slices.Equal(p.began, []string{"mail started <nil>", "report started <nil>", "mail started <nil>"}) {
			t.Errorf("began %q; the server was told %q", p.began, b.said)
		}
		for i, want := range []time.Duration{3 * time.Hour, 5 * time.Hour, 27 * time.Hour} {
			if late := p.asked[i].Sub(began) - want; late < 0 || late > ticks {
				t.Errorf("number %d came %s late", i, late)
			}
		}
		if b.reads > 28*12+10 {
			t.Errorf("the list was asked for %d times in 28 hours", b.reads)
		}
	})
}

// They are asked once, however often the server is. What it refuses for good is told, and what is over is not.
func TestWhatTheServerSaysToIt(t *testing.T) {
	t.Parallel()
	no := func(status int) error { return &agents.RefusedError{Status: status, Why: fmt.Sprint(status)} }
	for name, c := range map[string]struct {
		errs          []error
		asked, begins int
		began         []string
		lent          []string // what is known of the run each time that it is said
	}{
		"its agent is at work": {[]error{no(503), no(503)}, 1, 1, []string{"mail started <nil>"}, []string{"", "", "r"}},
		"it is away":           {[]error{errors.New("no route"), errors.New("no route")}, 1, 1, []string{"mail started <nil>"}, []string{"r"}},
		"it was moved":         {[]error{no(409)}, 2, 1, []string{"mail started <nil>"}, []string{"", "r"}},
		"it is refused":        {[]error{no(400)}, 2, 1, []string{"mail  400", "mail started <nil>"}, []string{"", "r"}},
	} {
		synctest.Test(t, func(t *testing.T) {
			b, p := &brain{list: []agents.Scheduled{at("mail", time.Hour)}, errs: c.errs}, &person{}
			_ = runs(t, b, p, 2*time.Hour, nil)
			if len(p.asked) != c.asked || b.begins != c.begins || !slices.Equal(p.began, c.began) {
				t.Errorf("%s: they were asked %d times, %d began, and were told %q", name, len(p.asked), b.begins, p.began)
			}
			for i, run := range c.lent {
				if c.lent[i] = "the schedule mail: " + run; len(p.lent) != len(c.lent) || p.lent[i] != c.lent[i] {
					t.Errorf("%s: which run it was is told as %q, want %q", name, p.lent, c.lent)
					break
				}
			}
		})
	}
	synctest.Test(t, func(t *testing.T) {
		b := &brain{list: []agents.Scheduled{at("mail", time.Hour)}, errs: []error{&agents.SignedOutError{}}}
		if out := new(agents.SignedOutError); !errors.As(runs(t, b, &person{}, 2*time.Hour, nil), &out) {
			t.Error("it goes on though this computer is signed out")
		}
		b = &brain{away: &agents.SignedOutError{}}
		if out := new(agents.SignedOutError); !errors.As(runs(t, b, &person{}, time.Hour, nil), &out) || b.reads != 1 {
			t.Error("it asks on for the list though this computer is signed out")
		}
	})
}

// A no leaves out that one time.
func TestANoLeavesItOut(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b, p := &brain{list: []agents.Scheduled{at("mail", time.Hour)}}, &person{no: true, takes: 10 * time.Minute}
		want := []string{"mail for " + b.list[0].Next.Format("15:04") + ", skip true, window false"}
		_ = runs(t, b, p, 3*time.Hour, nil)
		if !slices.Equal(b.said, want) || len(p.began) != 0 {
			t.Errorf("the server was told %q, and they %q", b.said, p.began)
		}
	})
}

// What an agent just set begins in time, and the last list holds while the server is away.
func TestAnotherList(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b, p := &brain{}, &person{}
		_ = runs(t, b, p, 10*time.Minute, func(k *Times) {
			time.Sleep(time.Minute)
			b.change(func() { b.list = []agents.Scheduled{at("mail", 30*time.Second)} })
			k.Changed()
			k.Changed()
		})
		if b.begins != 1 {
			t.Errorf("%d began", b.begins)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		b, p := &brain{list: []agents.Scheduled{at("mail", 20*time.Minute)}}, &person{}
		_ = runs(t, b, p, 30*time.Minute, func(*Times) {
			time.Sleep(time.Minute)
			b.change(func() { b.away = errors.New("no route") })
		})
		if b.begins != 1 {
			t.Errorf("with the list out of reach %d began", b.begins)
		}
	})
}

// A computer that slept through the time begins it as it wakes: its timers stood still, and the clock on the wall did not.
func TestItWakes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b, p := &brain{list: []agents.Scheduled{at("mail", 5*time.Hour)}}, &person{}
		ctx, stop := context.WithTimeout(t.Context(), 2*time.Minute)
		defer stop()
		k := New(b, p)
		var slept atomic.Int64
		k.wall = func() time.Time { return time.Now().Add(time.Duration(slept.Load())) }
		go func() { time.Sleep(time.Minute); slept.Store(int64(9 * time.Hour)) }()
		_ = k.Run(ctx)
		if b.begins != 1 {
			t.Errorf("%d began", b.begins)
		}
	})
}

// One that waits for them holds up no other. Once it is switched off, or has another time, it waits no more.
func TestOneDoesNotWaitForAnother(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b, p := &brain{list: []agents.Scheduled{at("mail", time.Hour), at("report", 2*time.Hour)}}, &person{waits: "mail"}
		_ = runs(t, b, p, 23*time.Hour, func(k *Times) {
			time.Sleep(3 * time.Hour)
			b.change(func() {
				if b.begins != 1 {
					t.Errorf("one waits for them, and of the other %d began", b.begins)
				}
				i := slices.IndexFunc(b.list, func(s agents.Scheduled) bool { return s.ID == "mail" })
				b.list[i].Paused = true
			})
			k.Changed()
		})
		if !slices.Equal(p.began, []string{"report started <nil>"}) || len(b.said) != 1 || len(p.asked) != 2 {
			t.Errorf("began %q; the server was told %q; they were asked %d times", p.began, b.said, len(p.asked))
		}
	})
}

// Where its time is over nobody skipped it, and the server is told nothing. They are told once.
func TestWhatIsOverIsNoNo(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		b, p := &brain{list: []agents.Scheduled{at("mail", time.Hour)}}, &person{late: true}
		_ = runs(t, b, p, 5*time.Hour, nil)
		if len(b.said) != 0 || len(p.asked) != 1 || !slices.Equal(p.began, []string{"mail  <nil>"}) {
			t.Errorf("the server was told %q, and they %q, asked %d times", b.said, p.began, len(p.asked))
		}
	})
}
