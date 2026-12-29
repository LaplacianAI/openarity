package reel

import (
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"path/filepath"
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

func (b *busy) See(ctx context.Context, app act.App) (act.Picture, error) {
	b.looked++
	b.d.Shapes[0].X = 40 + 60*(b.looked%4)
	time.Sleep(time.Second)
	return b.Computer.See(ctx, app)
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
