//go:build darwin

package hands

/*
#cgo LDFLAGS: -framework ScreenCaptureKit
#include <stdlib.h>
#include "see.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"runtime/cgo"
	"slices"
	"time"
	"unsafe"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/steps"
)

// seesIn is how long macOS may take for a picture.
const seesIn = 3 * time.Second

// scrollsBy is how far the wheel turns at a place, in points.
const scrollsBy = 400

var (
	errMoves  = errors.New("its window moves, or macOS does not answer: look again")
	errPartly = act.Held("another window lies on top of some of the way, so only a part of it is done: look, and go on from there")
	errTheirs = act.Held("they took the mouse on the way, so only a part of it is done: look, and go on from there")
)

// SeeAllowed is whether macOS lets this app take pictures of windows, and AskToSee has it ask the
// person, which puts this app on its list.
func SeeAllowed() bool { return C.see_allowed() != 0 }

// AskToSee is as SeeAllowed says.
func AskToSee() { C.see_ask() }

// Pictures is true: whether macOS allows them is for See to find.
func (*Hands) Pictures() bool { return true }

//export seeFits
func seeFits(wide, high C.double, w, h *C.int) {
	x, y := act.Fits(float64(wide), float64(high))
	*w, *h = C.int(x), C.int(y)
}

//export seePick
func seePick(all *C.CGRect, n C.int, wanted C.uintptr_t) C.int {
	frames := make([]frame, n)
	for i, r := range unsafe.Slice(all, int(n)) {
		frames[i] = frame{float64(r.origin.x), float64(r.origin.y), float64(r.size.width), float64(r.size.height)}
	}
	var of func(act.Picture) bool
	if wanted != 0 {
		of, _ = cgo.Handle(wanted).Value().(func(act.Picture) bool)
	}
	return C.int(pick(frames, of))
}

// frame is where a window is, in points from the top left of the screen.
type frame struct{ x, y, w, h float64 }

// pick is which of an app's windows, from the front, people see as its window: the first that is no
// bar, or -1. In full screen an app may have its tabs and its address in windows of their own, over the
// one with the page. Where of is given and true of one, it is that: a field may have what it suggests open
// over its window.
func pick(all []frame, of func(act.Picture) bool) int {
	for _, bars := range []bool{false, true} { // exactly that one first: one that lies over it may begin as low as one under bars
		if of == nil {
			break
		}
		if at := slices.IndexFunc(all, func(f frame) bool { return of(act.Picture{X: f.x, Y: f.y, W: f.w, H: f.h, Bars: bars}) }); at >= 0 {
			return at
		}
	}
	return slices.IndexFunc(all, func(bar frame) bool {
		return bar.h >= act.BarsMost || !slices.ContainsFunc(all, bar.goesOn)
	})
}

// goesOn is whether a window goes on below this one, as wide and at the same place.
func (f frame) goesOn(below frame) bool {
	return math.Abs(f.x-below.x) <= 2 && math.Abs(f.w-below.w) <= 2 && below.h > f.h &&
		below.y >= f.y && f.y+f.h >= below.y-2 && below.y+below.h > f.y+f.h
}

// Bare is whether an app's window tells nothing. What it does tell goes no further. One that is only slow has
// names, and may tell them the next time.
func (h *Hands) Bare(ctx context.Context, app act.App) (bool, error) {
	v, err := h.Read(ctx, app)
	return act.Bare(v) && !v.Cut(), err
}

// See is the front window of an app, taken alone: what lies on it is not in the picture, nor what is
// behind it.
func (*Hands) See(ctx context.Context, app act.App, of func(act.Picture) bool) (act.Picture, error) {
	if err := ctx.Err(); err != nil {
		return act.Picture{}, err
	}
	within := seesIn
	if ends, is := ctx.Deadline(); is {
		within = min(within, time.Until(ends))
	}
	wanted := cgo.NewHandle(of)
	defer wanted.Delete()
	p := C.see_window(C.int(app.PID), C.double(max(0, within.Seconds())), C.uintptr_t(wanted))
	defer C.free(unsafe.Pointer(p.dots))
	switch p.error {
	case 0:
	case C.see_no_leave:
		return act.Picture{}, act.ErrNoLeave
	case C.see_no_window:
		return act.Picture{}, act.ErrNoWindow
	case C.see_too_late:
		return act.Picture{}, errMoves
	default:
		return act.Picture{}, fmt.Errorf("macOS takes no picture (%d)", int(p.error))
	}
	m := image.NewRGBA(image.Rect(0, 0, int(p.wide), int(p.high)))
	copy(m.Pix, unsafe.Slice((*byte)(unsafe.Pointer(p.dots)), len(m.Pix)))
	return act.Picture{Image: m, X: float64(p.x), Y: float64(p.y), W: float64(p.w), H: float64(p.h), Window: uint64(p.window), Bars: bool(p.bars)}, nil
}

// Mouse does something with the mouse at a place that the window has to itself.
func (*Hands) Mouse(ctx context.Context, app act.App, m act.Mouse) error {
	if len(m.Lines) > 0 {
		return along(ctx, app, m)
	}
	what, times, by := C.int(C.mouse_click), 1, 0
	switch m.Do { //nolint:exhaustive // the others are done with no mouse
	case steps.Click:
	case steps.DoubleClick:
		times = 2
	case steps.RightClick:
		what = C.mouse_right
	case steps.Hover:
		what = C.mouse_hover
	case steps.Drag:
		what = C.mouse_drag
	case steps.Scroll:
		if what, by = C.mouse_wheel, -scrollsBy; m.Up {
			by = scrollsBy
		}
	default:
		return fmt.Errorf("%s is nothing for the mouse", m.Do)
	}
	var covered error
	if err := first(ctx, func() {
		at := C.CGPoint{x: C.CGFloat(m.X), y: C.CGFloat(m.Y)}
		to := at
		if m.Do == steps.Drag {
			to = C.CGPoint{x: C.CGFloat(m.ToX), y: C.CGFloat(m.ToY)}
		}
		if C.mouse_does(C.uint32_t(m.Window), what, at, to, C.int(times), C.int(by)) != 0 {
			covered = covers(app, C.uint32_t(m.Window), at, to)
		}
	}); err != nil {
		return err
	}
	return covered
}

// covers is why nothing was done at a place, or else at the other, of an app's window: whose lies there. It is for the first thread.
func covers(app act.App, window C.uint32_t, at, to C.CGPoint) error {
	switch int(C.see_covers(window, at, to)) {
	case 0:
		return act.Covered(act.ByAnyone)
	case app.PID:
		return act.Covered(act.ByItself)
	case os.Getpid(), os.Getppid(): // the app that this runs in
		return act.Covered(act.ByUs)
	}
	return act.Covered(act.ByAnother)
}

// along drags from place to place, so that it ends between two of them where they stop it, take the
// mouse, or another window comes up. The button is let go in any case.
func along(ctx context.Context, app act.App, m act.Mouse) error {
	var back C.CGPoint
	if err := first(ctx, func() { back = C.mouse_at() }); err != nil {
		return err
	}
	holds := C.bool(len(m.Lines) == 1)
	for i, line := range m.Lines {
		how, err := one(ctx, C.uint32_t(m.Window), line, holds)
		switch {
		case err != nil:
			return err
		case how == mouseLeft && i == len(m.Lines)-1:
			return nil // all of it is done, and the pointer is theirs
		case how == mouseTaken, how == mouseLeft:
			return errTheirs
		case how == mouseCovered && i == 0:
			var covered error
			if err := first(ctx, func() {
				at := C.CGPoint{x: C.CGFloat(line[0].X), y: C.CGFloat(line[0].Y)}
				covered = covers(app, C.uint32_t(m.Window), at, at)
			}); err != nil {
				return err
			}
			return covered
		case how != mouseDone:
			return errPartly
		}
	}
	return first(ctx, func() { C.mouse_goes(back) })
}

// How a line ended: it was gone along, another window lay over its first place, they took the mouse,
// another window came over the way, or they took the mouse once all of the line was gone along.
const (
	mouseDone = iota
	mouseCovered
	mouseTaken
	mousePartly
	mouseLeft
)

func one(ctx context.Context, window C.uint32_t, line []act.Spot, holds C.bool) (how int, err error) {
	place := func(at act.Spot) C.CGPoint { return C.CGPoint{x: C.CGFloat(at.X), y: C.CGFloat(at.Y)} }
	at, down := place(line[0]), false
	if err := first(ctx, func() { down = C.mouse_down(window, at, holds) == 0 }); err != nil {
		return mouseDone, err
	}
	if !down {
		return mouseCovered, nil
	}
	defer func() { // also once they stopped it
		took := false
		if enterAndWait(func() { took = bool(C.mouse_up(at, holds)) }); took && how == mouseDone && err == nil {
			how = mouseLeft
		}
	}()
	for _, next := range line[1:] {
		to, went := place(next), C.int(0)
		if err := first(ctx, func() { went = C.mouse_on(window, at, to) }); err != nil {
			return mouseDone, err
		}
		switch went {
		case 1:
			return mousePartly, nil
		case 2:
			return mouseTaken, nil
		}
		at = to
	}
	return mouseDone, nil
}

// enterAndWait has the first thread do something, whatever they stopped meanwhile.
func enterAndWait(do func()) {
	over := make(chan struct{})
	enter(func() { defer close(over); do() })
	<-over
}

// Rests is how long nobody touched the mouse or the keys.
func (*Hands) Rests(ctx context.Context) (time.Duration, error) {
	return look(ctx, func() time.Duration { return time.Duration(float64(C.mouse_rests()) * float64(time.Second)) })
}
