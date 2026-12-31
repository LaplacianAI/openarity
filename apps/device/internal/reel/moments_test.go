package reel

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

func lines(all []Moment) (out []string) {
	for _, m := range all {
		out = append(out, m.String())
	}
	return out
}

// An agent is told what came and went in the windows of one app, and what is gone again. Of what nobody could
// read, or was there first, it is told no words that came.
func TestWhatCameAndWent(t *testing.T) {
	t.Parallel()
	r, passes, _ := kept(t)
	shows := func(app, title string, stays time.Duration, texts ...string) {
		t.Helper()
		if err := r.Add(Shot{App: app, Title: title, Texts: texts}, []byte("a picture")); err != nil {
			t.Fatal(err)
		}
		passes(stays)
		r.still(r.next)
	}
	began := r.now()
	shows("Board", "Plans", 2*time.Second, "one", "two")
	shows("Mail", "Inbox", time.Second, "the rent is due")
	shows("Board", "Plans", 1500*time.Millisecond, "one", "two", "No “space” left")
	shows("Board", "Plans", time.Second, "one", "two")
	shows("Board", "Plans", time.Second, "one", "two")
	shows("Board", "Plans", time.Second, "one", "two") // it only moves, for two seconds in all
	shows("Board", "Plans", time.Second)               // nobody could read it
	shows("Board", "Done", time.Second, "a", "b", "c", "d", "two")
	want := []string{
		"17:00:03.0, for 1.5 s, in “Plans”: came “No 'space' left”",
		"17:00:04.5, for 1.0 s, in “Plans”: went “No 'space' left”",
		"17:00:05.5, for 3.0 s, in “Plans”: it looked different",
		"17:00:08.5, and still so, in “Done”: it looked different",
	}
	if got := lines(r.Moments("Board", time.Time{}, began)); !slices.Equal(got, want) {
		t.Errorf("it is told\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	shows("Board", "Done", time.Second, "two", "three")
	if got := lines(r.Moments("Board", time.Time{}, r.now().Add(-time.Second))); !slices.Equal(got, []string{"17:00:09.5, and still so, in “Done”: came “three”; went “a”, “b”, “c”, and 1 more"}) {
		t.Errorf("since the last look it is told %q", got)
	}
	if got := Telling(r.Moments("Board", time.Time{}, began), 2); len(got) != 2 || !got[0].Gone || !got[1].Now {
		t.Errorf("of all of it, two are %+v", got)
	}
	if got := r.Moments("Notes", time.Time{}, began); got != nil {
		t.Errorf("of an app that was not there it is told %+v", got)
	}
	if got := r.Moments("Mail", time.Time{}, began); len(got) != 0 {
		t.Errorf("of the first of one it is told %+v", got)
	}
}

// Something that is there for less than half a second is caught while the screen is looked at often, and what
// hears of each one is not asked more often than before.
func TestItLooksOftenWhereThatIsWanted(t *testing.T) {
	t.Parallel()
	for name, quick := range map[string]bool{"often": true, "as always": false} {
		folder := t.TempDir()
		synctest.Test(t, func(t *testing.T) {
			d := pretend.NewDrawing()
			text := func(s string) screen.Item { return screen.Item{Kind: screen.Text, Value: s, Enabled: true} }
			d.Items = []screen.Item{text("Saving")}
			on := pretend.New(&d.Program)
			r, err := New(filepath.Join(folder, "hour"))
			if err != nil {
				t.Fatal(err)
			}
			_ = r.Keeps(time.Hour)
			var heard []time.Time
			var last string
			w := &Watch{Reel: r, On: on, Sees: func(act.App) bool { return true }, While: func() bool { return true }, Failed: func(err error) { t.Error(err) }, Tells: func() bool { return true }}
			w.New = func(is Shot, _ string) { heard, last = append(heard, time.Now()), is.Says }
			if quick {
				w.Quick = func(bool) bool { return true }
			}
			ctx, stop := context.WithCancel(t.Context())
			over := make(chan struct{})
			go func() { defer close(over); w.Run(ctx) }()
			time.Sleep(2100 * time.Millisecond)
			began := time.Now()
			on.Change(func() { d.Items = append(d.Items, text("No space left")); d.Shapes[0].X = 200 })
			time.Sleep(400 * time.Millisecond)
			on.Change(func() { d.Items = d.Items[:1]; d.Shapes[0].X = 40 })
			time.Sleep(2 * time.Second)
			stop()
			<-over
			got := strings.Join(lines(r.Moments("Blender", time.Time{}, began)), "\n")
			if strings.Contains(got, "came “No space left”") != quick {
				t.Errorf("%s: it is told\n%s", name, got)
			}
			for i := range heard[1:] {
				if heard[i+1].Sub(heard[i]) < each {
					t.Errorf("%s: it hears of one after %s", name, heard[i+1].Sub(heard[i]))
				}
			}
			if last != "Saving" {
				t.Errorf("%s: what it hears of last is %q, and not how things are", name, last)
			}
		})
	}
}

// Only while something moves it looks often, where nothing else asks for that.
func TestItLooksOftenAsLongAsSomethingMoves(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		d := pretend.NewDrawing()
		on := pretend.New(&d.Program)
		r, err := New(filepath.Join(folder, "hour"))
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Keeps(time.Hour)
		w := &Watch{Reel: r, On: on, Sees: func(act.App) bool { return true }, While: func() bool { return true }, Quick: func(moves bool) bool { return moves }}
		ctx, stop := context.WithCancel(t.Context())
		over := make(chan struct{})
		go func() { defer close(over); w.Run(ctx) }()
		looks := func() int { was := on.Sees("Blender"); time.Sleep(10 * time.Second); return on.Sees("Blender") - was }
		looks()
		if still := looks(); still < 9 || still > 11 {
			t.Errorf("it looks %d times in ten seconds in which nothing moves", still)
		}
		on.Change(func() { d.Shapes[0].X = 200 })
		if moving := looks(); moving < 18 || moving > 30 { // often for three seconds
			t.Errorf("it looks %d times in ten seconds, of which something moves in the first", moving)
		}
		stop()
		<-over
	})
}

