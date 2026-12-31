package reel

import (
	"context"
	"errors"
	"image"
	"slices"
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
	// Quick is whether it is to look often now, and moves that something changed a moment ago. With none it
	// never does.
	Quick func(moves bool) bool
	// Tells is whether an agent is told what came and went. Then a few words that change are a change, too, and
	// the texts of a window are kept one by one. With none it is not.
	Tells func() bool
	// Failed is told once why nothing is kept, and Began, if there is one, as the first is.
	Failed func(error)
	Began  func()

	app    act.App // the last one that was added, which window of it, and how it looked from afar
	window uint64
	looks  []uint8
	id     int
	was    string
	texts  bool // whether its texts were kept one by one

	quick bool      // whether it looks often
	began time.Time // since when something moves
	moved time.Time // when something changed last
	owed  *Shot     // the newest one that New was not told of yet, before what the window said before that,
	prior string    // and told when it was told last
	told  time.Time
}

const (
	// each is how often it looks, and quickly how often where that is wanted. moves is how long after a
	// change something is taken to move, and movesMost for how long at most: a film goes on for hours.
	each      = time.Second
	quickly   = 200 * time.Millisecond
	moves     = 3 * time.Second
	movesMost = 30 * time.Second
	// spares is how much longer it rests than it worked: reading a large window takes the app that
	// has it as much time as it takes us. Looking often it rests as long as it worked, or it would miss what
	// comes right after a change, but not where that took slowly or more.
	spares = 4
	slowly = 400 * time.Millisecond
	// wide and high is a window from afar, and stirs by how much a dot of that differs that changed.
	// A cursor that blinks changes one or two of them, a short line of text few, and a new window enough.
	wide, high = 96, 60
	stirs      = 16
	few        = 4
	enough     = 24
	// saysMost is how much of what a window says is kept to find it by.
	saysMost = 4000
)

// Run watches until ctx ends.
func (w *Watch) Run(ctx context.Context) {
	failed := false
	for ctx.Err() == nil {
		began, pace := time.Now(), each
		if w.quick = w.Quick != nil && w.Quick(w.moves(began)); w.quick {
			pace = quickly
		}
		if err := w.once(ctx); err != nil && !failed && ctx.Err() == nil {
			failed = true
			w.Failed(err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(w.rests(pace, time.Since(began))):
		}
	}
}

// moves is whether something does, and not for too long already.
func (w *Watch) moves(now time.Time) bool {
	return now.Sub(w.moved) < moves && now.Sub(w.began) < movesMost
}

// rests is how long it waits until the next look, after one that took so long.
func (w *Watch) rests(pace, took time.Duration) time.Duration {
	if w.quick && took < slowly {
		return max(pace-took, took)
	}
	return max(pace-took, spares*took)
}

// once adds the window in front if it changed. It is an error where it cannot be kept, and none
// where it is not to be seen.
func (w *Watch) once(ctx context.Context) error {
	epoch, at := w.Reel.since(), w.Reel.now() // before anything is asked
	if !w.Reel.On() || !w.While() {
		w.id, w.was, w.owed = 0, "", nil
		return nil
	}
	app, err := w.On.Front(ctx)
	if err != nil || !w.Sees(app) {
		w.id, w.was, w.owed = 0, "", nil
		return nil //nolint:nilerr // there is nothing to keep
	}
	if app != w.app {
		w.was, w.owed = "", nil // of another one, which agents may not see any more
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
	now, tells, least := afar(p.Image), w.Tells != nil && w.Tells(), enough
	if tells {
		least = few
	}
	if app == w.app && p.Window == w.window && (w.texts || !tells) && same(w.looks, now, least) && w.Reel.still(w.id) {
		w.tells()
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
	s := Shot{At: at, App: app.Name, Window: shot.Window, Title: title, Says: words.Cut(strings.Join(says, " "), saysMost)}
	if tells {
		s.Texts = slices.Clone(says[:min(len(says), textsMost)])
	}
	id, err := w.Reel.add(s, b, epoch)
	if err != nil || id == 0 {
		return err
	}
	if w.Began != nil {
		w.Began()
		w.Began = nil
	}
	if w.owed == nil {
		w.prior = w.was
	}
	if t := time.Now(); t.Sub(w.moved) >= moves {
		w.began = t
	}
	w.owed, w.moved = &s, time.Now()
	w.tells()
	w.texts, w.app, w.window, w.looks, w.was, w.id = tells, app, p.Window, now, s.App+": "+s.Title+". "+s.Says, id
	return nil
}

// tells is that New hears of what was added. Looking often, it hears of the newest one once in a while: what
// it does with that takes a model its time.
func (w *Watch) tells() {
	if w.owed == nil || w.quick && time.Since(w.told) < each {
		return
	}
	is := *w.owed
	w.owed, w.told = nil, time.Now()
	if w.New != nil {
		w.New(is, w.prior)
	}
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

// same is whether less than so many dots changed between two of these.
func same(a, b []uint8, least int) bool {
	if len(a) != len(b) || len(a) == 0 {
		return false
	}
	changed := 0
	for i := range a {
		if d := int(a[i]) - int(b[i]); d > stirs || -d > stirs {
			changed++
		}
	}
	return changed < least
}
