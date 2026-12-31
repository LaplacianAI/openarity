//go:build darwin

package hands

/*
#include "ax.h"
*/
import "C"

import (
	"context"
	"errors"
	"runtime"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

var (
	errUnder = errors.New("something else lies on top of it")
	errTurns = errors.New("the wheel may change something in the middle of that window. Scroll at a place in the picture")
)

// Press does by its name what a click on an item does.
func (h *Hands) Press(ctx context.Context, app act.App, it screen.Item) error {
	return work(ctx, it, func(el C.AXUIElementRef) error {
		if _, ok := still(it); !ok {
			return act.ErrChanged
		}
		return press(app, it, el)
	})
}

// PressHolding looks once more and presses in the same go, so that there are only
// a few thousandths of a second for anything to change in between.
func (h *Hands) PressHolding(ctx context.Context, app act.App, it screen.Item, boxes []screen.Item) error {
	return work(ctx, it, func(el C.AXUIElementRef) error {
		if now, ok := still(it); !ok || !now.Enabled || !holding(boxes) {
			return act.ErrChanged
		}
		return press(app, it, el)
	})
}

// still is something as it is this moment, if it is the same thing yet. A list uses its
// rows again for other entries, and a Delete looks the same in each: so what the row says
// is looked at too.
func still(was screen.Item) (now screen.Item, ok bool) {
	if now, ok = again(was); !ok || !act.SameThing(was, now) {
		return now, false
	}
	h, _ := was.Ref.(hold)
	all := h.in.items()
	row := h.at
	for row >= 0 && C.GoString(all[row].role) != "AXRow" {
		row = int(all[row].parent)
	}
	for i, looked := row+1, 0; row >= 0 && i < len(all) && int(all[i].parent) >= row && looked < rowMost; i++ {
		if says := screen.New([]screen.Item{item(all[i])})[0].NamesRow(); says != "" {
			now, ok := again(screen.Item{Ref: hold{h.in, i}})
			if looked++; !ok || !words.Same(says, now.NamesRow()) {
				return now, false
			}
		}
	}
	runtime.KeepAlive(was)
	return now, true
}

// rowMost is how much of what a row goes by is looked at. The first ones say whose it is.
const rowMost = 16

func holding(boxes []screen.Item) bool {
	for _, was := range boxes {
		if now, ok := again(was); !ok || !act.AsRead(was, now) {
			return false
		}
	}
	return true
}

// again is an item as it is this moment, or none.
func again(was screen.Item) (screen.Item, bool) {
	defer runtime.KeepAlive(was)
	el, err := of(was)
	if err != nil {
		return was, false
	}
	one := C.ax_again(el)
	defer C.ax_free(one)
	if one.n == 0 {
		return was, false
	}
	return screen.New([]screen.Item{item(*one.list)})[0], true
}

func press(app act.App, it screen.Item, el C.AXUIElementRef) error {
	switch {
	case it.Kind.TakesText():
		return why(C.ax_cursor(C.int(app.PID), el))
	case it.Kind == screen.Row:
		return why(C.ax_pick(el))
	}
	return orClick(app, it, el, why(C.ax_press(el)), 1)
}

// Open does what a double click on an item does: a file knows how to open.
func (h *Hands) Open(ctx context.Context, app act.App, it screen.Item) error {
	return work(ctx, it, func(el C.AXUIElementRef) error {
		if _, ok := still(it); !ok {
			return act.ErrChanged
		}
		return orClick(app, it, el, why(C.ax_open(el)), 2)
	})
}

// orClick clicks with the mouse on what offers nothing by its name.
func orClick(app act.App, it screen.Item, el C.AXUIElementRef, err error, times int) error {
	if !errors.Is(err, errCannot) {
		return err
	}
	now, ok := again(it) // it may have moved
	if !ok {
		return gone{}
	}
	if now.W < 2 || now.H < 2 {
		return errCannot
	}
	// Near the start of a wide one, as a row is, where its name stands.
	if C.ax_click(C.int(app.PID), el, C.double(now.X+min(now.W/2, 120)), C.double(now.Y+now.H/2), C.int(times)) != 0 {
		return errUnder
	}
	return nil
}

// Scrolls is as act.Computer says.
func (h *Hands) Scrolls(ctx context.Context, app act.App) (bool, error) {
	r, err := h.window(ctx, app)
	if errors.Is(err, errStuck) { // nobody can tell what comes up as it goes down
		return false, nil
	}
	if err != nil {
		return false, err
	}
	at, _ := r.scrolls(r.view())
	return at > 0, nil
}

// scrolls is the largest area in a window that says that it scrolls, or its web page, as a browser
// may not say it of that, or 0 for the window itself. area is that it was the first.
func (r *reading) scrolls(v screen.View) (at int, area bool) {
	most := 0.0
	for i, it := range r.items() {
		if size := float64(it.w * it.h); C.GoString(it.role) == "AXScrollArea" && size > most {
			at, most = i, size
		}
	}
	if at > 0 {
		return at, true
	}
	return max(0, v.First(screen.Page)), false
}

// Scroll moves by a page the largest part of the window that scrolls. Where not all of a window was read, the
// wheel is turned only over what is asked of there and then: it may be a slider.
func (h *Hands) Scroll(ctx context.Context, app act.App, up bool) error {
	r, err := h.window(ctx, app)
	if err != nil && (!errors.Is(err, errStuck) || r.of.n == 0) {
		return err
	}
	v := r.view()
	at, area := r.scrolls(v)
	it := v[at]
	return work(ctx, it, func(el C.AXUIElementRef) error {
		if area && C.ax_page_by(el, flag(up)) == C.kAXErrorSuccess {
			return nil
		}
		by := it.H * 0.85
		if !up {
			by = -by
		}
		x, y := C.double(it.X+it.W/2), C.double(it.Y+it.H/2)
		if r.of.cut != 0 && C.ax_turns(C.int(app.PID), x, y) != 0 {
			return errTurns
		}
		C.ax_wheel(C.int(app.PID), x, y, C.int(by))
		return nil
	})
}
