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
	errMoves   = errors.New("its window moves, or macOS does not answer: look again")
	errCovered = act.Held("another window lies on top of that place, so nothing was done: look again")
	errPartly  = act.Held("another window lies on top of some of the way, so only the first lines are done: look, and go on from there")
	errTheirs  = act.Held("they took the mouse on the way, so only the first lines are done: look, and go on from there")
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

// barMost is how high a bar is at most, in points.
const barMost = 150

//export seePick
func seePick(all *C.CGRect, n C.int) C.int {
	frames := make([]frame, n)
	for i, r := range unsafe.Slice(all, int(n)) {
		frames[i] = frame{float64(r.origin.x), float64(r.origin.y), float64(r.size.width), float64(r.size.height)}
	}
	return C.int(pick(frames))
}

// frame is where a window is, in points from the top left of the screen.
type frame struct{ x, y, w, h float64 }

// pick is which of an app's windows, from the front, people see as its window: the first that is no
// bar, or -1. In full screen an app may have its tabs and its address in windows of their own, over the
// one with the page.
func pick(all []frame) int {
	return slices.IndexFunc(all, func(bar frame) bool {
		return bar.h >= barMost || !slices.ContainsFunc(all, bar.goesOn)
	})
}

// goesOn is whether a window goes on below this one, as wide and at the same place.
func (f frame) goesOn(below frame) bool {
	return math.Abs(f.x-below.x) <= 2 && math.Abs(f.w-below.w) <= 2 && below.h > f.h &&
		below.y >= f.y && f.y+f.h >= below.y-2 && below.y+below.h > f.y+f.h
}

// Bare is whether an app's window tells nothing. What it does tell goes no further.
func (h *Hands) Bare(ctx context.Context, app act.App) (bool, error) {
	v, err := h.Read(ctx, app)
	return act.Bare(v), err
}

// See is the front window of an app, taken alone: what lies on it is not in the picture, nor what is
// behind it.
func (*Hands) See(ctx context.Context, app act.App) (act.Picture, error) {
	if err := ctx.Err(); err != nil {
		return act.Picture{}, err
	}
	p := C.see_window(C.int(app.PID), C.double(seesIn.Seconds()))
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
	return act.Picture{Image: m, X: float64(p.x), Y: float64(p.y), W: float64(p.w), H: float64(p.h), Window: uint64(p.window)}, nil
}

// Mouse does something with the mouse at a place that the window has to itself.
func (*Hands) Mouse(ctx context.Context, _ act.App, m act.Mouse) error {
	if len(m.Lines) > 0 {
		return along(ctx, m)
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
	covered := false
	if err := first(ctx, func() {
		at, to := C.CGPoint{x: C.CGFloat(m.X), y: C.CGFloat(m.Y)}, C.CGPoint{x: C.CGFloat(m.ToX), y: C.CGFloat(m.ToY)}
		covered = C.mouse_does(C.uint32_t(m.Window), what, at, to, C.int(times), C.int(by)) != 0
	}); err != nil {
		return err
	}
	if covered {
		return errCovered
	}
	return nil
}

// along drags line by line, so that they can stop it between two.
func along(ctx context.Context, m act.Mouse) error {
	var back C.CGPoint
	if err := first(ctx, func() { back = C.mouse_at() }); err != nil {
		return err
	}
	for i, line := range m.Lines {
		way := make([]C.CGPoint, len(line))
		for k, at := range line {
			way[k] = C.CGPoint{x: C.CGFloat(at.X), y: C.CGFloat(at.Y)}
		}
		if len(way) == 0 {
			continue
		}
		how := C.int(0)
		if err := first(ctx, func() { how = C.mouse_along(C.uint32_t(m.Window), &way[0], C.int(len(way)), C.bool(len(m.Lines) == 1)) }); err != nil {
			return err
		}
		switch {
		case how == 1 && i == 0:
			return errCovered
		case how == 1:
			return errPartly
		case how == 2:
			return errTheirs
		}
	}
	return first(ctx, func() { C.mouse_goes(back) })
}

// Rests is how long nobody touched the mouse or the keys.
func (*Hands) Rests(ctx context.Context) (time.Duration, error) {
	return look(ctx, func() time.Duration { return time.Duration(float64(C.mouse_rests()) * float64(time.Second)) })
}
