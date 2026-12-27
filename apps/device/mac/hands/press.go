//go:build darwin

package hands

/*
#include "ax.h"
*/
import "C"

import (
	"context"
	"errors"
	"strings"
	"unicode"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

var errUnder = errors.New("something else lies on top of it")

// Press does by its name what a click on an item does.
func (h *Hands) Press(ctx context.Context, app act.App, it screen.Item) error {
	return work(ctx, it, func(el C.AXUIElementRef) error { return press(app, it, el) })
}

// PressHolding looks once more and presses in the same go, so that there are only
// a few thousandths of a second for anything to change in between.
func (h *Hands) PressHolding(ctx context.Context, app act.App, it screen.Item, boxes []screen.Item) error {
	return work(ctx, it, func(el C.AXUIElementRef) error {
		if now, ok := again(it); !ok || !now.Enabled || !samelyCalled(it, now) {
			return act.ErrChanged // a list may have put another button in its place
		}
		if !holding(boxes) {
			return act.ErrChanged
		}
		return press(app, it, el)
	})
}

func holding(boxes []screen.Item) bool {
	for _, was := range boxes {
		if now, ok := again(was); !ok || !act.Held(was, now) {
			return false
		}
	}
	return true
}

// again is an item as it is this moment, or none.
func again(was screen.Item) (screen.Item, bool) {
	el, err := of(was)
	if err != nil {
		return was, false
	}
	r := newReading(C.ax_again(el))
	if r.of.n == 0 {
		return was, false
	}
	return screen.New([]screen.Item{item(r.items()[0])})[0], true
}

// samelyCalled is whether an item still goes by its name, but for the numbers in
// it: "Send in 5 s" is the same a moment later. A row's name is none of its own.
func samelyCalled(was, now screen.Item) bool {
	name := func(t screen.Item) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsDigit(r) {
				return -1
			}
			return r
		}, t.Name+"\n"+t.Hint)
	}
	return was.Kind == screen.Row || name(was) == name(now)
}

func press(app act.App, it screen.Item, el C.AXUIElementRef) error {
	switch {
	case it.Kind.TakesText():
		return why(C.ax_cursor(C.int(app.PID), el))
	case it.Kind == screen.Row:
		return why(C.ax_pick(el))
	}
	return orClick(app, it, why(C.ax_press(el)), 1)
}

// Open does what a double click on an item does: a file knows how to open.
func (h *Hands) Open(ctx context.Context, app act.App, it screen.Item) error {
	return work(ctx, it, func(el C.AXUIElementRef) error { return orClick(app, it, why(C.ax_open(el)), 2) })
}

// orClick clicks with the mouse on what takes nothing by its name. An app that did
// not answer in time took it all the same, and is busy with what came of it: a box
// it shows, or a file it opens. What came of it shows in its window.
func orClick(app act.App, it screen.Item, err error, times int) error {
	switch {
	case errors.Is(err, errStuck):
		return nil
	case !errors.Is(err, errCannot):
		return err
	}
	now, ok := again(it) // it may have moved
	if !ok {
		return errGone
	}
	if now.W < 2 || now.H < 2 {
		return errCannot
	}
	// Near the start of a wide one, as a row is, where its name stands.
	if C.ax_click(C.int(app.PID), C.double(now.X+min(now.W/2, 120)), C.double(now.Y+now.H/2), C.int(times)) != 0 {
		return errUnder
	}
	return nil
}

// Scroll moves by a page the largest part of the window that scrolls.
func (h *Hands) Scroll(ctx context.Context, app act.App, up bool) error {
	r, err := h.window(ctx, app)
	if err != nil {
		return err
	}
	at, most := 0, 0.0
	for i, it := range r.items() {
		if size := float64(it.w * it.h); C.GoString(it.role) == "AXScrollArea" && size > most {
			at, most = i, size
		}
	}
	it := r.view()[at]
	return work(ctx, it, func(el C.AXUIElementRef) error {
		if at > 0 && C.ax_page_by(el, flag(up)) == C.kAXErrorSuccess {
			return nil
		}
		by := it.H * 0.85
		if !up {
			by = -by
		}
		C.ax_wheel(C.int(app.PID), C.double(it.X+it.W/2), C.double(it.Y+it.H/2), C.int(by))
		return nil
	})
}