// After a look it rests, longer where the app takes long to be read.
func TestHowLongItRests(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		quick            bool
		pace, took, want time.Duration
	}{
		{false, each, 20 * time.Millisecond, 980 * time.Millisecond},
		{false, each, 300 * time.Millisecond, 1200 * time.Millisecond},
		{true, quickly, 50 * time.Millisecond, 150 * time.Millisecond},
		{true, quickly, 180 * time.Millisecond, 180 * time.Millisecond},
		{true, quickly, 500 * time.Millisecond, 2 * time.Second},
	} {
		if got := (&Watch{quick: c.quick}).rests(c.pace, c.took); got != c.want {
			t.Errorf("after %s, often %v: %s, want %s", c.took, c.quick, got, c.want)
		}
	}
}

// A window of an app is told of by itself. To go from one to another and back changes neither, and one that was
// not there before, such as a box with an error, is new with all that it says.
func TestTwoWindowsOfAnApp(t *testing.T) {
	t.Parallel()
	r, passes, _ := kept(t)
	shows := func(window uint64, title string, texts ...string) {
		t.Helper()
		if err := r.Add(Shot{App: "Mail", Window: window, Title: title, Texts: texts}, []byte("a picture")); err != nil {
			t.Fatal(err)
		}
		passes(time.Second)
		r.still(r.next)
	}
	began := r.now()
	shows(1, "Inbox", "the rent is due", "two")
	shows(2, "Error", "No space left", "OK")
	shows(1, "Inbox", "the rent is due", "two")
	shows(2, "Error", "No space left", "OK")
	shows(1, "Inbox", "the rent is due", "three")
	want := []string{
		"17:00:01.0, for 1.0 s, in “Error”: first seen, with “No space left”, “OK”",
		"17:00:04.0, and still so, in “Inbox”: came “three”; went “two”",
	}
	if got := lines(r.Moments("Mail", time.Time{}, began)); !slices.Equal(got, want) {
		t.Errorf("it is told\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if all := r.Moments("Mail", time.Time{}, began); all[0].Gone || !all[0].away {
		t.Error("the box is taken to be gone, or in front, and nobody saw either")
	}
	if some := Telling(r.Moments("Mail", time.Time{}, began), 1); len(some) != 1 || some[0].Title != "Error" {
		t.Errorf("of the two it is told %v, and a look shows the other", lines(some))
	}
	// They went to another app: nobody knows whether it still looks like that.
	passes(lately + time.Second)
	if got := r.Moments("Mail", time.Time{}, began)[1].String(); strings.Contains(got, "still") {
		t.Errorf("long after it was seen it is told %q", got)
	}
}

// A count that goes on is not something that is gone. Else each second of it would come before the one error
// that is.
func TestAnErrorBesideACount(t *testing.T) {
	t.Parallel()
	r, passes, _ := kept(t)
	shows := func(texts ...string) {
		t.Helper()
		if err := r.Add(Shot{App: "Copy", Title: "Copying", Texts: texts}, []byte("a picture")); err != nil {
			t.Fatal(err)
		}
		passes(time.Second)
	}
	began := r.now()
	shows("0 of 90 files")
	shows("1 of 90 files", "Error 5")
	for i := range 20 {
		shows(strconv.Itoa(i+2) + " of 90 files")
	}
	all := r.Moments("Copy", time.Time{}, began)
	some := Telling(all, 8)
	if len(all) != 21 || len(some) != 8 || !strings.Contains(some[0].String(), "Error 5") || some[7].ID != all[20].ID {
		t.Errorf("of %d it is told\n%s", len(all), strings.Join(lines(some), "\n"))
	}
	if !strings.Contains(all[0].String(), ", briefly, in") {
		t.Errorf("what was seen once is told as %q", all[0])
	}
}

// A short line of text is a small part of a window. It is seen where an agent is told of it, and the texts of a
// window are kept for that alone.
func TestAFewWordsAreAChange(t *testing.T) {
	t.Parallel()
	for name, tells := range map[string]bool{"told": true, "not told": false} {
		folder := t.TempDir()
		synctest.Test(t, func(t *testing.T) {
			d := pretend.NewDrawing()
			d.Items = []screen.Item{{Kind: screen.Text, Value: "Saving", Enabled: true}}
			d.Shapes = append(d.Shapes, &pretend.Shape{X: 200, Y: 100, R: 1, Color: pretend.Grey})
			on := pretend.New(&d.Program)
			r, err := New(filepath.Join(folder, "hour"))
			if err != nil {
				t.Fatal(err)
			}
			_ = r.Keeps(time.Hour)
			w := &Watch{Reel: r, On: on, Sees: func(act.App) bool { return true }, While: func() bool { return true }, Tells: func() bool { return tells }}
			ctx, stop := context.WithCancel(t.Context())
			over := make(chan struct{})
			go func() { defer close(over); w.Run(ctx) }()
			time.Sleep(2100 * time.Millisecond)
			on.Change(func() {
				d.Items = append(d.Items, screen.Item{Kind: screen.Text, Value: "No space left", Enabled: true})
				d.Shapes[2].R, d.Shapes[2].Color = 5, pretend.Red
			})
			time.Sleep(2 * time.Second)
			on.Change(func() { d.Window, d.Title = 8, "Another" }) // which looks the same
			time.Sleep(2 * time.Second)
			stop()
			<-over
			if n := len(r.shots); tells && n != 3 {
				t.Errorf("%s: it has %d pictures of three windows", name, n)
			}
			if last := r.shots[len(r.shots)-1]; last.Window != 8 || last.Title != "Another" {
				t.Errorf("%s: another window that looks the same is taken for %q", name, last.Title)
			}
			got := strings.Join(lines(r.Moments("Blender", time.Time{}, time.Time{})), "\n")
			if strings.Contains(got, "came “No space left”") != tells {
				t.Errorf("%s: it is told %q", name, got)
			}
			if texts := r.shots[0].Texts; (len(texts) > 0) != tells {
				t.Errorf("%s: it keeps the texts %q", name, texts)
			}
		})
	}
}

// A film moves for hours. After a while it is looked at as always, until it stood still.
func TestAFilmIsNotLookedAtOftenForLong(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		d := pretend.NewDrawing()
		d.W, d.H, d.Shapes = 100, 75, []*pretend.Shape{{X: 20, Y: 30, R: 10, Color: pretend.Red}}
		on := pretend.New(&d.Program)
		r, err := New(filepath.Join(folder, "hour"))
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Keeps(time.Hour)
		w := &Watch{Reel: r, On: on, Sees: func(act.App) bool { return true }, While: func() bool { return true }, Quick: func(moves bool) bool { return moves }}
		ctx, stop := context.WithCancel(t.Context())
		over := make(chan struct{})
		go func() { defer close(over); w.Run(ctx) }()
		plays := func(d2 time.Duration) int {
			was := on.Sees("Blender")
			for i := range int(d2 / (100 * time.Millisecond)) { // in seven places, or each second would look like the last
				on.Change(func() { d.Shapes[0].X = 15 + 10*(i%7) })
				time.Sleep(100 * time.Millisecond)
			}
			return on.Sees("Blender") - was
		}
		time.Sleep(5 * time.Second)
		if n := plays(20 * time.Second); n < 60 {
			t.Errorf("in its first 20 seconds it is looked at %d times", n)
		}
		plays(15 * time.Second)
		if n := plays(20 * time.Second); n > 45 { // two for each second: the look, and its words
			t.Errorf("later it is looked at %d times in 20 seconds", n)
		}
		time.Sleep(5 * time.Second)
		if n := plays(10 * time.Second); n < 30 {
			t.Errorf("once it stood still and moves again it is looked at %d times in 10 seconds", n)
		}
		stop()
		<-over
	})
}

