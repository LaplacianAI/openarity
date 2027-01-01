package watch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
)

// desk is a computer with a window, the server that wants to know of it, and its small model, which wants "done".
type desk struct {
	mu     sync.Mutex
	list   []agents.Watcher
	window []string
	closed bool
	looks  []time.Time
	judged []string
	finds  []agents.Find
	errs   []error // what the server answers a find with first, one after the other
	rests  time.Duration
	told   []string
	known  []agents.Watcher
	no     bool // what was seen may not be told any more
	capped int  // how often the team's agents have done as much as they may
}

func (d *desk) Watchers(context.Context) ([]agents.Watcher, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.list), nil
}

func (d *desk) ItFound(_ context.Context, id string, f agents.Find) (agents.Begun, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.finds = append(d.finds, f)
	if len(d.errs) > 0 {
		err := d.errs[0]
		d.errs = d.errs[1:]
		return agents.Begun{}, err
	}
	if d.capped > 0 {
		d.capped--
		return agents.Begun{Outcome: agents.Capped}, nil
	}
	i := slices.IndexFunc(d.list, func(w agents.Watcher) bool { return w.ID == id })
	if at := d.list[i].Ready; at != nil && time.Now().Before(*at) {
		return agents.Begun{Outcome: agents.Held}, nil
	}
	if at := time.Now().Add(d.rests); d.rests > 0 {
		d.list[i].Ready = &at
	}
	d.list[i].Paused = d.list[i].Once
	return agents.Begun{Run: "r", Outcome: "changed"}, nil
}

func (d *desk) Knows(all []agents.Watcher) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.known = all
}

func (d *desk) Look(context.Context, agents.Watcher) ([]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.looks = append(d.looks, time.Now())
	if d.closed {
		return nil, errors.New("it is closed")
	}
	return slices.Clone(d.window), nil
}

func (d *desk) Matters(_ context.Context, _ agents.Watcher, came, went []string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.judged = append(d.judged, strings.Join(went, " · ")+" -> "+strings.Join(came, " · "))
	return slices.ContainsFunc(came, func(line string) bool { return strings.Contains(line, "done") })
}

func (d *desk) May(agents.Watcher) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return !d.no
}

func (d *desk) Found(w agents.Watcher, what string, b agents.Begun, why error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.told = append(d.told, fmt.Sprint(w.Name, ": ", what, " ", b.Run, " ", why))
}

// so is how often it looked, asked the small model, and told the server.
func (d *desk) so() (looks, judged, finds int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.looks), len(d.judged), len(d.finds)
}

func (d *desk) shows(lines ...string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.window = lines
}

// seen runs that beside what happens in the window, and gives it back at the end.
func seen(t *testing.T, d *desk, happens func()) {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	over := make(chan struct{})
	l := NewLooks(d, d)
	go func() { defer close(over); _ = l.Run(ctx) }()
	happens()
	stop()
	<-over
}

func watcher(every int, once bool) agents.Watcher {
	return agents.Watcher{ID: "w", Name: "Export", Source: "window", Place: "Editor", Objective: "Tell me when it is done", Every: every, Once: once}
}

// How it is at first is where it starts from. Nothing is asked while nothing changes, the small model where something
// does, and the server once that is what they want. Then it is over, for one that looks for one thing.
func TestItTellsWhenItIsDone(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := &desk{list: []agents.Watcher{watcher(60, true)}, window: []string{"Exporting", "10 %"}}
		seen(t, d, func() {
			time.Sleep(time.Hour)
			if looks, judged, _ := d.so(); judged != 0 || looks < 58 || looks > 62 {
				t.Errorf("in an hour in which nothing changed it looked %d times, and asked the small model %d times", looks, judged)
			}
			d.shows("Exporting", "50 %")
			time.Sleep(2 * time.Minute)
			d.shows("Export done", "1.2 GB")
			time.Sleep(2 * time.Minute)
			d.shows("Exporting", "another")
			time.Sleep(time.Hour)
			d.shows("Export done", "another")
			time.Sleep(time.Hour)
		})
		if len(d.judged) != 2 || len(d.finds) != 1 {
			t.Fatalf("the small model was asked of %q, and the server told %+v", d.judged, d.finds)
		}
		if f := d.finds[0]; f.What != "New there: “Export done”, “1.2 GB”\nNot there any more: “Exporting”, “50 %”" || f.Key == "" {
			t.Errorf("the server was told %+v", f)
		}
		if len(d.told) != 1 || !strings.HasPrefix(d.told[0], "Export: New there") {
			t.Errorf("they were told %q", d.told)
		}
	})
}

