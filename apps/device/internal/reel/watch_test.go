package reel

import (
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// One is added where something changed, and none while the window stands still, is muted, may not
// be seen, or is private. A cursor that blinks is no change.
func TestOnlyWhatChangedIsAdded(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		d := pretend.NewDrawing()
		d.Items = []screen.Item{{Kind: screen.Button, Name: "Render", Enabled: true}}
		on := pretend.New(&d.Program)
		r, err := New(filepath.Join(folder, "hour"))
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Keeps(time.Hour)
		var may, listens atomic.Bool
		may.Store(true)
		listens.Store(true)
		ctx, stop := context.WithCancel(t.Context())
		w := &Watch{Reel: r, On: on, Sees: func(act.App) bool { return may.Load() }, While: listens.Load, Failed: func(err error) { t.Error(err) }}
		over := make(chan struct{})
		go func() { defer close(over); w.Run(ctx) }()
		has := func(what string, want int) {
			t.Helper()
			time.Sleep(3 * time.Second)
			if n, _ := r.Has(); n != want {
				t.Errorf("%s: there are %d, want %d", what, n, want)
			}
		}
		change := func(f func()) { on.Change(f) }
		has("the first one", 1)
		has("nothing changed", 1)
		change(func() { d.Shapes = append(d.Shapes, &pretend.Shape{X: 200, Y: 50, R: 4, Color: pretend.Red}) })
		has("a cursor", 1)
		change(func() { d.Shapes[0].X = 200 })
		has("something moved", 2)
		listens.Store(false)
		seen := on.Sees("Blender")
		change(func() { d.Shapes[0].X = 40 })
		has("it is muted", 2)
		if on.Sees("Blender") != seen {
			t.Error("it is muted, and looks")
		}
		listens.Store(true)
		has("it is on again", 3)
		may.Store(false)
		seen = on.Sees("Blender")
		change(func() { d.Shapes[0].X = 300 })
		has("agents may not see it", 3)
		if on.Sees("Blender") != seen {
			t.Error("it looks at what agents may not see")
		}
		may.Store(true)
		change(func() { d.Title = "Plans (Private Browsing)" })
		has("it is private", 3)
		change(func() { d.Title = "Plans" })
		has("it is not any more", 4)
		last := r.Around("the plans to render", time.Time{}, 1)
		if len(last) != 1 || last[0].Title != "Plans" || last[0].App != "Blender" || last[0].Says == "" {
			t.Fatalf("the last one is %+v", last)
		}
		b, err := r.Picture(last[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := jpeg.Decode(bytes.NewReader(b)); err != nil {
			t.Errorf("it is no picture: %v", err)
		}
		stop()
		<-over
	})
}

// A password is painted over.
func TestAPasswordIsInNone(t *testing.T) {
	t.Parallel()
	d := pretend.NewDrawing()
	d.Items = []screen.Item{{Kind: screen.Password, Name: "Password", Enabled: true, X: d.X + 80, Y: d.Y + 80, W: 40, H: 40}} // over the red ball
	_, _, p, err := act.Shoot(t.Context(), pretend.New(&d.Program), d.App, func(act.App) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if at := p.Image.RGBAAt(200, 200); at.R != 0 || at.G != 0 || at.B != 0 {
		t.Errorf("there is %v", at)
	}
	if _, _, _, err := act.Shoot(t.Context(), pretend.New(&d.Program), d.App, func(act.App) bool { return false }); err == nil {
		t.Error("one that may not be seen is")
	}
}

// A large window takes long to read, so it is looked at less often. That nothing can be kept is
// told once.
func TestItRestsAndTellsOnce(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		d := pretend.NewDrawing()
		on := &busy{Computer: pretend.New(&d.Program), d: d}
		r, err := New(filepath.Join(folder, "hour"))
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Keeps(time.Hour)
		r.folder = filepath.Join(folder, "gone", "away")
		told := 0
		ctx, stop := context.WithTimeout(t.Context(), 60*time.Second)
		defer stop()
		w := &Watch{Reel: r, On: on, Sees: func(act.App) bool { return true }, While: func() bool { return true }, Failed: func(err error) {
			if told++; err == nil || errors.Is(err, ErrGone) {
				t.Errorf("it is told %v", err)
			}
		}}
		w.Run(ctx)
		if told != 1 {
			t.Errorf("it is told %d times", told)
		}
		if on.looked > 14 { // of a second each, in a minute
			t.Errorf("it looked %d times", on.looked)
		}
	})
}

// busy is a computer that takes a second for a picture.
type busy struct {
	act.Computer
	d      *pretend.Drawing // in which something moves each time
	looked int
}

func (b *busy) See(ctx context.Context, app act.App, of func(act.Picture) bool) (act.Picture, error) {
	b.looked++
	b.d.Shapes[0].X = 40 + 60*(b.looked%4)
	time.Sleep(time.Second)
	return b.Computer.See(ctx, app, of)
}