// To look often does not shorten how far back it goes: what came fast goes first, but not what just did.
func TestLookingOftenKeepsTheHour(t *testing.T) {
	t.Parallel()
	r, passes, _ := kept(t)
	first := r.now()
	add := func(n int, every time.Duration) {
		t.Helper()
		for range n {
			if err := r.Add(Shot{App: "Board"}, nil); err != nil {
				t.Fatal(err)
			}
			passes(every)
		}
	}
	add(10, time.Second)
	add(6000, quickly) // twenty minutes without a rest
	if n, _ := r.Has(); n != most {
		t.Fatalf("it keeps %d", n)
	}
	if !r.shots[9].At.Equal(first.Add(9 * time.Second)) {
		t.Errorf("the tenth is of %s, and what came slowly is gone", r.shots[9].At)
	}
	for i, s := range r.shots[1:] {
		if gap := s.At.Sub(r.shots[i].At); gap > each {
			t.Fatalf("for %s it has nothing", gap)
		}
	}
	n := 0
	for _, s := range r.shots {
		if r.now().Sub(s.At) <= fresh {
			n++
		}
	}
	if n != int(fresh/quickly) {
		t.Errorf("of the last %s it has %d, want all %d", fresh, n, fresh/quickly)
	}
	add(most, time.Second) // and then slowly: the oldest goes, as always
	if n, _ := r.Has(); n > most || r.shots[0].At.Equal(first) {
		t.Errorf("it keeps %d, from %s on", n, r.shots[0].At)
	}
	before := r.next
	add(300, quickly) // what just happened is there whole, though all before it came slowly
	if n := len(r.shots) - slices.IndexFunc(r.shots, func(s Shot) bool { return s.ID > before }); n != 300 {
		t.Errorf("of the last minute it has %d, want all 300", n)
	}
}