// A find is said again under the same name until the server takes it, and no more once it refuses it for good.
func TestAFindIsSaidUntilItIsTaken(t *testing.T) {
	t.Parallel()
	no := func(status int) error { return &agents.RefusedError{Status: status, Why: "no"} }
	for name, c := range map[string]struct {
		errs        []error
		finds, told int
	}{
		"its agent is at work":     {[]error{no(503), no(503)}, 3, 1},
		"the server is away":       {[]error{errors.New("no route")}, 2, 1},
		"it is looked for no more": {[]error{no(409)}, 1, 0},
		"it is refused":            {[]error{no(400)}, 1, 1},
	} {
		synctest.Test(t, func(t *testing.T) {
			d := &desk{list: []agents.Watcher{watcher(30, true)}, window: []string{"Exporting"}, errs: c.errs}
			seen(t, d, func() { time.Sleep(time.Minute); d.shows("done"); time.Sleep(20 * time.Minute) })
			if len(d.finds) != c.finds || len(d.told) != c.told {
				t.Errorf("%s: said %d times, and they were told %q", name, len(d.finds), d.told)
			}
			for _, f := range d.finds {
				if f.Key != d.finds[0].Key {
					t.Errorf("%s: the same find has the names %q and %q", name, d.finds[0].Key, f.Key)
				}
			}
		})
	}
}

// One that tells each time rests after it did, looks at nothing meanwhile, and then goes by what it saw before that.
func TestItRestsBetweenFinds(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := &desk{list: []agents.Watcher{watcher(60, false)}, window: []string{"one"}, rests: time.Hour}
		seen(t, d, func() {
			time.Sleep(2 * time.Minute)
			d.shows("one", "a is done")
			time.Sleep(2 * time.Minute)
			looked, _, _ := d.so()
			d.shows("one", "b, too")
			time.Sleep(50 * time.Minute)
			if looks, _, finds := d.so(); looks != looked || finds != 1 {
				t.Errorf("while it rests it looked %d times, and found %d", looks-looked, finds)
			}
			d.shows("one", "b, too", "c is done")
			time.Sleep(20 * time.Minute)
		})
		if len(d.finds) != 2 || !strings.Contains(d.finds[1].What, "c is done") {
			t.Errorf("it found %+v", d.finds)
		}
	})
}

// What cannot be looked at has not changed: a window that was closed and comes back is compared with how it was.
func TestAClosedWindowTellsNothing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := &desk{list: []agents.Watcher{watcher(60, false)}, window: []string{"one"}}
		seen(t, d, func() {
			time.Sleep(2 * time.Minute)
			d.mu.Lock()
			d.closed = true
			d.mu.Unlock()
			time.Sleep(10 * time.Minute)
			d.mu.Lock()
			d.closed = false
			d.mu.Unlock()
			time.Sleep(2 * time.Minute)
			if _, judged, _ := d.so(); judged != 0 {
				t.Errorf("the small model was asked %d times", judged)
			}
			d.shows("done")
			time.Sleep(2 * time.Minute)
		})
		if len(d.finds) != 1 {
			t.Errorf("it found %d", len(d.finds))
		}
	})
}

// It looks no more often than each ten seconds, whatever it is told, and at nothing that they switched off.
func TestHowOftenItLooks(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := &desk{list: []agents.Watcher{watcher(1, false)}, window: []string{"one"}}
		seen(t, d, func() { time.Sleep(10 * time.Minute) })
		if n := len(d.looks); n < 55 || n > 61 {
			t.Errorf("told to look each second it looked %d times in ten minutes", n)
		}
		off := watcher(10, false)
		off.Paused = true
		d = &desk{list: []agents.Watcher{off}, window: []string{"one"}}
		seen(t, d, func() { time.Sleep(10 * time.Minute) })
		if len(d.looks) != 0 {
			t.Errorf("switched off it looked %d times", len(d.looks))
		}
	})
}

