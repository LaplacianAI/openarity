package reel

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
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
	if got := lines(r.Moments("Board", began, 9)); !slices.Equal(got, want) {
		t.Errorf("it is told\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	shows("Board", "Done", time.Second, "two", "three")
	if got := lines(r.Moments("Board", r.now().Add(-time.Second), 9)); !slices.Equal(got, []string{"17:00:09.5, and still so, in “Done”: came “three”; went “a”, “b”, “c”, and 1 more"}) {
		t.Errorf("since the last look it is told %q", got)
	}
	if got := r.Moments("Board", began, 2); len(got) != 2 || !got[0].Gone || !got[1].Now {
		t.Errorf("of all of it, two are %+v", got)
	}
	if got := r.Moments("Notes", began, 9); got != nil {
		t.Errorf("of an app that was not there it is told %+v", got)
	}
	if got := r.Moments("Mail", began, 9); len(got) != 0 {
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
			w := &Watch{Reel: r, On: on, Sees: func(act.App) bool { return true }, While: func() bool { return true }, Failed: func(err error) { t.Error(err) }}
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
			got := strings.Join(lines(r.Moments("Blender", began, 9)), "\n")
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