// Once a count is over all of its steps are gone, and still none of them comes before the error. A number that
// is there for a moment, between two that are the same, is no count.
func TestACountThatIsOver(t *testing.T) {
	t.Parallel()
	r, passes, _ := kept(t)
	shows := func(window uint64, texts ...string) {
		t.Helper()
		if err := r.Add(Shot{App: "Copy", Window: window, Title: "Copying", Texts: texts}, []byte("a picture")); err != nil {
			t.Fatal(err)
		}
		passes(time.Second)
	}
	began := r.now()
	shows(1, "HTTP 200", "0 files")
	shows(1, "HTTP 500", "0 files")
	shows(1, "HTTP 200", "0 files")
	shows(1, "HTTP 200", "0 files", "Error 5")
	for i := range 20 {
		shows(1, "HTTP 200", strconv.Itoa(i+1)+" files")
	}
	shows(1, "HTTP 200", "Done")
	if first := r.Moments("Copy", time.Time{}, began)[0]; !first.Gone {
		t.Errorf("%q is not taken to be gone", first)
	}
	some := strings.Join(lines(Telling(r.Moments("Copy", time.Time{}, began), 6)), "\n")
	for _, want := range []string{"came “HTTP 500”", "came “Error 5”", "came “Done”"} {
		if !strings.Contains(some, want) {
			t.Errorf("%s is not in\n%s", want, some)
		}
	}

	// What is still there behind another window is not gone.
	shows(1, "HTTP 200", "Done", "Error 7")
	shows(2, "Preferences")
	all := r.Moments("Copy", time.Time{}, r.now().Add(-2*time.Second))
	if len(all) != 2 || all[0].Gone || !strings.Contains(all[1].String(), "first seen, with “Preferences”") {
		t.Errorf("behind another window: %q, gone %v", lines(all), all[0].Gone)
	}
}