// What is found too soon after the last run is not lost: it is found once more when something may begin again.
func TestWhatIsHeldIsFoundAgain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := &desk{list: []agents.Watcher{watcher(60, true)}, window: []string{"Exporting"}}
		seen(t, d, func() {
			time.Sleep(2 * time.Minute)
			d.mu.Lock()
			later := time.Now().Add(time.Hour) // which this computer was not told
			d.list[0].Ready = &later
			d.mu.Unlock()
			d.shows("done")
			time.Sleep(30 * time.Minute)
			d.mu.Lock()
			if len(d.finds) != 1 || len(d.told) != 0 {
				t.Errorf("within that it told the server %d times, and them %q", len(d.finds), d.told)
			}
			d.mu.Unlock()
			time.Sleep(40 * time.Minute)
		})
		if len(d.finds) != 2 || len(d.told) != 1 {
			t.Errorf("after that it told the server %d times, and them %q", len(d.finds), d.told)
		}
	})
}

// A window that is never still sounds one false alarm after the other. Each time it is left alone for longer, so
// that no agent is at work for it all day, and a watcher that rested is as quick as at first.
func TestFalseAlarmsAreFewer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := &desk{list: []agents.Watcher{{ID: "w", Name: "Export", Every: 60, Once: true}}, window: []string{"0"}}
		began := time.Now()
		var at []time.Duration
		ctx, stop := context.WithTimeout(t.Context(), 6*time.Hour)
		defer stop()
		l := NewLooks(d, d)
		var changes sync.WaitGroup
		changes.Go(func() {
			for i := 1; ctx.Err() == nil; i++ {
				time.Sleep(30 * time.Second)
				d.mu.Lock()
				d.window = []string{fmt.Sprint(i, " is done")}
				again := d.list[0].Paused && len(d.finds) > len(at)
				if again { // its agent looked, and says nothing
					at = append(at, time.Since(began))
					d.list[0].Paused = false
				}
				d.mu.Unlock()
				if again {
					l.Changed()
				}
			}
		})
		_ = l.Run(ctx)
		changes.Wait()
		if len(at) < 7 || len(at) > 10 {
			t.Fatalf("in six hours there were %d alarms: %v", len(at), at)
		}
		for i, least := range []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 40 * time.Minute, time.Hour, time.Hour} {
			if gap := at[i+1] - at[i]; gap < least-time.Minute || gap > least+5*time.Minute {
				t.Errorf("after alarm %d it was left alone for %s, want about %s", i+1, gap, least)
			}
		}
	})
}

// They say no after something was seen, and before the server took it. Nothing more is told of it. Where they say
// yes again, and it is so still, it is found then.
func TestWhatTheyRefusedSinceIsNotTold(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := &desk{list: []agents.Watcher{watcher(30, true)}, window: []string{"Exporting"}, errs: slices.Repeat([]error{&agents.RefusedError{Status: 503}}, 5)}
		no := func(yes bool) { d.mu.Lock(); d.no = yes; d.mu.Unlock() }
		seen(t, d, func() {
			time.Sleep(time.Minute)
			d.shows("done")
			time.Sleep(90 * time.Second)
			no(true)
			_, _, finds := d.so()
			time.Sleep(time.Hour)
			if _, _, now := d.so(); finds == 0 || now != finds {
				t.Errorf("it was told %d times before they said no, and %d times after", finds, now-finds)
			}
			no(false)
			time.Sleep(20 * time.Minute)
		})
		if len(d.told) != 1 {
			t.Errorf("they said yes again, and are told %q", d.told)
		}
	})
}

// The team's agents have done as much as they may in an hour. What was found then is not lost, they are told of it
// once, and the server is not asked at each look.
func TestWhatIsFoundAtTheLimitIsFoundAgain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := &desk{list: []agents.Watcher{watcher(30, true)}, window: []string{"Exporting"}, capped: 6}
		seen(t, d, func() { time.Sleep(time.Minute); d.shows("done"); time.Sleep(time.Hour) })
		if len(d.finds) != 7 || len(d.told) != 2 || !strings.HasSuffix(d.told[1], " r <nil>") {
			t.Errorf("the server was told %d times, and they %q", len(d.finds), d.told)
		}
		if len(d.looks) < 7 || d.looks[6].Sub(d.looks[3]) < 2*calms {
			t.Errorf("it looked at %v", d.looks)
		}
	})
}