// They mute it in the moment that it reads the window. Then that is not kept.
func TestMutedInBetween(t *testing.T) {
	t.Parallel()
	d := pretend.NewDrawing()
	r, _, _ := kept(t)
	asked := 0
	w := &Watch{Reel: r, On: pretend.New(&d.Program), Sees: func(act.App) bool { return true }, While: func() bool { asked++; return asked == 1 }}
	if err := w.once(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.Has(); n != 0 || asked != 2 {
		t.Errorf("%d are kept, and it asked %d times", n, asked)
	}
}

// during is a computer where something happens as a window is looked at.
type during struct {
	act.Computer
	does func()
}

func (d *during) See(ctx context.Context, app act.App, of func(act.Picture) bool) (act.Picture, error) {
	if does := d.does; does != nil {
		d.does = nil
		defer does()
	}
	return d.Computer.See(ctx, app, of)
}

// What is being read as they have all of it forgotten, switch it off for a moment, or let agents see
// an app no more, is not kept. The next one is, where they let it be.
func TestForgottenInBetween(t *testing.T) {
	t.Parallel()
	for name, does := range map[string]func(r *Reel){
		"it is forgotten":         func(r *Reel) { _ = r.Forget() },
		"it was off for a moment": func(r *Reel) { _ = r.Keeps(0); _ = r.Keeps(time.Hour) },
		"an app is seen no more":  func(r *Reel) { r.Stale() },
	} {
		d := pretend.NewDrawing()
		r, _, _ := kept(t)
		on := &during{pretend.New(&d.Program), func() { does(r) }}
		w := &Watch{Reel: r, On: on, Sees: func(act.App) bool { return true }, While: func() bool { return true }}
		for i, want := range []int{0, 1, 1} {
			if err := w.once(t.Context()); err != nil {
				t.Fatal(err)
			}
			if n, _ := r.Has(); n != want {
				t.Errorf("%s: there are %d after %d looks, want %d", name, n, i+1, want)
			}
		}
	}
}

// What stands on the screen is there as long as it stands, and so long after that as they chose. It
// goes by itself then, also while nothing is looked at.
func TestWhatStandsStays(t *testing.T) {
	t.Parallel()
	d := pretend.NewDrawing()
	r, passes, folder := kept(t)
	began, listens := 0, true
	w := &Watch{Reel: r, On: pretend.New(&d.Program), Sees: func(act.App) bool { return true }, While: func() bool { return listens }, Began: func() { began++ }}
	looks := func() {
		t.Helper()
		if err := w.once(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	for range 3 {
		looks()
		passes(50 * time.Minute)
	}
	if n, _ := r.Has(); n != 1 || began != 1 {
		t.Errorf("there are %d after two hours of the same, and it began %d times", n, began)
	}
	if some := r.Around("", r.now().Add(-100*time.Minute), 1); len(some) != 1 || some[0].from(r.now().Add(-100*time.Minute)) != 0 || some[0].from(r.now()) != 50*time.Minute {
		t.Errorf("it was there as %+v", some)
	}
	listens = false
	passes(20 * time.Minute)
	looks()
	if n := files(t, folder); n != 0 {
		t.Errorf("%d are left an hour after it", n)
	}
	listens = true
	looks()
	if err := r.Forget(); err != nil {
		t.Fatal(err)
	}
	if looks(); files(t, folder) != 1 {
		t.Error("what stands there still is not kept again")
	}
	if began != 1 {
		t.Errorf("it is told %d times that it began", began)
	}
}

// Where the system lets nobody take pictures they are told, as they take it that this is kept.
func TestTheSystemLetsNobody(t *testing.T) {
	t.Parallel()
	d := pretend.NewDrawing()
	on := pretend.New(&d.Program)
	on.Leave(false)
	r, _, _ := kept(t)
	w := &Watch{Reel: r, On: on, Sees: func(act.App) bool { return true }, While: func() bool { return true }}
	if err := w.once(t.Context()); !errors.Is(err, act.ErrNoLeave) {
		t.Errorf("it is told %v", err)
	}
}

// What was there before is told of the same app alone, and not after a while in which nothing was
// to be seen.
func TestWhatWasThereBefore(t *testing.T) {
	t.Parallel()
	d, other := pretend.NewDrawing(), pretend.NewDrawing()
	d.Title, other.Title, other.Name = "Plans", "Secrets", "Sketches"
	on := pretend.New(&d.Program, &other.Program)
	r, _, _ := kept(t)
	listens := true
	var got []string
	w := &Watch{Reel: r, On: on, Sees: func(act.App) bool { return true }, While: func() bool { return listens }, New: func(is Shot, was string) {
		title, _, _ := strings.Cut(was, ".")
		got = append(got, is.Title+" after "+title)
	}}
	looks := func(change func()) {
		t.Helper()
		change()
		if err := w.once(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	looks(func() {})
	looks(func() { on.Change(func() { d.Title, d.Shapes[0].X = "Error", 200 }) })
	looks(func() { on.Switch(&other.Program) })
	looks(func() { on.Switch(&d.Program) })
	listens = false
	looks(func() {})
	listens = true
	looks(func() { on.Change(func() { d.Shapes[0].X = 40 }) })
	want := []string{"Plans after ", "Error after Blender: Plans", "Secrets after ", "Error after ", "Error after "}
	if !slices.Equal(got, want) {
		t.Errorf("it is told\n%q\nwant\n%q", got, want)
	}
}