// Two windows that only look different are two moments, though they have the same title.
func TestTwoWindowsThatLookDifferent(t *testing.T) {
	t.Parallel()
	r, passes, _ := kept(t)
	began := r.now()
	for _, window := range []uint64{1, 1, 2, 2, 2} {
		if err := r.Add(Shot{App: "Draw", Window: window, Title: "Untitled"}, []byte("a picture")); err != nil {
			t.Fatal(err)
		}
		passes(time.Second)
	}
	if got := r.Moments("Draw", time.Time{}, began); len(got) != 2 || got[0].Window != 1 || got[1].Window != 2 {
		t.Errorf("it is told %q", lines(got))
	}
}

// Switched on over a window that stands still, its words are read, or the first change would tell none.
func TestSwitchedOnOverAStillWindow(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		d := pretend.NewDrawing()
		d.Items = []screen.Item{{Kind: screen.Text, Value: "Saving", Enabled: true}}
		on := pretend.New(&d.Program)
		r, err := New(filepath.Join(folder, "hour"))
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Keeps(time.Hour)
		var tells atomic.Bool
		w := &Watch{Reel: r, On: on, Sees: func(act.App) bool { return true }, While: func() bool { return true }, Tells: tells.Load}
		ctx, stop := context.WithCancel(t.Context())
		over := make(chan struct{})
		go func() { defer close(over); w.Run(ctx) }()
		time.Sleep(2100 * time.Millisecond)
		tells.Store(true)
		time.Sleep(3 * time.Second)
		stop()
		<-over
		if n := len(r.shots); n != 2 || len(r.shots[1].Texts) == 0 {
			t.Errorf("it has %d pictures, the last with the texts %q", n, r.shots[n-1].Texts)
		}
	})
}

// What was gone before an agent's work began is not told, also not as something that went then: it never was
// theirs to know. What was still there as it began is what the rest is told by.
func TestNothingFromBeforeTheWorkBegan(t *testing.T) {
	t.Parallel()
	r, passes, _ := kept(t)
	shows := func(stays time.Duration, texts ...string) {
		t.Helper()
		if err := r.Add(Shot{App: "Notes", Title: "Note", Texts: texts}, []byte("a picture")); err != nil {
			t.Fatal(err)
		}
		passes(stays)
		r.still(r.next)
	}
	shows(time.Second, "my secret", "the plan")
	passes(5 * time.Minute)
	began := r.now()
	shows(time.Second, "the plan")
	if got := lines(r.Moments("Notes", began, began)); len(got) != 0 {
		t.Errorf("it is told %q", got)
	}
	shows(time.Second, "the plan", "saved")
	if got := lines(r.Moments("Notes", began, began)); len(got) != 1 || !strings.Contains(got[0], "came “saved”") || strings.Contains(got[0], "secret") {
		t.Errorf("of what came since it is told %q", got)
	}
	shows(time.Second, "the end")
	if got := lines(r.Moments("Notes", r.now().Add(-time.Second), r.now().Add(-time.Second))); len(got) != 1 || !strings.Contains(got[0], "went “the plan”") {
		t.Errorf("of what was there as it began it is told %q", got)
	}
}