// A line that is there once more is news, as “Build done” after each build, and so is what comes at the end of a
// very long window.
func TestALineMoreIsNews(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		long := slices.Repeat([]string{"GET / 200"}, 4000)
		d := &desk{list: []agents.Watcher{watcher(60, false)}, window: append(long, "Build is done")}
		seen(t, d, func() {
			time.Sleep(2 * time.Minute)
			d.shows(append(long, "Build is done", "Build is done")...)
			time.Sleep(2 * time.Minute)
		})
		if len(d.finds) != 1 || d.finds[0].What != "New there: “Build is done”" {
			t.Errorf("it found %+v", d.finds)
		}
	})
}

// They go to another page of a window and back. What is judged then is what changed on that page since, and not
// that all of it is there again.
func TestTheyTurnAPage(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := &desk{list: []agents.Watcher{watcher(60, false)}, window: []string{"Plan", "a", "b"}}
		seen(t, d, func() {
			for _, page := range [][]string{{"News", "x", "y"}, {"Plan", "a", "b"}, {"News", "x", "y"}, {"Plan", "a", "b is done"}} {
				time.Sleep(2 * time.Minute)
				d.shows(page...)
			}
			time.Sleep(2 * time.Minute)
		})
		if want := []string{"Plan · a · b -> News · x · y", "b -> b is done"}; !slices.Equal(d.judged, want) {
			t.Errorf("judged were %q, want %q", d.judged, want)
		}
	})
}

// A title may say how far something is. It is news each time, also where it said the same before. Another page of the
// same app is none, however much the two have in common, and what came there meanwhile is.
func TestATitleThatSaysHowItGoes(t *testing.T) {
	t.Parallel()
	aside := []string{"Home", "Search", "Settings", "Kim", "Ravi", "General", "Random", "Help"}
	page := func(title string, lines ...string) []string {
		return append(append([]string{title}, aside...), lines...)
	}
	for name, c := range map[string]struct {
		shows [][]string
		finds int
	}{
		"nothing but a title": {[][]string{{"running"}, {"done"}, {"running"}, {"done"}, {"running"}, {"done"}}, 3},
		"with a list beside it": {[][]string{
			page("Build: running", "step 1"), page("Build: done", "step 1"), page("Build: running", "step 2"), page("Build: done", "step 2"), page("Build: running", "step 3"), page("Build: done", "step 3"),
		}, 3},
		"another page": {[][]string{
			page("App - one", "a", "b", "c", "d", "e", "f"), page("App - two", "u", "v", "w", "x", "y", "was done"), page("App - one", "a", "b", "c", "d", "e", "f"),
			page("App - two", "u", "v", "w", "x", "y", "was done"), page("App - one", "a", "b", "c", "d", "e", "f"), page("App - two", "u", "v", "w", "x", "y", "was done", "is done"),
		}, 2}, // as it was met first, and what came on it
	} {
		synctest.Test(t, func(t *testing.T) {
			d := &desk{list: []agents.Watcher{watcher(60, false)}, window: c.shows[0]}
			seen(t, d, func() {
				for _, lines := range c.shows[1:] {
					time.Sleep(2 * time.Minute)
					d.shows(lines...)
				}
				time.Sleep(2 * time.Minute)
			})
			if len(d.finds) != c.finds {
				t.Errorf("%s: it found %d, want %d: %+v", name, len(d.finds), c.finds, d.finds)
			}
		})
	}
}

// Of many pages the one that they were at longest ago is forgotten, and no other.
func TestOnlyTheOldestPageIsForgotten(t *testing.T) {
	t.Parallel()
	l, w := &looked{}, agents.Watcher{Source: "window"}
	page := func(n int) []string { return []string{fmt.Sprint("page ", n), fmt.Sprint("line ", n)} }
	for n := range pagesMost {
		l.keeps(w, page(n))
	}
	l.keeps(w, page(0)) // they are back at the first
	l.keeps(w, page(pagesMost))
	if len(l.pages) != pagesMost || l.at("page 1") >= 0 {
		t.Errorf("%d pages are known, and the oldest at %d", len(l.pages), l.at("page 1"))
	}
	for _, n := range []int{0, 2, pagesMost - 1} {
		if at := l.at(page(n)[0]); at < 0 || l.pages[at][1] != page(n)[1] {
			t.Errorf("page %d is forgotten", n)
		}
	}
}
