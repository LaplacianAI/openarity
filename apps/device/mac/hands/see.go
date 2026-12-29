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

// Rests is how long nobody touched the mouse or the keys.
func (*Hands) Rests(ctx context.Context) (time.Duration, error) {
	return look(ctx, func() time.Duration { return time.Duration(float64(C.mouse_rests()) * float64(time.Second)) })
}
