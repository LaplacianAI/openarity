package reel

import (
	"context"
	"errors"
	"image"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// Watch adds to a reel what is on the screen: the window in front, where something changed in it.
type Watch struct {
	Reel *Reel
	On   act.Computer
	// Sees is whether agents may see an app as things stand, and While whether anything is to be
	// kept at the moment.
	Sees  func(act.App) bool
	While func() bool
	// New is told what was added, and what the window said before that, if it was of the same app. It
	// must not wait. It may be none.
	New func(is Shot, was string)
	// Failed is told once why nothing is kept, and Began, if there is one, as the first is.
	Failed func(error)
	Began  func()

	app   act.App // the last one that was added, and how it looked from afar
	looks []uint8
	id    int
	was   string
}

const (
	// each is how often it looks.
	each = time.Second
	// spares is how much longer it rests than it worked: reading a large window takes the app that
	// has it as much time as it takes us.
	spares = 4
	// wide and high is a window from afar, and stirs by how much a dot of that differs that changed.
	// A cursor that blinks changes some of them, and a new window more than so many of a thousand.
	wide, high = 96, 60
	stirs      = 16
	enough     = 4
	// saysMost is how much of what a window says is kept to find it by.
	saysMost = 4000
)

// Run watches until ctx ends.
func (w *Watch) Run(ctx context.Context) {
	failed := false
	for ctx.Err() == nil {
		began := time.Now()
		if err := w.once(ctx); err != nil && !failed && ctx.Err() == nil {
			failed = true
			w.Failed(err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(max(each-time.Since(began), spares*time.Since(began))):
		}
	}
}

// once adds the window in front if it changed. It is an error where it cannot be kept, and none
// where it is not to be seen.
func (w *Watch) once(ctx context.Context) error {
	epoch, at := w.Reel.since(), w.Reel.now() // before anything is asked
	if !w.Reel.On() || !w.While() {
		w.id, w.was = 0, ""
		return nil
	}
	app, err := w.On.Front(ctx)
	if err != nil || !w.Sees(app) {
		w.id, w.was = 0, ""
		return nil //nolint:nilerr // there is nothing to keep
	}
	if app != w.app {
		w.was = "" // of another one, which agents may not see any more
	}
	p, err := w.On.See(ctx, app, nil)
	if errors.Is(err, act.ErrNoLeave) {
		w.id = 0
		return err // they take it that this is kept
	}
	if err != nil {
		w.id = 0
		return nil //nolint:nilerr // as well
	}
	now := afar(p.Image)
	if app == w.app && same(w.looks, now) && w.Reel.still(w.id) {
		return nil
	}
	w.id = 0 // until it is kept, the last one is not how things look
	title, says, shot, err := act.Shoot(ctx, w.On, app, w.Sees)
	if err != nil {
		return nil //nolint:nilerr // a private one, or another by now
	}
	b, err := shot.JPEG()
	if err != nil {
		return nil //nolint:nilerr // it is too large to be sent, too
	}
	if !w.While() { // or no more, by the time it was read
		return nil
	}
	s := Shot{At: at, App: app.Name, Title: title, Says: words.Cut(strings.Join(says, " "), saysMost)}
	id, err := w.Reel.add(s, b, epoch)
	if err != nil || id == 0 {
		return err
	}
	if w.Began != nil {
		w.Began()
		w.Began = nil
	}
	if w.New != nil {
		w.New(s, w.was)
	}
	w.app, w.looks, w.was, w.id = app, now, s.App+": "+s.Title+". "+s.Says, id
	return nil
}

// afar is a picture as somebody sees it who stands far away, dot by dot, in grey.
func afar(img *image.RGBA) []uint8 {
	b, out := img.Bounds(), make([]uint8, 0, wide*high)
	if b.Empty() {
		return out
	}
	for y := range high {
		for x := range wide {
			x0, x1 := b.Min.X+x*b.Dx()/wide, b.Min.X+(x+1)*b.Dx()/wide
			y0, y1 := b.Min.Y+y*b.Dy()/high, b.Min.Y+(y+1)*b.Dy()/high
			sum, n := 0, 0
			for v := y0; v < max(y1, y0+1); v += 3 {
				for u := x0; u < max(x1, x0+1); u += 3 {
					at := img.PixOffset(u, v)
					sum += 3*int(img.Pix[at]) + 6*int(img.Pix[at+1]) + int(img.Pix[at+2])
					n += 10
				}
			}
			out = append(out, uint8(sum/n)) //nolint:gosec // a mean of bytes is one
		}
	}
	return out
}

// same is whether nothing of note changed between two of these.
func same(a, b []uint8) bool {
	if len(a) != len(b) || len(a) == 0 {
		return false
	}
	changed := 0
	for i := range a {
		if d := int(a[i]) - int(b[i]); d > stirs || -d > stirs {
			changed++
		}
	}
	return changed*1000 < enough*len(a)
}
